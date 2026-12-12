import QtQuick 2.12
import ".."
import "../components"
import "../Api.js" as Api

// 首页：最近更新（GET /api/home，横向卡片，≤20 条）
Item {
    id: page

    width: parent ? parent.width : 800
    height: parent ? parent.height : 254
    property var params: ({})

    property var books: []
    property bool loading: true
    property string errorText: ""

    function load() {
        loading = true
        errorText = ""
        Api.home().then(function (res) {
            page.books = res.books || []
            page.loading = false
        }).catch(function (err) {
            page.books = []
            page.loading = false
            page.errorText = err.message || "加载失败"
        })
    }

    property bool _started: false

    // main.qml 的 Loader.onLoaded 也会调用（幂等）
    function start() {
        if (_started) return
        _started = true
        load()
    }

    Component.onCompleted: {
        if (Theme.screenH === Theme.designH) Theme.sync(width, height)
        start()
    }

    TitleBar {
        id: bar
        width: page.width
        title: "有声书"
        showBack: true
        showSearch: true
        showCache: true
        showSettings: true
        onBackClicked: Router.back()
        onSearchClicked: Router.go("SearchPage")
        onCacheClicked: Router.go("CachePage")
        onSettingsClicked: Router.go("SettingsPage")
    }

    Item {
        id: content
        anchors.top: bar.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom

        Loading {
            anchors.centerIn: parent
            visible: page.loading
            text: "正在加载"
        }

        // 离线 / 错误态
        Column {
            anchors.centerIn: parent
            width: Math.min(parent.width - 4 * Theme.spacingXLarge, 420 * Theme.s)
            spacing: Theme.spacingNormal
            visible: !page.loading && page.errorText !== ""

            Text {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.WordWrap
                text: page.errorText
                color: Theme.textMuted
                font.pixelSize: Theme.fontBody
            }
            Item {
                width: parent.width
                height: Theme.touchMin
                Rectangle {
                    anchors.centerIn: parent
                    width: Math.max(Theme.touchMin, 58 * Theme.s)
                    height: Math.max(Theme.touchMin, 24 * Theme.s)
                    radius: Theme.radiusMedium
                    color: Theme.primary
                    Text {
                        anchors.centerIn: parent
                        text: "重试"
                        color: "#FFFFFF"
                        font.pixelSize: Theme.fontBody
                    }
                    MouseArea {
                        anchors.fill: parent
                        onClicked: page.load()
                    }
                }
            }
        }

        // 空态
        Text {
            anchors.centerIn: parent
            visible: !page.loading && page.errorText === "" && page.books.length === 0
            text: "暂无最近更新"
            color: Theme.textMuted
            font.pixelSize: Theme.fontBody
        }

        // 横向卡片列表
        ListView {
            id: list
            anchors.fill: parent
            anchors.margins: Theme.spacingNormal
            orientation: ListView.Horizontal
            spacing: Theme.spacingNormal
            model: page.books
            visible: !page.loading && page.books.length > 0
            clip: true

            delegate: Item {
                id: card
                width: Math.max(Theme.touchMin * 2, 84 * Theme.s)
                height: list.height

                Rectangle {
                    anchors.fill: parent
                    color: cardMouse.pressed ? Theme.cardHover : Theme.card
                    radius: Theme.radiusMedium
                }

                CoverImage {
                    id: cimg
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.top: parent.top
                    anchors.leftMargin: Theme.spacingSmall
                    anchors.rightMargin: Theme.spacingSmall
                    anchors.topMargin: Theme.spacingSmall
                    height: Math.min(parent.height * 0.58, width * 1.3)
                    coverUrl: modelData.cover || ""
                    title: modelData.title || ""
                }

                // 演播固定贴卡片底部，标题占剩余空间（最多两行），避免标题两行把演播挤出去
                Text {
                    id: tAuthor
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.leftMargin: Theme.spacingSmall
                    anchors.rightMargin: Theme.spacingSmall
                    anchors.bottom: parent.bottom
                    anchors.bottomMargin: Theme.spacingSmall
                    text: modelData.author || ""
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontTiny
                    elide: Text.ElideRight
                }

                Text {
                    id: tTitle
                    anchors.left: tAuthor.left
                    anchors.right: tAuthor.right
                    anchors.top: cimg.bottom
                    anchors.topMargin: Theme.spacingTiny
                    anchors.bottom: tAuthor.top
                    anchors.bottomMargin: Theme.spacingTiny
                    text: modelData.title || ""
                    color: Theme.text
                    font.pixelSize: Theme.fontSmall
                    elide: Text.ElideRight
                    maximumLineCount: 2
                    wrapMode: Text.Wrap
                    verticalAlignment: Text.AlignTop
                }

                Text {
                    anchors.left: cimg.left
                    anchors.right: cimg.right
                    anchors.bottom: cimg.bottom
                    anchors.bottomMargin: Theme.spacingTiny
                    text: modelData.episodes || ""
                    color: Theme.primary
                    font.pixelSize: Theme.fontTiny
                    elide: Text.ElideRight
                }

                MouseArea {
                    id: cardMouse
                    anchors.fill: parent
                    onClicked: Router.go("BookPage", { book: modelData })
                }
            }
        }
    }
}
