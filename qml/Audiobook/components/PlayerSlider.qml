import QtQuick 2.12
import ".."

// 自绘进度条（不用 QtQuick.Controls）：可拖，命中区高 >= 40
Item {
    id: slider

    property real value: 0            // 0..1，由外部绑定
    property bool interactive: true
    signal seekRequested(real v)      // 拖动结束后的目标比例

    property bool _pressed: false
    property real _dragValue: 0
    readonly property real visualValue: {
        var v = _pressed ? _dragValue : value
        if (v < 0) return 0
        if (v > 1) return 1
        return v
    }

    height: Math.max(Theme.touchMin, 14 * Theme.s)

    Rectangle {
        id: track
        anchors.verticalCenter: parent.verticalCenter
        width: parent.width
        height: Math.max(3, 2 * Theme.s)
        radius: height / 2
        color: Theme.border
    }

    Rectangle {
        anchors.verticalCenter: parent.verticalCenter
        width: slider.visualValue * track.width
        height: track.height
        radius: track.radius
        color: Theme.primary
    }

    Rectangle {
        id: knob
        anchors.verticalCenter: parent.verticalCenter
        width: Math.max(8, 9 * Theme.s)
        height: width
        radius: width / 2
        color: Theme.text
        x: slider.visualValue * (slider.width - width)
    }

    MouseArea {
        anchors.fill: parent
        enabled: slider.interactive
        onPressed: {
            slider._pressed = true
            slider._dragValue = _valueAt(mouse.x)
        }
        onPositionChanged: {
            if (!pressed) return
            slider._dragValue = _valueAt(mouse.x)
        }
        onReleased: {
            slider._pressed = false
            slider.seekRequested(slider._dragValue)
        }
    }

    function _valueAt(px) {
        if (width <= 0) return 0
        var v = px / width
        if (v < 0) return 0
        if (v > 1) return 1
        return v
    }
}
