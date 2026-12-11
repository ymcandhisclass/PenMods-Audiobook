import QtQuick 2.12
import ".."

// 虚拟键盘输入层
// 1) 优先动态加载宿主原生输入页：qrc:/qml/YInputPage.qml，失败再 qrc:/qml/input/YInputPage.qml
//    （不能静态 import qrc，否则离屏预览直接编译失败）
// 2) 两者都拿不到（开发机/PyQt5 离屏）时用自绘 ASCII 键盘兜底
Item {
    id: kb

    property string title: "输入"
    property string text: ""
    property var hostPage: null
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

    // ---------------- 宿主输入页（可选） ----------------
    function _tryHost() {
        var urls = ["qrc:/qml/YInputPage.qml", "qrc:/qml/input/YInputPage.qml"]
        for (var i = 0; i < urls.length; i++) {
            var comp = null
            try {
                comp = Qt.createComponent(urls[i])
            } catch (e) {
                comp = null
            }
            if (!comp || comp.status !== Component.Ready) continue

            var obj = null
            try {
                obj = comp.createObject(kb)
            } catch (e2) {
                obj = null
            }
            if (!obj) continue

            // 宿主输入页接口未知：只有暴露 accepted 信号才接管，否则销毁并走自绘兜底，
            // 避免出现一个无法回传文字、也关不掉的空壳页面。
            var hasAccepted = false
            try { hasAccepted = (obj.accepted !== undefined) } catch (eA) { hasAccepted = false }
            if (!hasAccepted) {
                try { obj.destroy() } catch (eD) {}
                continue
            }

            hostPage = obj
            fallback = false
            try {
                obj.width = kb.width
                obj.height = kb.height
                obj.x = 0
                obj.y = 0
                obj.visible = true
            } catch (e3) {}
            // 宿主输入页接口未知：有 accepted/cancelled 信号就桥接，没有就保持原生行为
            try {
                obj.accepted.connect(function (value) { kb.accepted("" + value) })
            } catch (e4) {}
            try {
                if (obj.cancelled !== undefined) {
                    obj.cancelled.connect(function () { kb.cancelled() })
                }
            } catch (e5) {}
            return
        }
        fallback = true
    }

    function _append(ch) {
        if (text.length >= 40) return
        text = text + "" + ch
    }

    function _backspace() {
        if (text.length > 0) text = text.substring(0, text.length - 1)
    }

    Component.onCompleted: _tryHost()
}
