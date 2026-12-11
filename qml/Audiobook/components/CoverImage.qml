import QtQuick 2.12
import ".."
import "../Api.js" as Api

// 封面：走本地 /api/cover 图片代理；加载失败/无封面时显示首字占位块
Item {
    id: cover

    property string coverUrl: ""
    property string title: ""
    property real radius: Theme.radiusSmall

    Rectangle {
        anchors.fill: parent
        radius: cover.radius
        color: Theme.cardHover

        Text {
            anchors.centerIn: parent
            width: parent.width - 2 * Theme.spacingTiny
            horizontalAlignment: Text.AlignHCenter
            text: cover.title !== "" ? cover.title.charAt(0) : "♪"
            color: Theme.textMuted
            font.pixelSize: Theme.fontTitle
            elide: Text.ElideRight
        }
    }

    Image {
        id: img
        anchors.fill: parent
        anchors.margins: 1
        source: cover.coverUrl !== "" ? Api.coverUrl(cover.coverUrl) : ""
        asynchronous: true
        cache: true
        fillMode: Image.PreserveAspectCrop
        visible: status === Image.Ready
        sourceSize.width: 160
        sourceSize.height: 200
    }

    Rectangle {
        anchors.fill: parent
        radius: cover.radius
        color: "transparent"
        border.color: Theme.border
        border.width: 1
    }
}
