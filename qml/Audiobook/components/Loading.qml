import QtQuick 2.12
import ".."

// 加载中：三个点用 Timer 轮换（不用持续动画，省电）
Item {
    id: loader

    property string text: "加载中"

    implicitWidth: label.implicitWidth
    implicitHeight: label.implicitHeight

    property int tick: 0
    readonly property string dots: tick === 0 ? "" : (tick === 1 ? "." : (tick === 2 ? ".." : "..."))

    Timer {
        interval: 350
        repeat: true
        running: loader.visible
        onTriggered: loader.tick = (loader.tick + 1) % 4
    }

    Text {
        id: label
        anchors.centerIn: parent
        text: loader.text + loader.dots
        color: Theme.textMuted
        font.pixelSize: Theme.fontBody
    }
}
