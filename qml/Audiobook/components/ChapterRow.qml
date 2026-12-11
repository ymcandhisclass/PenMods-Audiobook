import QtQuick 2.12
import ".."
import "../Format.js" as Format

// 章节行：序号 + 标题 + 缓存标记
Item {
    id: row

    property var chapter: null
    property bool isCurrent: false
    signal clicked()

    width: parent ? parent.width : 720
    height: Theme.listRowHeight

    Rectangle {
        anchors.fill: parent
        color: row.isCurrent ? Theme.card : (mouse.pressed ? Theme.cardHover : "transparent")
        radius: Theme.radiusSmall

        MouseArea {
            id: mouse
            anchors.fill: parent
            onClicked: row.clicked()
        }
    }

    Text {
        id: seqText
        anchors.left: parent.left
        anchors.leftMargin: Theme.spacingNormal
        anchors.verticalCenter: parent.verticalCenter
        width: Math.max(Theme.touchMin, 48 * Theme.s)
        text: row.chapter ? Format.seqShort(row.chapter.seq) : ""
        color: row.isCurrent ? Theme.primary : Theme.textMuted
        font.pixelSize: Theme.fontSmall
        elide: Text.ElideRight
    }

    Text {
        id: titleText
        anchors.left: seqText.right
        anchors.right: badge.left
        anchors.rightMargin: Theme.spacingSmall
        anchors.verticalCenter: parent.verticalCenter
        text: row.chapter ? ("" + row.chapter.title) : ""
        color: row.isCurrent ? Theme.primary : Theme.text
        font.pixelSize: Theme.fontBody
        elide: Text.ElideRight
    }

    Text {
        id: badge
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingNormal
        anchors.verticalCenter: parent.verticalCenter
        text: "已缓存"
        visible: row.chapter && row.chapter.cached === true
        color: Theme.success
        font.pixelSize: Theme.fontTiny
    }
}
