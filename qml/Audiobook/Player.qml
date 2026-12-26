pragma Singleton
import QtQuick 2.12
import "Api.js" as Api

// 全局播放器（长寿命单例，页面 destroy 后继续播）
//
// 播放流程（流式优先，一次播放只请求一次直链）：
//   未缓存章节：GET /api/audio 取一次直链 → MediaPlayer 直接播流；
//   流式失败：不重新取址，直接回退缓存，POST /api/cache/add 时带上已取到的 audioUrl，
//   服务端据此下载（不再二次取址）→ 轮询 /api/cache/task 到 done → 播 file:// 本地缓存。
//   已缓存章节：GET /api/cache 找本地 path → 直接播 file://。
//   注意：取址接口请求越密越易触发站点 WAF（冷却 60s）或拿到 404 干扰链接，故不重试取址。
//   设置项 preferCache=true（设置页「播放方式：先缓存后播」）时：未缓存章节跳过流式，
//   直接 POST /api/cache/add 下载后播放（先缓存后播）。
//
// 宿主对象（mediaSession / shell）全部 typeof 守卫；拿不到时静默降级，
// 保证纯 QtQuick（PyQt5 离屏）环境可加载。
Item {
    id: player

    visible: false
    width: 0
    height: 0

    readonly property string pluginId: "com.iting.audiobook"

    // ---- 播放队列 ----
    property var book: null
    property var chapters: []
    property int index: -1

    // ---- 状态 ----
    property string playState: "idle"      // idle / loading / downloading / playing / paused / error
    property string errorText: ""
    property string statusText: ""
    property int positionMs: 0
    property int durationMs: 0
    property real downloadProgress: 0
    property bool engineAvailable: false
    property bool sessionActive: false
    property bool speakerOn: false

    // ---- 音源类型：""（未播）/ "stream"（流式）/ "cache"（本地缓存/回退）----
    property string playSource: ""
    // 流式失败自动回退到缓存流程时置 true（播放页状态行/日志用）
    property bool streamFallback: false
    // 设置项 preferCache：true = 未缓存章节默认「先缓存到本地再播放」（流式播放被跳过）
    property bool preferCache: false

    // ---- 无音频环境降级提示（同一环境只提示一次）----
    property bool audioUnavailable: false

    // ---- 整册缓存进度 ----
    property int cacheDone: 0
    property int cacheTotal: 0

    // ---- 派生信息 ----
    readonly property var currentChapter: (chapters && index >= 0 && index < chapters.length) ? chapters[index] : null
    readonly property string bookTitle: book ? ("" + (book.title || "")) : ""
    readonly property string chapterTitle: currentChapter ? ("" + (currentChapter.title || "")) : ""
    readonly property string artist: book ? ("" + (book.author || "")) : ""
    readonly property string cover: book ? ("" + (book.cover || "")) : ""
    readonly property bool playing: playState === "playing"
    readonly property bool busy: playState === "loading" || playState === "downloading"
    readonly property real progress: durationMs > 0 ? Math.min(1, Math.max(0, positionMs / durationMs)) : 0

    signal trackChanged()
    signal cacheChanged(string bookid, string cid)
    signal cacheProgress(string bookid, string message, real progress)
    signal queueFinished()

    // ---- 内部状态 ----
    property var _engine: null
    property bool _engineTried: false
    property string _taskId: ""
    property bool _taskForPlayback: false
    property var _taskBook: null
    property var _taskChapter: null
    property int _pollCount: 0
    property int _pollErrors: 0
    property var _cacheQueue: null
    property int _cacheQueueIndex: 0
    property var _cacheBookRef: null
    // 快速连点"下一章/上一章"时，旧异步回调靠 token 丢弃
    property int _playToken: 0
    property int _taskToken: 0
    // 本次播放解析到的直链（cid -> {url, at}）：流式失败回退缓存时复用，避免二次取址
    property var _resolvedUrls: ({})
    // 已解析直链的有效期余量：签名约 1 小时，留 50 分钟
    readonly property int _urlTtlMs: 50 * 60 * 1000

    // =====================================================================
    // 队列 / 播放入口
    // =====================================================================
    function setQueue(bk, chs) {
        book = bk
        chapters = chs || []
        trackChanged()
    }

    function playBook(bk, chs, startIndex) {
        book = bk
        chapters = chs || []
        trackChanged()
        if (!chapters || chapters.length === 0) {
            playState = "error"
            errorText = "没有可播放的章节"
            return
        }
        _playIndex(startIndex || 0)
    }

    function playChapter(bk, ch) {
        if (!ch) return
        var found = -1
        if (chapters && chapters.length > 0) {
            for (var i = 0; i < chapters.length; i++) {
                if ("" + chapters[i].cid === "" + ch.cid) { found = i; break }
            }
        }
        if (found < 0) {
            book = bk
            chapters = [ch]
            found = 0
            trackChanged()
        }
        _playIndex(found)
    }

    function indexOfChapter(cid) {
        for (var i = 0; i < chapters.length; i++) {
            if ("" + chapters[i].cid === "" + cid) return i
        }
        return -1
    }

    // =====================================================================
    // 播放控制
    // =====================================================================
    function toggle() {
        if (playState === "playing") pause()
        else play()
    }

    function play() {
        if (playState === "playing") return
        if (playState === "downloading" || playState === "loading"
                || playState === "resolving" || playState === "buffering") return

        if ((playState === "paused") && _engine) {
            _engine.play()
            playState = "playing"
            statusText = ""
            _speaker(true)
            _pushSession(1)
            return
        }
        if (index < 0 && chapters.length > 0) {
            _playIndex(0)
            return
        }
        if (index >= 0) {
            _playIndex(index)
        }
    }

    function pause() {
        if (playState !== "playing") return
        if (_engine) _engine.pause()
        playState = "paused"
        _speaker(false)
        _pushSession(2)
    }

    // fully = true 时释放媒体会话（面板卡片消失）
    function stop(fully) {
        streamTimer.stop()
        if (_engine) {
            try { _engine.stop() } catch (e) {}
        }
        pollTimer.stop()
        _taskId = ""
        playSource = ""
        streamFallback = false
        playState = "idle"
        positionMs = 0
        downloadProgress = 0
        statusText = ""
        errorText = ""
        _speaker(false)
        if (fully === true) _endSession()
        else _pushSession(0)
    }

    function next() {
        if (!chapters || chapters.length === 0) return
        if (index + 1 < chapters.length) {
            _playIndex(index + 1)
        } else {
            Router.toast("已经是最后一章")
        }
    }

    function prev() {
        if (!chapters || chapters.length === 0) return
        if (index - 1 >= 0) {
            _playIndex(index - 1)
        } else {
            Router.toast("已经是第一章")
        }
    }

    function seek(ms) {
        if (durationMs <= 0) {
            positionMs = 0
            return
        }
        var target = Math.max(0, Math.min(durationMs, ms))
        if (_engine) {
            try { _engine.seek(target) } catch (e) {}
        }
        positionMs = target
        if (sessionActive) {
            try { mediaSession.position = Math.round(target) } catch (e2) {}
        }
    }

    function isCached(ch) {
        return ch ? ch.cached === true : false
    }

    // =====================================================================
    // 播放主流程：流式优先（/api/audio 直链 → MediaPlayer.source）
    //   流式失败/10s 未起播 → 自动回退旧的缓存流程（cache/add → 轮询 → file://）
    //   已落盘章节直接走本地缓存（离线可播）
    // =====================================================================
    function _playIndex(i) {
        if (!chapters || i < 0 || i >= chapters.length) return
        _playToken = _playToken + 1
        var token = _playToken
        streamTimer.stop()
        index = i
        positionMs = 0
        durationMs = 0
        downloadProgress = 0
        errorText = ""
        statusText = ""
        playState = "resolving"
        playSource = ""
        streamFallback = false
        trackChanged()
        _ensureSession()
        if (sessionActive) _pushSession(2)

        var ch = chapters[i]
        var bid = book ? ("" + book.bookid) : ""
        if (!bid || !ch) {
            _fail("播放信息不完整")
            return
        }

        if (ch.cached === true) {
            // 已落盘：直接本地播（不必再取直链）
            playSource = "cache"
            _findLocalAndPlay(bid, "" + ch.cid, token)
        } else {
            _decideAndPlay(bid, ch, token)
        }
    }

    // 读一次最新设置（本地 127.0.0.1，开销可忽略），决定未缓存章节怎么播：
    //   preferCache=true  → 跳过流式，直接「先缓存到本地再播放」
    //   preferCache=false → 流式优先，失败再回退缓存（默认）
    // 启动时同步一次设置（提示文案/首次判断用）；失败静默，播放前还会再读
    function refreshPreferCache() {
        Api.getSettings().then(function (res) {
            var s = res && res.settings ? res.settings : null
            if (s) player.preferCache = (s.preferCache === true)
        }).catch(function () {})
    }

    Component.onCompleted: refreshPreferCache()

    function _decideAndPlay(bid, ch, token) {
        Api.getSettings().then(function (res) {
            if (token !== player._playToken) return
            var s = res && res.settings ? res.settings : null
            if (s) player.preferCache = (s.preferCache === true)
            if (player.preferCache) {
                player._startPlaybackDownload(bid, ch, token)
            } else {
                player._resolveStream(bid, ch, token)
            }
        }).catch(function () {
            if (token !== player._playToken) return
            // 设置读不到：按默认（流式优先）继续，不阻断播放
            player._resolveStream(bid, ch, token)
        })
    }

    // 记住本次播放解析到的直链，回退缓存下载时复用（一次播放只调一次 /api/audio）
    function _rememberUrl(ch, url) {
        if (!ch || !url) return
        _resolvedUrls["" + ch.cid] = { "url": "" + url, "at": Date.now() }
    }

    function _recentUrl(ch) {
        if (!ch) return ""
        var e = _resolvedUrls["" + ch.cid]
        if (!e || !e.url) return ""
        if (Date.now() - e.at > _urlTtlMs) return ""
        return "" + e.url
    }

    // 第一步：/api/audio 解析直链（audioUrl 可直接当 MediaPlayer.source，不需要 Referer）。
    // 每次播放只请求这一次：失败直接报错，不自动再取（站点的取址接口重复调用会吃到
    // 404 干扰链接，且请求越密越容易被 WAF 冷却）。
    function _resolveStream(bid, ch, token) {
        playState = "resolving"
        statusText = "正在解析音频…"
        Api.audio("" + ch.url).then(function (res) {
            if (token !== player._playToken) return
            var url = res && res.audioUrl ? ("" + res.audioUrl) : ""
            if (url === "") {
                player._fail("取不到音频直链")
                return
            }
            player._rememberUrl(ch, url)
            player._startStream(url, bid, ch, token, res.durationMs || 0)
        }).catch(function (err) {
            if (token !== player._playToken) return
            player._fail(err.message || "取音频地址失败")
        })
    }

    // 第二步：直接播流（不打 /api/cache/add，不等下载）
    function _startStream(url, bid, ch, token, durMs) {
        if (token !== _playToken) return
        var eng = _ensureEngine()
        if (!eng) {
            // 离屏/无多媒体环境：不崩、不报 ReferenceError，UI 进入静音不可播状态
            audioUnavailable = true
            playState = "error"
            errorText = "当前环境不支持音频播放"
            statusText = ""
            Router.toast("当前环境不支持音频")
            if (sessionActive) _pushSession(0)
            return
        }
        playSource = "stream"
        try {
            eng.setSource("" + url)
            eng.play()
        } catch (e) {
            _fallbackToCache(bid, ch, token, "流式起播失败")
            return
        }
        positionMs = 0
        durationMs = durMs > 0 ? durMs : 0
        playState = "buffering"
        statusText = "缓冲中…"
        if (sessionActive) _pushSession(2)
        streamTimer.restart()
    }

    function _onStreamTimeout() {
        if (playSource !== "stream" || playState !== "buffering") return
        var ch = currentChapter
        var bid = book ? ("" + book.bookid) : ""
        _streamFailed(bid, ch, "流式缓冲超时")
    }

    // 流式起播/播放失败：不再重新取址，直接回退缓存；
    // 回退下载复用本次解析到的直链（见 _startPlaybackDownload），全程只请求一次 /api/audio。
    function _streamFailed(bid, ch, reason) {
        streamTimer.stop()
        _fallbackToCache(bid, ch, _playToken, reason)
    }

    // 流式失败 → 回退缓存流程（不再提 /api/cache/add 之外的请求）
    function _fallbackToCache(bid, ch, token, reason) {
        if (token !== _playToken) return
        streamTimer.stop()
        if (_engine) {
            try { _engine.stop() } catch (e) {}
        }
        playSource = "cache"
        streamFallback = true
        Router.toast("已切换为缓存播放")
        statusText = "已切换为缓存播放"
        if (!ch) {
            _fail("" + (reason || "播放失败"))
            return
        }
        if (ch.cached === true) {
            _findLocalAndPlay(bid, "" + ch.cid, token)
        } else {
            if (_taskId !== "") {
                _fail("已有下载任务进行中")
                return
            }
            _startPlaybackDownload(bid, ch, token)
        }
    }

    function _startPlaybackDownload(bid, ch, token) {
        if (_taskId !== "") {
            Router.toast("已有下载任务进行中")
            return
        }
        playSource = "cache"
        playState = "downloading"
        statusText = "正在下载…"
        _taskForPlayback = true
        _taskBook = book
        _taskChapter = ch
        _taskToken = token
        _pollCount = 0
        _pollErrors = 0

        Api.cacheAdd({
            bookid: bid,
            cid: "" + ch.cid,
            url: "" + ch.url,
            // 复用本次播放已解析到的直链，服务端不再二次取址（空串时服务端自行取址）
            audioUrl: player._recentUrl(ch),
            bookTitle: bookTitle,
            title: "" + ch.title,
            seq: ch.seq || 0
        }).then(function (res) {
            if (token !== player._playToken) return
            player._taskId = "" + (res.taskId || "")
            if (player._taskId === "") {
                player._fail("下载任务创建失败")
                return
            }
            pollTimer.restart()
        }).catch(function (err) {
            if (token !== player._playToken) return
            player._fail(err.message || "下载失败")
        })
    }

    function _findLocalAndPlay(bid, cid, token) {
        playSource = "cache"
        streamTimer.stop()
        playState = "loading"
        statusText = "读取本地缓存…"
        Api.cacheList().then(function (res) {
            if (token !== undefined && token !== player._playToken) return
            var items = res.items || []
            var found = null
            for (var i = 0; i < items.length; i++) {
                if (("" + items[i].bookid) === bid && ("" + items[i].cid) === cid) {
                    found = items[i]
                    break
                }
            }
            if (!found || !found.path) {
                player._fail("缓存文件不存在，请重新下载")
                return
            }
            if (player.currentChapter) {
                try {
                    player.currentChapter.cached = true
                    player.currentChapter.sizeBytes = found.sizeBytes || player.currentChapter.sizeBytes
                    player.currentChapter.durationMs = found.durationMs || player.currentChapter.durationMs
                } catch (e0) {}
            }
            player._playLocalPath("" + found.path, found.durationMs || 0)
        }).catch(function (err) {
            if (token !== undefined && token !== player._playToken) return
            player._fail(err.message || "读取缓存失败")
        })
    }

    function _playLocalPath(path, durMs) {
        streamTimer.stop()
        playSource = "cache"
        var eng = _ensureEngine()
        if (!eng) {
            // 离屏/无多媒体环境：不崩、不报 ReferenceError，UI 进入静音不可播状态
            audioUnavailable = true
            playState = "error"
            errorText = "当前环境不支持音频播放"
            statusText = ""
            Router.toast("当前环境不支持音频")
            if (sessionActive) _pushSession(0)
            return
        }
        var url = "file://" + path
        try {
            eng.setSource(url)
            eng.play()
        } catch (e) {
            _fail("播放失败: " + e)
            return
        }
        positionMs = 0
        durationMs = durMs > 0 ? durMs : 0
        playState = "playing"
        statusText = ""
        _speaker(true)
        _pushSession(1)
    }

    function _onEngineFinished() {
        streamTimer.stop()
        if (chapters && index + 1 < chapters.length) {
            _playIndex(index + 1)
        } else {
            playSource = ""
            playState = "idle"
            positionMs = durationMs
            _speaker(false)
            _pushSession(0)
            queueFinished()
        }
    }

    // 引擎进入真正播放：流式/缓存都在这里置 playing、给扬声器上电
    function _onEnginePlayingChanged(isPlaying) {
        if (!isPlaying) return
        streamTimer.stop()
        if (playState === "playing") return
        playState = "playing"
        statusText = ""
        _speaker(true)
        _pushSession(1)
    }

    function _onEngineError(msg) {
        var message = "" + (msg || "音频播放出错")
        // 流式阶段出错（取到直链后 error，或 10s 看门狗之前就报错）→ 回退缓存（复用已取直链，不再取址）
        if (playSource === "stream"
                && (playState === "buffering" || playState === "playing" || playState === "paused")) {
            var ch = currentChapter
            var bid = book ? ("" + book.bookid) : ""
            _streamFailed(bid, ch, message)
            return
        }
        if (playState === "playing" || playState === "paused" || playState === "buffering") {
            _fail(message)
        }
    }

    function _fail(msg) {
        streamTimer.stop()
        pollTimer.stop()
        _taskId = ""
        playSource = ""
        playState = "error"
        errorText = "" + (msg || "播放失败")
        statusText = ""
        downloadProgress = 0
        _speaker(false)
        if (sessionActive) _pushSession(0)
        Router.toast(errorText)
    }

    // =====================================================================
    // 下载任务轮询（单任务：播放下载 或 缓存下载）
    // =====================================================================
    Timer {
        id: pollTimer
        interval: 700
        repeat: true
        onTriggered: player._pollTask()
    }

    // 流式起播看门狗：10s 内没进 Playing 就回退缓存播放
    Timer {
        id: streamTimer
        interval: 10000
        repeat: false
        onTriggered: player._onStreamTimeout()
    }

    function _pollTask() {
        if (_taskId === "") {
            pollTimer.stop()
            return
        }
        Api.cacheTask(_taskId).then(function (res) {
            var t = res.task || {}
            var total = t.total || 0
            var got = t.received || 0
            var p = total > 0 ? Math.min(0.99, got / total) : 0

            if (t.state === "done") {
                pollTimer.stop()
                player._onTaskDone()
                return
            }
            if (t.state === "error") {
                pollTimer.stop()
                player._onTaskFail(t.error || "下载失败")
                return
            }

            player._pollCount = player._pollCount + 1
            if (player._pollCount > 900) {   // ≈10 分钟
                pollTimer.stop()
                player._onTaskFail("下载超时")
                return
            }
            if (player._taskForPlayback) {
                player.downloadProgress = p
                player.statusText = total > 0 ? ("下载中 " + Math.round(p * 100) + "%") : "下载中…"
            } else {
                player.cacheProgress(player._taskBook ? ("" + player._taskBook.bookid) : "",
                                     "缓存中 " + Math.round(p * 100) + "%", p)
            }
        }).catch(function (err) {
            player._pollErrors = player._pollErrors + 1
            if (player._pollErrors >= 6) {
                pollTimer.stop()
                player._onTaskFail(err.message || "下载失败")
            }
        })
    }

    function _onTaskDone() {
        // 用户在下载期间切了章节：丢弃旧任务结果（新流程会重新建任务）
        if (_taskForPlayback && _taskToken !== _playToken) {
            _taskId = ""
            _taskForPlayback = false
            _taskChapter = null
            _taskBook = null
            return
        }
        var bk = _taskBook
        var ch = _taskChapter
        var wasPlayback = _taskForPlayback
        _taskId = ""
        _taskForPlayback = false
        _taskChapter = null

        if (ch) {
            try { ch.cached = true } catch (e0) {}
            if (bk) cacheChanged("" + bk.bookid, "" + ch.cid)
        }

        if (wasPlayback) {
            downloadProgress = 1
            var bid = bk ? ("" + bk.bookid) : ""
            var cid = ch ? ("" + ch.cid) : ""
            _taskBook = null
            if (bid !== "" && cid !== "") _findLocalAndPlay(bid, cid)
            else _fail("下载完成但缺少章节信息")
            return
        }

        _taskBook = null
        cacheDone = cacheDone + 1
        if (ch) Router.toast("已缓存：" + ("" + (ch.title || "")))
        // 继续整册缓存队列
        if (_cacheQueue && _cacheQueueIndex + 1 < _cacheQueue.length) {
            _cacheQueueIndex = _cacheQueueIndex + 1
            _nextCacheQueue()
        } else if (_cacheQueue) {
            _cacheQueue = null
            cacheProgress(_cacheBookRef ? ("" + _cacheBookRef.bookid) : "", "缓存完成", 1)
            Router.toast("本册缓存完成")
        }
    }

    function _onTaskFail(msg) {
        var wasPlayback = _taskForPlayback
        _taskId = ""
        _taskForPlayback = false
        _taskChapter = null
        _taskBook = null
        _cacheQueue = null
        if (wasPlayback) {
            _fail(msg)
        } else {
            cacheProgress("", "" + (msg || "缓存失败"), 0)
            Router.toast("缓存失败：" + (msg || ""))
        }
    }

    // =====================================================================
    // 缓存（本页按钮用；播放中进入下载会互相排队）
    // =====================================================================
    function cacheChapter(ch) {
        if (!book || !ch) {
            Router.toast("没有可缓存的章节")
            return
        }
        if (ch.cached === true) {
            Router.toast("本章已缓存")
            return
        }
        if (_taskId !== "") {
            Router.toast("已有下载任务进行中")
            return
        }
        _taskForPlayback = false
        _taskBook = book
        _taskChapter = ch
        _pollCount = 0
        _pollErrors = 0
        cacheDone = 0
        cacheTotal = 1
        cacheProgress("" + book.bookid, "开始缓存…", 0)
        Api.cacheAdd({
            bookid: "" + book.bookid,
            cid: "" + ch.cid,
            url: "" + ch.url,
            bookTitle: bookTitle,
            title: "" + ch.title,
            seq: ch.seq || 0
        }).then(function (res) {
            player._taskId = "" + (res.taskId || "")
            if (player._taskId === "") {
                player._onTaskFail("下载任务创建失败")
                return
            }
            pollTimer.restart()
        }).catch(function (err) {
            player._onTaskFail(err.message || "缓存失败")
        })
    }

    function cacheBook(bk, chs) {
        if (!bk || !chs || chs.length === 0) {
            Router.toast("没有可缓存的章节")
            return
        }
        if (_taskId !== "") {
            Router.toast("已有下载任务进行中")
            return
        }
        var pending = []
        for (var i = 0; i < chs.length; i++) {
            if (chs[i].cached !== true) pending.push(chs[i])
        }
        if (pending.length === 0) {
            Router.toast("本册已全部缓存")
            return
        }
        _cacheBookRef = bk
        _cacheQueue = pending
        _cacheQueueIndex = 0
        cacheDone = 0
        cacheTotal = pending.length
        cacheProgress("" + bk.bookid, "开始缓存 0/" + cacheTotal, 0)
        _nextCacheQueue()
    }

    function _nextCacheQueue() {
        if (!_cacheQueue) return
        if (_cacheQueueIndex >= _cacheQueue.length) {
            _cacheQueue = null
            cacheProgress(_cacheBookRef ? ("" + _cacheBookRef.bookid) : "", "缓存完成", 1)
            Router.toast("本册缓存完成")
            return
        }
        if (_taskId !== "") return
        _taskForPlayback = false
        _taskBook = _cacheBookRef
        _taskChapter = _cacheQueue[_cacheQueueIndex]
        _pollCount = 0
        _pollErrors = 0
        Router.toast("缓存第 " + (cacheDone + 1) + "/" + cacheTotal + " 章")
        cacheProgress(_cacheBookRef ? ("" + _cacheBookRef.bookid) : "",
                      "缓存中 " + (cacheDone + 1) + "/" + cacheTotal,
                      cacheDone / cacheTotal)
        Api.cacheAdd({
            bookid: "" + _cacheBookRef.bookid,
            cid: "" + _taskChapter.cid,
            url: "" + _taskChapter.url,
            bookTitle: "" + (_cacheBookRef.title || ""),
            title: "" + (_taskChapter.title || ""),
            seq: _taskChapter.seq || 0
        }).then(function (res) {
            player._taskId = "" + (res.taskId || "")
            if (player._taskId === "") {
                player._onTaskFail("下载任务创建失败")
                return
            }
            pollTimer.restart()
        }).catch(function (err) {
            player._onTaskFail(err.message || "缓存失败")
        })
    }

    // =====================================================================
    // 音频引擎（动态创建；失败静默降级）
    // =====================================================================
    function _ensureEngine() {
        if (_engine) return _engine
        if (_engineTried) return null
        _engineTried = true
        var comp = null
        try {
            comp = Qt.createComponent("PlayerEngine.qml")
        } catch (e) {
            comp = null
        }
        if (!comp || comp.status !== Component.Ready) {
            engineAvailable = false
            return null
        }
        var obj = null
        try {
            obj = comp.createObject(player)
        } catch (e2) {
            obj = null
        }
        if (!obj) {
            engineAvailable = false
            return null
        }
        _engine = obj
        engineAvailable = true
        try {
            obj.finished.connect(function () { player._onEngineFinished() })
            obj.failed.connect(function (msg) { player._onEngineError(msg) })
            obj.playingChanged.connect(function () { player._onEnginePlayingChanged(obj.playing) })
            obj.positionChanged.connect(function () { player.positionMs = Math.round(obj.position) })
            obj.durationChanged.connect(function () {
                if (obj.duration > 0) player.durationMs = Math.round(obj.duration)
            })
        } catch (e3) {}
        return obj
    }

    // =====================================================================
    // 宿主 mediaSession 接管（typeof 守卫）
    // =====================================================================
    function _ensureSession() {
        if (sessionActive) return
        try {
            if (typeof mediaSession === "undefined" || !mediaSession) return
            if (typeof mediaSession.begin !== "function") return
            if (mediaSession.begin(pluginId)) {
                sessionActive = true
                _pushSession(playState === "playing" ? 1 : 2)
            }
        } catch (e) {}
    }

    function _endSession() {
        try {
            if (sessionActive && typeof mediaSession !== "undefined" && mediaSession
                    && typeof mediaSession.end === "function") {
                mediaSession.end(pluginId)
            }
        } catch (e) {}
        sessionActive = false
    }

    // st: 0 Stopped / 1 Playing / 2 Paused（与 MediaSession 枚举数值一致，
    // 避免 import com.github.penuniverse 在纯 QtQuick 环境失败）
    function _pushSession(st) {
        if (!sessionActive) return
        try {
            if (typeof mediaSession === "undefined" || !mediaSession) return
            mediaSession.title = chapterTitle
            mediaSession.artist = artist
            mediaSession.album = bookTitle
            mediaSession.cover = cover
            mediaSession.duration = durationMs > 0 ? Math.round(durationMs) : 0
            mediaSession.position = positionMs > 0 ? Math.round(positionMs) : 0
            mediaSession.playState = st
            if (typeof mediaSession.setLyrics === "function") mediaSession.setLyrics("", "")
        } catch (e) {}
    }

    Connections {
        target: (typeof mediaSession !== "undefined" && mediaSession) ? mediaSession : null

        function onPlayRequested() { player.play() }
        function onPauseRequested() { player.pause() }
        function onToggleRequested() { player.toggle() }
        function onNextRequested() { player.next() }
        function onPrevRequested() { player.prev() }
        function onStopRequested() { player.stop(true) }
        function onSeekRequested(ms) { player.seek(ms) }
        function onSessionRevoked() {
            // 被别的插件接管：停播但不 end（handle 已失效）
            if (player._engine) {
                try { player._engine.stop() } catch (e) {}
            }
            player.sessionActive = false
            player.playState = "paused"
            player._speaker(false)
        }
        function onOpenRequested() {
            Router.go("PlayerPage")
        }
    }

    // =====================================================================
    // 扬声器上电（只在真实播放时执行；命令失败静默）
    // =====================================================================
    function _speaker(on) {
        if (speakerOn === on) return
        try {
            if (typeof shell === "undefined" || !shell || typeof shell.exec !== "function") return
            var action = on ? "Open" : "Close"
            shell.exec("ubus call eq_drc_process.output.rpc control '{\"action\":\"" + action + "\"}'")
            speakerOn = on
        } catch (e) {}
    }
}
