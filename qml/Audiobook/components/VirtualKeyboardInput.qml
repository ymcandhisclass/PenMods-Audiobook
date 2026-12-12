import QtQuick 2.12
import ".."

// 虚拟键盘输入层
// 1) 真机：运行时动态创建 components/HostKeyboard.qml（根节点为宿主原生 YPagePopHelper，
//    YInputPage 走 incubateObject(containerItem) 才能正常显示）——照抄 BiliPocket 真机实现。
//    不能静态 import qrc，HostKeyboard.qml 也不进 qmldir，否则离屏预览加载失败。
// 2) 开发机/离屏（无宿主 qrc:/qml/commons）：创建失败 → fallback，显示自绘 ASCII 键盘。
Item {
    id: kb

    property string title: "输入"
    property string text: ""
    property var hostKeyboard: null
    property bool fallback: true

    signal accepted(string value)
    signal cancelled()

    width: parent ? parent.width : 800
    height: parent ? parent.height : 254
    z: 500

    readonly property real gap: 1
    readonly property real keyH: 40
    readonly property real rowW: Math.max(0, width - 2 * Theme.spacingLarge)

    Rectangle {
        anchors.fill: parent
        color: Theme.overlay
    }

    MouseArea {
        anchors.fill: parent
        // 吃掉下层点击
    }

    // ---------------- 自绘 ASCII 兜底键盘 ----------------
    Rectangle {
        id: panel
        anchors.fill: parent
        visible: kb.fallback
        color: Theme.bg

        // 已输入内容
        Rectangle {
            id: display
            x: Theme.spacingLarge
            y: 3
            width: kb.width - 2 * Theme.spacingLarge
            height: 36
            radius: Theme.radiusSmall
            color: Theme.card
            border.color: Theme.border
            border.width: 1

            Text {
                anchors.left: parent.left
                anchors.leftMargin: Theme.spacingNormal
                anchors.right: parent.right
                anchors.rightMargin: Theme.spacingNormal
                anchors.verticalCenter: parent.verticalCenter
                text: kb.text + "▏"
                color: Theme.text
                font.pixelSize: Theme.fontBody
                elide: Text.ElideRight
            }
        }

        Column {
            id: rows
            x: Theme.spacingLarge
            y: display.y + display.height + Theme.spacingSmall
            width: kb.rowW
            spacing: kb.gap

            Row {
                id: rowNum
                property int keyCount: 10
                width: rows.width
                spacing: kb.gap
                Repeater {
                    model: ["1", "2", "3", "4", "5", "6", "7", "8", "9", "0"]
                    delegate: Rectangle {
                        width: (rowNum.width - (rowNum.keyCount - 1) * kb.gap) / rowNum.keyCount
                        height: kb.keyH
                        radius: Theme.radiusSmall
                        color: ma.pressed ? Theme.primary : Theme.card

                        Text {
                            anchors.centerIn: parent
                            text: modelData
                            color: Theme.text
                            font.pixelSize: Theme.fontBody
                        }
                        MouseArea {
                            id: ma
                            anchors.fill: parent
                            onClicked: kb._append(modelData)
                        }
                    }
                }
            }

            Row {
                id: rowQ
                property int keyCount: 10
                width: rows.width
                spacing: kb.gap
                Repeater {
                    model: ["q", "w", "e", "r", "t", "y", "u", "i", "o", "p"]
                    delegate: Rectangle {
                        width: (rowQ.width - (rowQ.keyCount - 1) * kb.gap) / rowQ.keyCount
                        height: kb.keyH
                        radius: Theme.radiusSmall
                        color: maQ.pressed ? Theme.primary : Theme.card

                        Text {
                            anchors.centerIn: parent
                            text: modelData.toUpperCase()
                            color: Theme.text
                            font.pixelSize: Theme.fontBody
                        }
                        MouseArea {
                            id: maQ
                            anchors.fill: parent
                            onClicked: kb._append(modelData)
                        }
                    }
                }
            }

            Row {
                id: rowA
                property int keyCount: 9
                width: rows.width
                spacing: kb.gap
                Repeater {
                    model: ["a", "s", "d", "f", "g", "h", "j", "k", "l"]
                    delegate: Rectangle {
                        width: (rowA.width - (rowA.keyCount - 1) * kb.gap) / rowA.keyCount
                        height: kb.keyH
                        radius: Theme.radiusSmall
                        color: maA.pressed ? Theme.primary : Theme.card

                        Text {
                            anchors.centerIn: parent
                            text: modelData.toUpperCase()
                            color: Theme.text
                            font.pixelSize: Theme.fontBody
                        }
                        MouseArea {
                            id: maA
                            anchors.fill: parent
                            onClicked: kb._append(modelData)
                        }
                    }
                }
            }

            Row {
                id: rowZ
                property int keyCount: 7
                width: rows.width
                spacing: kb.gap
                Repeater {
                    model: ["z", "x", "c", "v", "b", "n", "m"]
                    delegate: Rectangle {
                        width: (rowZ.width - (rowZ.keyCount - 1) * kb.gap) / rowZ.keyCount
                        height: kb.keyH
                        radius: Theme.radiusSmall
                        color: maZ.pressed ? Theme.primary : Theme.card

                        Text {
                            anchors.centerIn: parent
                            text: modelData.toUpperCase()
                            color: Theme.text
                            font.pixelSize: Theme.fontBody
                        }
                        MouseArea {
                            id: maZ
                            anchors.fill: parent
                            onClicked: kb._append(modelData)
                        }
                    }
                }
            }

            Row {
                id: rowBottom
                width: rows.width
                spacing: kb.gap
                readonly property real unit: (width - 3 * kb.gap) / 8

                Rectangle {
                    width: rowBottom.unit * 3
                    height: kb.keyH
                    radius: Theme.radiusSmall
                    color: maSpace.pressed ? Theme.primary : Theme.card
                    Text {
                        anchors.centerIn: parent
                        text: "空格"
                        color: Theme.text
                        font.pixelSize: Theme.fontSmall
                    }
                    MouseArea {
                        id: maSpace
                        anchors.fill: parent
                        onClicked: kb._append(" ")
                    }
                }

                Rectangle {
                    width: rowBottom.unit
                    height: kb.keyH
                    radius: Theme.radiusSmall
                    color: maBack.pressed ? Theme.primary : Theme.card
                    Text {
                        anchors.centerIn: parent
                        text: "退格"
                        color: Theme.text
                        font.pixelSize: Theme.fontTiny
                    }
                    MouseArea {
                        id: maBack
                        anchors.fill: parent
                        onClicked: kb._backspace()
                    }
                }

                Rectangle {
                    width: rowBottom.unit * 2
                    height: kb.keyH
                    radius: Theme.radiusSmall
                    color: maCancel.pressed ? Theme.danger : Theme.card
                    Text {
                        anchors.centerIn: parent
                        text: "取消"
                        color: Theme.text
                        font.pixelSize: Theme.fontSmall
                    }
                    MouseArea {
                        id: maCancel
                        anchors.fill: parent
                        onClicked: kb.cancelled()
                    }
                }

                Rectangle {
                    width: rowBottom.unit * 2
                    height: kb.keyH
                    radius: Theme.radiusSmall
                    color: maOk.pressed ? Theme.primaryDim : Theme.primary
                    Text {
                        anchors.centerIn: parent
                        text: "确定"
                        color: "#FFFFFF"
                        font.pixelSize: Theme.fontSmall
                        font.bold: true
                    }
                    MouseArea {
                        id: maOk
                        anchors.fill: parent
                        onClicked: kb.accepted(kb.text)
                    }
                }
            }
        }
    }

    // ---------------- 宿主原生输入页（运行时动态创建 HostKeyboard.qml） ----------------
    // HostKeyboard 根节点是 YPagePopHelper（qrc:/qml/commons），YInputPage 用
    // incubateObject(helper.containerItem) 孵到容器里，再 enterText + show。
    // 开发机没有 qrc:/qml/commons → 创建失败 → 回退自绘 ASCII 键盘。
    function _shortError(s) {
        var t = "" + s
        return t.length > 200 ? t.substring(0, 200) : t
    }

    function _openHost() {
        // 先隐藏自绘键盘，避免宿主输入页和 ASCII 两层同时显示
        fallback = false
        if (hostKeyboard) return

        var comp = null
        try {
            comp = Qt.createComponent("HostKeyboard.qml")
        } catch (e) {
            comp = null
        }
        if (!comp) {
            console.error("HostKeyboard: createComponent 抛异常，回退自绘键盘")
            fallback = true
            return
        }
        if (comp.status === Component.Error) {
            console.error("HostKeyboard: 创建失败，回退自绘键盘: " + _shortError(comp.errorString()))
            fallback = true
            return
        }

        var incubator = null
        try {
            incubator = comp.incubateObject(kb)
        } catch (e2) {
            incubator = null
        }
        if (!incubator) {
            console.error("HostKeyboard: incubateObject 失败，回退自绘键盘")
            fallback = true
            return
        }

        if (incubator.status === Component.Ready) {
            _hostCreated(incubator.object)
        } else {
            incubator.onStatusChanged = function (status) {
                if (status === Component.Ready) {
                    kb._hostCreated(incubator.object)
                } else if (status === Component.Error) {
                    console.error("HostKeyboard: 孵化失败，回退自绘键盘: "
                                  + _shortError(comp.errorString()))
                    kb.fallback = true
                }
            }
        }
    }

    function _hostCreated(obj) {
        hostKeyboard = obj
        fallback = false
        try {
            obj.accepted.connect(function (content) { kb.accepted("" + content) })
            obj.dismissed.connect(function () { kb.cancelled() })
            if (obj.open) obj.open(kb.text)
        } catch (e) {
            console.error("HostKeyboard: 初始化失败，回退自绘键盘: " + _shortError(e))
            fallback = true
        }
    }

    function _closeHost() {
        if (!hostKeyboard) return
        var obj = hostKeyboard
        hostKeyboard = null
        // 信号处理里可能同步触发关闭（如 accepted→页面隐藏），延后销毁避免毁掉正在发信号的对象
        Qt.callLater(function () {
            try { obj.destroy() } catch (e) {}
        })
    }

    onVisibleChanged: {
        if (visible) _openHost()
        else _closeHost()
    }

    function _append(ch) {
        if (text.length >= 40) return
        text = text + "" + ch
    }

    function _backspace() {
        if (text.length > 0) text = text.substring(0, text.length - 1)
    }

    Component.onCompleted: {
        if (visible) _openHost()
    }
}
