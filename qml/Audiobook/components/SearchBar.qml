import QtQuick 2.12
import ".."

// 搜索条：点击输入区弹出 VirtualKeyboardInput，右侧搜索按钮触发 accepted
Rectangle {
    id: bar

    property string text: ""
    property string placeholder: "搜索书名 / 演播"
    signal editRequested()
    signal searchClicked()

    height: Math.max(Theme.touchMin, 28 * Theme.s)
    radius: height / 2
    color: Theme.card
    border.color: Theme.border
    border.width: 1

    Text {
        anchors.left: parent.left
        anchors.leftMargin: Theme.spacingLarge
        anchors.right: searchBtn.left
        anchors.verticalCenter: parent.verticalCenter
        text: bar.text !== "" ? bar.text : bar.placeholder
        color: bar.text !== "" ? Theme.text : Theme.textMuted
        font.pixelSize: Theme.fontBody
        elide: Text.ElideRight
    }

    MouseArea {
        anchors.left: parent.left
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        anchors.right: searchBtn.left
        onClicked: bar.editRequested()
    }

    Rectangle {
        id: searchBtn
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        width: Math.max(Theme.touchMin + Theme.spacingSmall, 30 * Theme.s)
        radius: height / 2
        color: Theme.primary

        Text {
            anchors.centerIn: parent
            text: "搜索"
            color: "#FFFFFF"
            font.pixelSize: Theme.fontSmall
            font.bold: true
        }
        MouseArea {
            anchors.fill: parent
            onClicked: bar.searchClicked()
        }
    }
}
