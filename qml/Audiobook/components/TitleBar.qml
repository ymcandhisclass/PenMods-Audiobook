import QtQuick 2.12
import ".."

// 顶部标题栏：‹ 返回 + 标题 + 右侧 搜索/缓存/设置 + 播放中入口
// 所有命中区高度 = 标题栏高度（≈44px），宽度不小于 Theme.touchMin（≈42px）。
Rectangle {
    id: bar

    property string title: ""
    property bool showBack: true
    property bool showSearch: false
    property bool showCache: false
    property bool showSettings: false
    property bool showPlayerChip: true

    signal backClicked()
    signal searchClicked()
    signal cacheClicked()
    signal settingsClicked()

    readonly property real btnW: Math.max(Theme.touchMin, 26 * Theme.s)

    width: parent ? parent.width : 800
    height: Theme.titleBarHeight
    color: Theme.bg

    Rectangle {
        anchors.bottom: parent.bottom
        width: parent.width
        height: 1
        color: Theme.border
    }

    // ---- 返回 ----
    Item {
        id: backBtn
        visible: bar.showBack
        x: 0
        y: 0
        width: visible ? bar.btnW : 0
        height: bar.height

        Text {
            anchors.centerIn: parent
            text: "‹"
            color: Theme.text
            font.pixelSize: Theme.fontTitle * 1.15
        }
        MouseArea {
            anchors.fill: parent
            onClicked: bar.backClicked()
        }
    }

    // ---- 右侧操作区 ----
    Row {
        id: rightRow
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingSmall
        height: bar.height
        spacing: Theme.spacingTiny

        // 播放中 chip：全页面可回到 PlayerPage
        Item {
            width: visible ? Math.max(Theme.touchMin, 76 * Theme.s) : 0
            height: bar.height
            visible: bar.showPlayerChip && (Player.playState === "playing" || Player.playState === "paused" || Player.playState === "downloading" || Player.playState === "loading")

            Rectangle {
                anchors.fill: parent
                anchors.topMargin: (parent.height - Theme.buttonHeight) / 2
                anchors.bottomMargin: (parent.height - Theme.buttonHeight) / 2
                anchors.leftMargin: Theme.spacingTiny
                anchors.rightMargin: Theme.spacingTiny
                radius: height / 2
                color: Theme.card
                border.color: Theme.primaryDim
                border.width: 1

                Text {
                    anchors.centerIn: parent
                    width: parent.width - 2 * Theme.spacingSmall
                    horizontalAlignment: Text.AlignHCenter
                    elide: Text.ElideRight
                    text: Player.playState === "playing" ? ("♪ " + (Player.chapterTitle !== "" ? Player.chapterTitle : "播放中")) : "❚❚ 已暂停"
                    color: Theme.primary
                    font.pixelSize: Theme.fontSmall
                }
            }
            MouseArea {
                anchors.fill: parent
                onClicked: Router.go("PlayerPage")
            }
        }

        Item {
            width: visible ? bar.btnW : 0
            height: bar.height
            visible: bar.showSearch
            Text {
                anchors.centerIn: parent
                text: "搜索"
                color: Theme.text
                font.pixelSize: Theme.fontSmall
            }
            MouseArea {
                anchors.fill: parent
                onClicked: bar.searchClicked()
            }
        }

        Item {
            width: visible ? bar.btnW : 0
            height: bar.height
            visible: bar.showCache
            Text {
                anchors.centerIn: parent
                text: "缓存"
                color: Theme.text
                font.pixelSize: Theme.fontSmall
            }
            MouseArea {
                anchors.fill: parent
                onClicked: bar.cacheClicked()
            }
        }

        Item {
            width: visible ? bar.btnW : 0
            height: bar.height
            visible: bar.showSettings
            Text {
                anchors.centerIn: parent
                text: "设置"
                color: Theme.text
                font.pixelSize: Theme.fontSmall
            }
            MouseArea {
                anchors.fill: parent
                onClicked: bar.settingsClicked()
            }
        }
    }

    // ---- 标题 ----
    Text {
        anchors.left: backBtn.right
        anchors.leftMargin: bar.showBack ? Theme.spacingSmall : Theme.spacingLarge
        anchors.right: rightRow.left
        anchors.rightMargin: Theme.spacingSmall
        anchors.verticalCenter: parent.verticalCenter
        text: bar.title
        color: Theme.text
        font.pixelSize: Theme.fontLarge
        font.bold: true
        elide: Text.ElideRight
    }
}
