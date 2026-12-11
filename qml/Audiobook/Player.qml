pragma Singleton
import QtQuick 2.12
import "Api.js" as Api

// 全局播放器（长寿命单例，页面 destroy 后继续播）
//
// 后端是"先下载后播放"：POST /api/cache/add → 轮询 /api/cache/task 到 done
// → GET /api/cache 找本地 path → MediaPlayer 播 file:// 路径。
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
        if (playState === "downloading" || playState === "loading") return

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
        _pushSession(2)
    }

    // fully = true 时释放媒体会话（面板卡片消失）
    function stop(fully) {
        if (_engine) {
            try { _engine.stop() } catch (e) {}
        }
        pollTimer.stop()
        _taskId = ""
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
    // 播放主流程：缓存检查 → 下载 → 本地播放
    // =====================================================================
    function _playIndex(i) {
        if (!chapters || i < 0 || i >= chapters.length) return
        _playToken = _playToken + 1
        var token = _playToken
        index = i
        positionMs = 0
        durationMs = 0
        downloadProgress = 0
        errorText = ""
        statusText = ""
        playState = "loading"
        trackChanged()
        _ensureSession()

        var ch = chapters[i]
        var bid = book ? ("" + book.bookid) : ""
        if (!bid || !ch) {
            _fail("播放信息不完整")
            return
        }

        if (ch.cached === true) {
            _findLocalAndPlay(bid, "" + ch.cid, token)
        } else {
            _startPlaybackDownload(bid, ch, token)
        }
    }

    function _startPlaybackDownload(bid, ch, token) {
        if (_taskId !== "") {
            Router.toast("已有下载任务进行中")
            return
        }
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
        if (chapters && index + 1 < chapters.length) {
            _playIndex(index + 1)
        } else {
            playState = "idle"
            positionMs = durationMs
            _speaker(false)
            _pushSession(0)
            queueFinished()
        }
    }

    function _onEngineError(msg) {
        if (playState === "playing" || playState === "paused") {
            _fail("" + (msg || "音频播放出错"))
        }
    }

    function _fail(msg) {
        pollTimer.stop()
        _taskId = ""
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
