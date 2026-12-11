import QtQuick 2.12
import ".."

// 轻量 Toast：文字变化自动显示 1.8s 后淡出（淡入淡出 120ms）
Item {
    id: toastRoot

    property string text: ""
    readonly property bool shown: text !== "" || _hold
    property bool _hold: false

    width: parent ? parent.width : 800
    height: box.height

    Rectangle {
        id: box
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.spacingLarge
        width: Math.min(toastRoot.width - 2 * Theme.spacingLarge, label.implicitWidth + 2 * Theme.spacingLarge)
        height: Math.max(Theme.touchMin, 26 * Theme.s)
        radius: height / 2
        color: "#E61E1E1E"
        border.color: Theme.border
        border.width: 1
        opacity: toastRoot.shown ? 1 : 0
        visible: opacity > 0.01

        Behavior on opacity {
            NumberAnimation { duration: 120; easing.type: Easing.OutCubic }
        }

        Text {
            id: label
            anchors.centerIn: parent
            width: parent.width - 2 * Theme.spacingNormal
            horizontalAlignment: Text.AlignHCenter
            text: toastRoot.text
            color: Theme.text
            font.pixelSize: Theme.fontSmall
            elide: Text.ElideRight
        }
    }

    Timer {
        id: hideTimer
        interval: 1800
        repeat: false
        onTriggered: toastRoot.text = ""
    }

    onTextChanged: {
        if (text !== "") hideTimer.restart()
    }
}
