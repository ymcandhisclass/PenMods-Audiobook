import QtQuick 2.12
import ".."

// 列表行：封面 + 书名 + 演播 + 集数
Item {
    id: row

    property var book: null
    property bool highlighted: false
    signal clicked()

    width: parent ? parent.width : 720
    height: Theme.rowHeight

    Rectangle {
        anchors.fill: parent
        color: row.highlighted ? Theme.cardHover : "transparent"
        radius: Theme.radiusSmall
    }

    CoverImage {
        id: cov
        x: Theme.spacingNormal
        anchors.verticalCenter: parent.verticalCenter
        width: Theme.coverW
        height: Theme.coverH
        coverUrl: row.book ? ("" + row.book.cover) : ""
        title: row.book ? ("" + row.book.title) : ""
    }

    Text {
        id: titleText
        anchors.left: cov.right
        anchors.leftMargin: Theme.spacingNormal
        anchors.right: episodesText.left
        anchors.rightMargin: Theme.spacingSmall
        anchors.top: cov.top
        height: Theme.fontBody * 1.4
        verticalAlignment: Text.AlignVCenter
        text: row.book ? ("" + row.book.title) : ""
        color: Theme.text
        font.pixelSize: Theme.fontBody
        elide: Text.ElideRight
    }

    Text {
        id: authorText
        anchors.left: titleText.left
        anchors.right: titleText.right
        anchors.top: titleText.bottom
        anchors.topMargin: Theme.spacingTiny
        text: row.book ? ("" + (row.book.author || "")) : ""
        color: Theme.textMuted
        font.pixelSize: Theme.fontSmall
        elide: Text.ElideRight
    }

    Text {
        id: episodesText
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingNormal
        anchors.bottom: cov.bottom
        text: row.book ? ("" + (row.book.episodes || "")) : ""
        color: Theme.primary
        font.pixelSize: Theme.fontSmall
    }

    MouseArea {
        anchors.fill: parent
        onClicked: row.clicked()
    }
}
