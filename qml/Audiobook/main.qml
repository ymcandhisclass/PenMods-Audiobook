import QtQuick 2.12
import "Api.js" as Api

// PenMods-Audiobook 插件页根对象（800x254）
//
// 契约：
//   - 宿主注入 pluginName；根对象发射 backButtonClicked() 即被宿主关闭
//   - 页面栈：currentPage + Loader + 120ms 水平过渡
//   - 服务引导：/health 失败 → shell.exec("sh <plugin>/run_server.sh")（100ms 级阻塞）
//     失败再试 shell.startDetached；300ms 轮询 /health 最多 8s；15s 看门狗，连续 3 次失败重启
//   - 所有宿主对象 typeof 守卫：脱离 PenMods（PyQt5 离屏）时进入只读演示态，不崩
//   - 离线态：ErrorOverlay 提示查看 server.log
Rectangle {
    id: root

    width: parent ? parent.width : 800
    height: parent ? parent.height : 254
    color: Theme.bg
    clip: true

    property string pluginName: ""
    property string pluginDir: ""
    property string serverScript: ""

    property string currentPage: "HomePage"
    property var pageParams: ({})
    property var pageStack: []
    // 当前页实例（调试/自测读取用）
    readonly property var pageItem: pageLoader.item
    property int slideDir: 1

    property bool serverReady: false
    property bool serverDown: false
    property bool booting: false
    property int watchdogFailures: 0
    property bool bootAttempted: false
    property bool detachAttempted: false
    property bool demoMode: false     // 无宿主 shell：只读演示态
    property string toastText: ""

    signal backButtonClicked()

    // 宿主若有 show() 会调用；没有就保持 visible（不要设 visible:false）
    function show() {
        visible = true
    }

    // =====================================================================
    // 页面栈
    // =====================================================================
    function go(page, params) {
        if (!page) return
        if (page === currentPage) {
            pageParams = params || ({})
            return
        }
        pageStack = pageStack.concat([{ page: currentPage, params: pageParams }])
        _loadPage(page, params || ({}), 1)
    }

    function back() {
        if (pageStack && pageStack.length > 0) {
            var last = pageStack[pageStack.length - 1]
            pageStack = pageStack.slice(0, pageStack.length - 1)
            _loadPage(last.page, last.params || ({}), -1)
        } else {
            backButtonClicked()
        }
    }

    function _loadPage(page, params, direction) {
        currentPage = page
        pageParams = params || ({})
        slideDir = direction
        var url = Qt.resolvedUrl("pages/" + page + ".qml")
        var injected = false
        try {
            // Qt 5.15：setSource(url, properties) 在页面 Component.onCompleted 之前注入初始属性。
            // 页面统一由 onLoaded 里的 start() 启动，所以即使这里退化也只是多一层保障。
            pageLoader.setSource(url, { "params": pageParams })
            injected = true
        } catch (e) {
            injected = false
        }
        if (!injected) {
            pageLoader.source = url
        }
    }

    function _updateTheme() {
        Theme.screenW = width
        Theme.screenH = height
        Theme.s = height > 0 ? height / Theme.designH : 1.0
    }

    function toast(message) {
        toastText = "" + (message || "")
        toastTimer.restart()
    }

    // =====================================================================
    // 路径推导：pluginDir / run_server.sh
    // main.qml 在 <plugin>/qml/Audiobook/，脚本在 <plugin>/run_server.sh
    // =====================================================================
    function _localPath(url) {
        var s = "" + url
        if (s.indexOf("file://") === 0) s = s.substring(7)
        try { s = decodeURIComponent(s) } catch (e) {}
        return s
    }

    function _dirName(p) {
        var s = "" + p
        var i = Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\"))
        if (i > 0) return s.substring(0, i)
        return s
    }

    function _deriveServerScript() {
        var p = ""
        try { p = _localPath(Qt.resolvedUrl("../../run_server.sh")) } catch (e) {}
        if (p === "" || p.indexOf("run_server.sh") < 0) {
            // 兜底：模块目录往上两级
            var mod = ""
            try { mod = _localPath(Qt.resolvedUrl(".")) } catch (e2) {}
            p = _dirName(_dirName(mod)) + "/run_server.sh"
        }
        return p
    }

    // =====================================================================
    // 服务引导 / 看门狗
    // =====================================================================
    function _launchServer(useDetach) {
        try {
            if (typeof shell === "undefined" || !shell) return false
            var cmd = "sh " + serverScript
            if (useDetach) {
                if (typeof shell.startDetached !== "function") return false
                shell.startDetached(cmd)
                detachAttempted = true
                return true
            }
            if (typeof shell.exec !== "function") return false
            shell.exec(cmd)          // 脚本内部 nohup 后台化，约 100ms 返回
            return true
        } catch (e) {
            return false
        }
    }

    function _boot() {
        serverDown = false
        booting = true
        bootAttempted = true
        detachAttempted = false
        Api.health(2500).then(function () {
            root._serverUp()
        }).catch(function () {
            if (!root._launchServer(false)) {
                // 没有 shell（离屏预览）：进入演示态，等页面自己显示空/离线内容
                root.demoMode = true
                root.booting = false
                root.serverDown = true
                return
            }
            root.bootPoll.start()
            root.bootDeadline.restart()
            root.detachTimer.restart()
        })
    }

    function _retry() {
        if (demoMode && (typeof shell === "undefined" || !shell)) {
            // 演示态没有可拉起服务的宿主能力，只重新探一次
            Api.health(2000).then(function () { root._serverUp() }).catch(function () { root.serverDown = true })
            return
        }
        demoMode = false
        serverDown = false
        serverReady = false
        _boot()
    }

    function _serverUp() {
        serverReady = true
        serverDown = false
        booting = false
        watchdogFailures = 0
        bootPoll.stop()
        bootDeadline.stop()
        detachTimer.stop()
    }

    Timer {
        id: bootPoll
        interval: 300
        repeat: true
        onTriggered: {
            Api.health(1500).then(function () {
                root._serverUp()
            }).catch(function () {})
        }
    }

    Timer {
        id: bootDeadline
        interval: 8000
        repeat: false
        onTriggered: {
            if (!root.serverReady) {
                root.booting = false
                root.serverDown = true
                bootPoll.stop()
            }
        }
    }

    // shell.exec 主路径失败 4s 后，用 startDetached 再试一次
    Timer {
        id: detachTimer
        interval: 4000
        repeat: false
        onTriggered: {
            if (!root.serverReady && !root.detachAttempted) {
                root._launchServer(true)
            }
        }
    }

    // 15s 看门狗：连续 3 次失败重启服务
    Timer {
        id: watchdog
        interval: 15000
        repeat: true
        onTriggered: {
            if (root.booting || root.serverDown) return
            Api.health(3000).then(function () {
                root.watchdogFailures = 0
                root.serverReady = true
            }).catch(function () {
                root.watchdogFailures = root.watchdogFailures + 1
                root.serverReady = false
                if (root.watchdogFailures >= 3) {
                    root.watchdogFailures = 0
                    root.booting = true
                    if (!root._launchServer(false)) root._launchServer(true)
                    bootPoll.start()
                    bootDeadline.restart()
                }
            })
        }
    }

    // =====================================================================
    // 页面容器 + 120ms 水平过渡
    // =====================================================================
    Loader {
        id: pageLoader
        anchors.fill: parent
        x: 0
        opacity: 1
        property bool animating: false

        Behavior on x {
            enabled: pageLoader.animating
            NumberAnimation { duration: 120; easing.type: Easing.OutCubic }
        }
        Behavior on opacity {
            enabled: pageLoader.animating
            NumberAnimation { duration: 120; easing.type: Easing.OutCubic }
        }

        onLoaded: {
            var it = item
            if (it) {
                // 页面这里才启动：params 一定已就绪（setSource 注入失败时也能兜住）
                try {
                    if (typeof it.params !== "undefined") it.params = root.pageParams
                } catch (e) {}
                try {
                    if (typeof it.start === "function") it.start()
                } catch (e2) {}
            }
            pageLoader.animating = false
            pageLoader.x = root.slideDir * 36 * Theme.s
            pageLoader.opacity = 0
            slideTimer.restart()
        }

        onStatusChanged: {
            if (status === Loader.Error) root.toast("页面加载失败：" + root.currentPage)
        }
    }

    Timer {
        id: slideTimer
        interval: 16
        repeat: false
        onTriggered: {
            pageLoader.animating = true
            pageLoader.x = 0
            pageLoader.opacity = 1
        }
    }

    // =====================================================================
    // 浮层
    // =====================================================================
    ErrorOverlay {
        anchors.fill: parent
        z: 200
        visible: root.serverDown
        message: root.demoMode ? "没有检测到本地服务（只读演示态）" : "本地服务未启动"
        hint: root.demoMode
              ? "当前环境没有 PenMods shell，无法自动拉起服务；接口可用后点重试"
              : "请查看插件目录下的 server.log，然后点重试"
        onRetryClicked: root._retry()
    }

    Toast {
        anchors.fill: parent
        z: 300
        text: root.toastText
    }

    Timer {
        id: toastTimer
        interval: 1800
        repeat: false
        onTriggered: root.toastText = ""
    }

    // =====================================================================
    // 启动
    // =====================================================================
    Component.onCompleted: {
        _updateTheme()
        Router.host = root
        serverScript = _deriveServerScript()
        pluginDir = _dirName(serverScript)
        _loadPage("HomePage", ({}), 1)
        _boot()
        watchdog.start()
    }

    onWidthChanged: _updateTheme()
    onHeightChanged: _updateTheme()
}
