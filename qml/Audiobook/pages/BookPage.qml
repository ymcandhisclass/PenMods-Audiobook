import QtQuick 2.12
import ".."
import "../components"
import "../Api.js" as Api

// 书籍详情：GET /api/book?id=&page=1..N（每页 50 章），滚动到底加载下一页
Item {
    id: page

    width: parent ? parent.width : 800
    height: parent ? parent.height : 254
    property var params: ({})

    property var book: null
    property var chapters: []
    property int pageNo: 0
    property int totalPages: 1
    property bool loading: true
    property bool loadingMore: false
    property string errorText: ""

    // 仅离屏预览直接加载本页时允许用样例数据；真机路径 params.book 一定有值
    property bool previewMode: false
    property bool _started: false

    // 由 main.qml 的 Loader.onLoaded 在 params 就绪后调用（Component.onCompleted 里不自启动）
    function start() {
        if (_started) return
        _started = true
        bootstrap()
    }

    function bootstrap() {
        if (page.params && page.params.book) {
            page.book = page.params.book
            page.loadPage(1, false)
            return
        }
        if (page.previewMode) {
            // 离屏预览兜底：取首页第一本做展示
            page.loading = true
            Api.home().then(function (res) {
                var list = res.books || []
                if (list.length === 0) {
                    page.loading = false
                    page.errorText = "暂无书籍数据"
                    return
                }
                page.book = list[0]
                page.loadPage(1, false)
            }).catch(function (err) {
                page.loading = false
                page.errorText = err.message || "加载失败"
            })
            return
        }
        page.loading = false
        page.errorText = "未选择书籍"
    }

    onPreviewModeChanged: {
        if (previewMode) start()
    }

    function loadPage(p, append) {
        if (!page.book) return
        if (append) page.loadingMore = true
        else page.loading = true
        page.errorText = ""
        var bookid = "" + page.book.bookid
        Api.book(bookid, p).then(function (res) {
            if (res.book) page.book = res.book
            page.totalPages = res.totalPages || 1
            var chs = res.chapters || []
            page.chapters = append ? page.chapters.concat(chs) : chs
            page.pageNo = p
            page.loading = false
            page.loadingMore = false
        }).catch(function (err) {
            page.loading = false
            page.loadingMore = false
            page.errorText = err.message || "加载失败"
        })
    }

    function playChapter(i) {
        if (!page.book || i < 0 || i >= page.chapters.length) return
        Player.playBook(page.book, page.chapters, i)
        Router.go("PlayerPage")
    }

    Component.onCompleted: {
        if (Theme.screenH === Theme.designH) Theme.sync(width, height)
        // 不在 onCompleted 自启动：等 main.qml 的 Loader.onLoaded 赋好 params 再 start()
    }

    // 缓存状态变化时刷新列表 delegates
    Connections {
        target: Player
        function onCacheChanged(bookid, cid) {
            if (page.book && ("" + page.book.bookid) === bookid) {
                page.chapters = page.chapters.slice(0)
            }
        }
    }

    TitleBar {
        id: bar
        width: page.width
        title: page.book ? ("" + page.book.title) : "书籍详情"
        showBack: true
        onBackClicked: Router.back()
    }

    ListView {
        id: list
        anchors.top: bar.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.margins: Theme.spacingNormal
        anchors.topMargin: Theme.spacingSmall
        clip: true
        model: page.chapters
        spacing: 1

        header: Item {
            width: list.width
            height: 42 * Theme.s

            CoverImage {
                id: headCover
                x: 0
                y: 0
                width: 24 * Theme.s
                height: 32 * Theme.s
                coverUrl: page.book ? ("" + (page.book.cover || "")) : ""
                title: page.book ? ("" + (page.book.title || "")) : ""
            }

            Text {
                id: headTitle
                anchors.left: headCover.right
                anchors.leftMargin: Theme.spacingNormal
                anchors.right: parent.right
                anchors.top: headCover.top
                text: page.book ? ("" + (page.book.title || "")) : ""
                color: Theme.text
                font.pixelSize: Theme.fontBody
                font.bold: true
                elide: Text.ElideRight
            }

            Text {
                anchors.left: headTitle.left
                anchors.right: headTitle.right
                anchors.top: headTitle.bottom
                anchors.topMargin: Theme.spacingTiny
                text: page.book ? ("演播：" + (page.book.author || "未知") + "   " + (page.book.episodes || "")) : ""
                color: Theme.primary
                font.pixelSize: Theme.fontTiny
                elide: Text.ElideRight
            }

            Text {
                anchors.left: headTitle.left
                anchors.right: headTitle.right
                anchors.top: headTitle.bottom
                anchors.topMargin: Theme.fontTiny + 2 * Theme.spacingTiny
                text: page.book ? ("" + (page.book.intro || "")) : ""
                color: Theme.textMuted
                font.pixelSize: Theme.fontTiny
                elide: Text.ElideRight
            }
        }

        delegate: ChapterRow {
            width: list.width
            chapter: modelData
            isCurrent: Player.currentChapter !== null && ("" + Player.currentChapter.cid) === ("" + modelData.cid)
            onClicked: page.playChapter(index)
        }

        onAtYEndChanged: {
            if (atYEnd && !page.loading && !page.loadingMore
                    && page.pageNo < page.totalPages && page.chapters.length > 0) {
                page.loadPage(page.pageNo + 1, true)
            }
        }
    }

    // 翻页 loading：右下角小提示，不占列表行、不盖章节
    Rectangle {
        id: moreHint
        anchors.right: list.right
        anchors.bottom: list.bottom
        anchors.rightMargin: Theme.spacingSmall
        anchors.bottomMargin: Theme.spacingSmall
        visible: page.loadingMore
        width: moreHintText.implicitWidth + 2 * Theme.spacingNormal
        height: Math.max(24 * Theme.s, 18 * Theme.s)
        radius: height / 2
        color: Theme.card
        border.color: Theme.border
        border.width: 1

        Text {
            id: moreHintText
            anchors.centerIn: parent
            text: "加载中…"
            color: Theme.textMuted
            font.pixelSize: Theme.fontTiny
        }
    }

    Loading {
        anchors.centerIn: parent
        visible: page.loading && page.chapters.length === 0
        text: "正在加载"
    }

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
                    onClicked: page.bootstrap()
                }
            }
        }
    }
}
