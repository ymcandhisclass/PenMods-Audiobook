import QtQuick 2.12
import ".."
import "../components"
import "../Api.js" as Api
import "../Format.js" as Format

// 设置页：GET/POST /api/settings（音源节点 / 缓存上限 / 请求间隔 / 播放方式 preferCache），
// 清空缓存、服务状态（GET /health）、版本
// 布局：两列（左列 4 个设置项，右列 清空缓存/服务状态/版本），254 高内完整可见；
//       外层仍包 Flickable，小屏/字体放大时可滚动。
Item {
    id: page

    width: parent ? parent.width : 800
    height: parent ? parent.height : 254
    property var params: ({})

    property var settings: ({ node: 1, cacheLimitMB: 1024, requestIntervalMs: 1200, preferCache: false, version: "0.1.0", siteStatus: "" })
    property bool loading: true
    property string errorText: ""
    property string healthText: "服务状态未知"
    property bool pendingClear: false

    function load() {
        page.loading = true
        page.errorText = ""
        Api.getSettings().then(function (res) {
            page.settings = res.settings || page.settings
            try { Player.preferCache = page.settings.preferCache === true } catch (e0) {}
            page.loading = false
        }).catch(function (err) {
            page.loading = false
            page.errorText = err.message || "加载设置失败"
        })
        page.refreshHealth()
    }

    function refreshHealth() {
        Api.health(2000).then(function (res) {
            page.healthText = "运行中 · v" + (res.version || "?") + " · pid " + (res.pid || "?")
        }).catch(function () {
            page.healthText = "未连接（看 server.log）"
        })
    }

    function save(patch) {
        Api.saveSettings(patch).then(function (res) {
            if (res.settings) {
                page.settings = res.settings
                // 让播放器立刻用上新的「播放方式」（每次播放前也会再读一次设置）
                Player.preferCache = res.settings.preferCache === true
            }
            Router.toast("已保存")
        }).catch(function (err) {
            Router.toast(err.message || "保存失败")
        })
    }

    // 用新对象替换 settings（var 属性内部字段变化不会触发绑定更新）
    function _apply(patch) {
        var s = ({})
        var base = page.settings || ({})
        for (var k in base) s[k] = base[k]
        for (var k2 in patch) s[k2] = patch[k2]
        page.settings = s
        page.save(patch)
    }

    function setNode(n) {
        if (page.settings.node === n) return
        page._apply({ node: n })
    }

    // 播放方式：false = 流式播放（默认，边听边缓冲）；true = 先缓存到本地再播放
    function setPreferCache(v) {
        if ((page.settings.preferCache === true) === (v === true)) return
        page._apply({ preferCache: v === true })
    }

    function changeCacheLimit(delta) {
        var v = (page.settings.cacheLimitMB || 1024) + delta
        v = Math.max(256, Math.min(8192, v))
        page._apply({ cacheLimitMB: v })
    }

    function changeInterval(delta) {
        var v = (page.settings.requestIntervalMs || 1200) + delta
        v = Math.max(500, Math.min(5000, v))
        page._apply({ requestIntervalMs: v })
    }

    function clearAll() {
        if (!page.pendingClear) {
            page.pendingClear = true
            Router.toast("再点一次确认清空全部缓存")
            confirmTimer.restart()
            return
        }
        page.pendingClear = false
        Api.cacheDelete({ all: true }).then(function () {
            Router.toast("缓存已清空")
        }).catch(function (err) {
            Router.toast(err.message || "清空失败")
        })
    }

    Timer {
        id: confirmTimer
        interval: 3500
        repeat: false
        onTriggered: page.pendingClear = false
    }

    property bool _started: false

    function start() {
        if (_started) return
        _started = true
        load()
    }

    Component.onCompleted: {
        if (Theme.screenH === Theme.designH) Theme.sync(width, height)
        start()
    }

    TitleBar {
        id: bar
        width: page.width
        title: "设置"
        showBack: true
        onBackClicked: Router.back()
    }

    Flickable {
        id: flick
        anchors.top: bar.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.leftMargin: Theme.spacingLarge
        anchors.rightMargin: Theme.spacingLarge
        clip: true
        contentWidth: width
        contentHeight: contentRow.height + 2 * Theme.spacingNormal
        boundsBehavior: Flickable.StopAtBounds

        Row {
            id: contentRow
            y: Theme.spacingSmall
            width: flick.width
            spacing: Theme.spacingLarge

            // ---------------- 左列：3 个设置项 ----------------
            Column {
                id: leftCol
                width: Math.max(0, (contentRow.width - contentRow.spacing) * 0.58)
                spacing: Theme.spacingSmall

                // 音源节点
                Row {
                    width: leftCol.width
                    height: Theme.touchMin
                    spacing: Theme.spacingSmall

                    Text {
                        width: 72 * Theme.s
                        height: parent.height
                        verticalAlignment: Text.AlignVCenter
                        text: "音源节点"
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontSmall
                        elide: Text.ElideRight
                    }

                    Row {
                        height: parent.height
                        spacing: Theme.spacingSmall

                        Repeater {
                            model: [1, 2, 3, 4]
                            delegate: Item {
                                width: Math.max(Theme.touchMin, 30 * Theme.s)
                                height: parent.height
                                Rectangle {
                                    anchors.fill: parent
                                    radius: Theme.radiusMedium
                                    color: page.settings.node === modelData ? Theme.primary : Theme.card
                                    border.color: Theme.border
                                    border.width: 1
                                    Text {
                                        anchors.centerIn: parent
                                        text: "节点 " + modelData
                                        color: page.settings.node === modelData ? "#FFFFFF" : Theme.text
                                        font.pixelSize: Theme.fontSmall
                                    }
                                }
                                MouseArea {
                                    anchors.fill: parent
                                    onClicked: page.setNode(modelData)
                                }
                            }
                        }
                    }
                }

                // 缓存上限
                Row {
                    width: leftCol.width
                    height: Theme.touchMin
                    spacing: Theme.spacingSmall

                    Text {
                        width: 72 * Theme.s
                        height: parent.height
                        verticalAlignment: Text.AlignVCenter
                        text: "缓存上限"
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontSmall
                        elide: Text.ElideRight
                    }

                    Item {
                        width: Theme.touchMin
                        height: parent.height
                        Rectangle {
                            anchors.fill: parent
                            radius: Theme.radiusMedium
                            color: Theme.card
                            Text {
                                anchors.centerIn: parent
                                text: "−"
                                color: Theme.text
                                font.pixelSize: Theme.fontLarge
                            }
                        }
                        MouseArea {
                            anchors.fill: parent
                            onClicked: page.changeCacheLimit(-256)
                        }
                    }

                    Text {
                        width: Math.max(Theme.touchMin * 2, 64 * Theme.s)
                        height: parent.height
                        verticalAlignment: Text.AlignVCenter
                        horizontalAlignment: Text.AlignHCenter
                        text: (page.settings.cacheLimitMB || 0) + " MB"
                        color: Theme.text
                        font.pixelSize: Theme.fontBody
                    }

                    Item {
                        width: Theme.touchMin
                        height: parent.height
                        Rectangle {
                            anchors.fill: parent
                            radius: Theme.radiusMedium
                            color: Theme.card
                            Text {
                                anchors.centerIn: parent
                                text: "+"
                                color: Theme.text
                                font.pixelSize: Theme.fontLarge
                            }
                        }
                        MouseArea {
                            anchors.fill: parent
                            onClicked: page.changeCacheLimit(256)
                        }
                    }
                }

                // 请求间隔
                Row {
                    width: leftCol.width
                    height: Theme.touchMin
                    spacing: Theme.spacingSmall

                    Text {
                        width: 72 * Theme.s
                        height: parent.height
                        verticalAlignment: Text.AlignVCenter
                        text: "请求间隔"
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontSmall
                        elide: Text.ElideRight
                    }

                    Item {
                        width: Theme.touchMin
                        height: parent.height
                        Rectangle {
                            anchors.fill: parent
                            radius: Theme.radiusMedium
                            color: Theme.card
                            Text {
                                anchors.centerIn: parent
                                text: "−"
                                color: Theme.text
                                font.pixelSize: Theme.fontLarge
                            }
                        }
                        MouseArea {
                            anchors.fill: parent
                            onClicked: page.changeInterval(-100)
                        }
                    }

                    Text {
                        width: Math.max(Theme.touchMin * 2, 64 * Theme.s)
                        height: parent.height
                        verticalAlignment: Text.AlignVCenter
                        horizontalAlignment: Text.AlignHCenter
                        text: (page.settings.requestIntervalMs || 0) + " ms"
                        color: Theme.text
                        font.pixelSize: Theme.fontBody
                    }

                    Item {
                        width: Theme.touchMin
                        height: parent.height
                        Rectangle {
                            anchors.fill: parent
                            radius: Theme.radiusMedium
                            color: Theme.card
                            Text {
                                anchors.centerIn: parent
                                text: "+"
                                color: Theme.text
                                font.pixelSize: Theme.fontLarge
                            }
                        }
                        MouseArea {
                            anchors.fill: parent
                            onClicked: page.changeInterval(100)
                        }
                    }
                }

                // 播放方式：流式播放 / 先缓存后播放（preferCache）
                Row {
                    width: leftCol.width
                    height: Theme.touchMin
                    spacing: Theme.spacingSmall

                    Text {
                        width: 72 * Theme.s
                        height: parent.height
                        verticalAlignment: Text.AlignVCenter
                        text: "播放方式"
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontSmall
                        elide: Text.ElideRight
                    }

                    Row {
                        height: parent.height
                        spacing: Theme.spacingSmall

                        Repeater {
                            model: [
                                { "v": false, "t": "流式播放" },
                                { "v": true, "t": "先缓存后播" }
                            ]
                            delegate: Item {
                                width: Math.max(Theme.touchMin, 62 * Theme.s)
                                height: parent.height
                                property bool active: (page.settings.preferCache === true) === modelData.v
                                Rectangle {
                                    anchors.fill: parent
                                    radius: Theme.radiusMedium
                                    color: active ? Theme.primary : Theme.card
                                    border.color: Theme.border
                                    border.width: 1
                                    Text {
                                        anchors.centerIn: parent
                                        text: modelData.t
                                        color: active ? "#FFFFFF" : Theme.text
                                        font.pixelSize: Theme.fontSmall
                                    }
                                }
                                MouseArea {
                                    anchors.fill: parent
                                    onClicked: page.setPreferCache(modelData.v)
                                }
                            }
                        }
                    }
                }
            }

            // ---------------- 右列：清空缓存 / 服务状态 / 版本 ----------------
            Column {
                id: rightCol
                width: Math.max(0, contentRow.width - leftCol.width - contentRow.spacing)
                spacing: Theme.spacingSmall

                Item {
                    width: Math.max(Theme.touchMin, 96 * Theme.s)
                    height: Theme.touchMin
                    Rectangle {
                        anchors.fill: parent
                        radius: Theme.radiusMedium
                        color: page.pendingClear ? Theme.danger : Theme.card
                        border.color: Theme.border
                        border.width: 1
                        Text {
                            anchors.centerIn: parent
                            text: page.pendingClear ? "确认清空缓存" : "清空缓存"
                            color: Theme.text
                            font.pixelSize: Theme.fontSmall
                        }
                    }
                    MouseArea {
                        anchors.fill: parent
                        onClicked: page.clearAll()
                    }
                }

                Row {
                    width: rightCol.width
                    height: Theme.touchMin
                    spacing: Theme.spacingSmall

                    Text {
                        width: 72 * Theme.s
                        height: parent.height
                        verticalAlignment: Text.AlignVCenter
                        text: "服务状态"
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontSmall
                        elide: Text.ElideRight
                    }

                    Text {
                        width: Math.max(0, rightCol.width - 72 * Theme.s
                                        - Math.max(Theme.touchMin, 40 * Theme.s)
                                        - 2 * Theme.spacingSmall)
                        height: parent.height
                        verticalAlignment: Text.AlignVCenter
                        text: page.healthText
                        color: page.healthText.indexOf("运行中") === 0 ? Theme.success : Theme.danger
                        font.pixelSize: Theme.fontTiny
                        elide: Text.ElideRight
                    }

                    Item {
                        width: Math.max(Theme.touchMin, 40 * Theme.s)
                        height: parent.height
                        Rectangle {
                            anchors.fill: parent
                            radius: Theme.radiusMedium
                            color: Theme.card
                            Text {
                                anchors.centerIn: parent
                                text: "刷新"
                                color: Theme.text
                                font.pixelSize: Theme.fontSmall
                            }
                        }
                        MouseArea {
                            anchors.fill: parent
                            onClicked: page.refreshHealth()
                        }
                    }
                }

                Text {
                    width: rightCol.width
                    text: "Audiobook " + (page.settings.version ? ("v" + page.settings.version) : "v0.1.0")
                          + " · PenMods-Audiobook"
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontTiny
                    elide: Text.ElideRight
                }
            }
        }
    }

    Loading {
        anchors.centerIn: parent
        visible: page.loading
        text: "正在加载"
    }

    Text {
        anchors.centerIn: parent
        width: parent.width - 4 * Theme.spacingXLarge
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.WordWrap
        visible: !page.loading && page.errorText !== ""
        text: page.errorText
        color: Theme.textMuted
        font.pixelSize: Theme.fontBody
    }
}
