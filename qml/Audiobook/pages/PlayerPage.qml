import QtQuick 2.12
import ".."
import "../components"
import "../Api.js" as Api
import "../Format.js" as Format

// 播放页：章节名 / 进度条 / 播放暂停 / 上下章 / 缓存本章 / 缓存本册
// 直接加载本页时（离屏预览）自动取首页第一本书做展示，不自动开始下载。
Item {
    id: page

    width: parent ? parent.width : 800
    height: parent ? parent.height : 254
    property var params: ({})

    property var previewBook: null
    property var previewChapters: []
    property var previewChapter: null
    property bool previewLoading: false
    property string previewError: ""

    readonly property var viewBook: Player.book ? Player.book : previewBook
    readonly property var viewChapter: Player.currentChapter ? Player.currentChapter : previewChapter
    readonly property string viewBookTitle: Player.book ? Player.bookTitle : (previewBook ? ("" + (previewBook.title || "")) : "尚未开始播放")
    readonly property string viewChapterTitle: Player.currentChapter ? Player.chapterTitle : (previewChapter ? ("" + (previewChapter.title || "")) : "")
    readonly property string viewArtist: Player.book ? Player.artist : (previewBook ? ("" + (previewBook.author || "")) : "")
    readonly property string viewCover: Player.book ? Player.cover : (previewBook ? ("" + (previewBook.cover || "")) : "")
    readonly property real viewDuration: Player.durationMs > 0 ? Player.durationMs : (previewChapter ? (previewChapter.durationMs || 0) : 0)
    readonly property real viewPosition: Player.durationMs > 0 ? Player.positionMs : 0

    function bootstrapPreview() {
        if (Player.book || previewLoading || previewBook) return
        previewLoading = true
        previewError = ""
        Api.home().then(function (res) {
            var list = res.books || []
            if (list.length === 0) {
                page.previewLoading = false
                page.previewError = "暂无书籍数据"
                return
            }
            var bk = list[0]
            Api.book("" + bk.bookid, 1).then(function (r2) {
                page.previewBook = r2.book || bk
                page.previewChapters = r2.chapters || []
                page.previewChapter = page.previewChapters.length > 0 ? page.previewChapters[0] : null
                page.previewLoading = false
            }).catch(function (e2) {
                page.previewBook = bk
                page.previewLoading = false
                page.previewError = e2.message || "加载失败"
            })
        }).catch(function (err) {
            page.previewLoading = false
            page.previewError = err.message || "加载失败"
        })
    }

    function togglePlay() {
        if (Player.index < 0) {
            var bk = page.previewBook
            var chs = page.previewChapters
            if (bk && chs.length > 0) Player.playBook(bk, chs, 0)
            else Router.toast("没有可播放的章节")
            return
        }
        Player.toggle()
    }

    function cacheChapter() {
        if (!Player.book || !Player.currentChapter) {
            Router.toast("请先播放一章")
            return
        }
        Player.cacheChapter(Player.currentChapter)
    }

    function cacheBook() {
        if (!Player.book || !Player.chapters || Player.chapters.length === 0) {
            Router.toast("请先播放一章")
            return
        }
        Player.cacheBook(Player.book, Player.chapters)
    }

    function statusLine() {
        var st = Player.playState
        if (st === "resolving") return Player.statusText !== "" ? Player.statusText : "正在解析音频…"
        if (st === "buffering") return Player.statusText !== "" ? Player.statusText : "缓冲中…"
        if (st === "downloading") {
            return (Player.streamFallback ? "流式不可用，" : "")
                   + "下载中 " + Math.round(Player.downloadProgress * 100) + "%"
        }
        if (st === "loading") return Player.statusText
        if (st === "error") return Player.errorText
        if (st === "paused") return "已暂停"
        if (st === "playing") {
            if (Player.playSource === "stream") return "正在播放 · 流式（边听边缓冲）"
            return Player.streamFallback ? "正在播放 · 已切换缓存" : "正在播放 · 本地缓存"
        }
        if (page.previewError !== "") return page.previewError
        if (page.previewChapter) return Player.preferCache ? "点击播放开始（先缓存后播放）" : "点击播放开始（流式播放，边听边缓冲）"
        return ""
    }

    property bool _started: false

    function start() {
        if (_started) return
        _started = true
        bootstrapPreview()
    }

    Component.onCompleted: {
        if (Theme.screenH === Theme.designH) Theme.sync(width, height)
        start()
    }

    TitleBar {
        id: bar
        width: page.width
        title: "正在播放"
        showBack: true
        onBackClicked: Router.back()
    }

    Item {
        id: content
        anchors.top: bar.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom

        CoverImage {
            id: cover
            x: Theme.spacingLarge
            y: Theme.spacingSmall
            width: 32 * Theme.s
            height: 44 * Theme.s
            coverUrl: page.viewCover
            title: page.viewBookTitle
        }

        Text {
            id: titleText
            anchors.left: cover.right
            anchors.leftMargin: Theme.spacingLarge
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingLarge
            anchors.top: cover.top
            text: page.viewBookTitle
            color: Theme.text
            font.pixelSize: Theme.fontLarge
            font.bold: true
            elide: Text.ElideRight
        }

        Text {
            id: chapterText
            anchors.left: titleText.left
            anchors.right: sourceBadge.left
            anchors.rightMargin: Theme.spacingSmall
            anchors.top: titleText.bottom
            anchors.topMargin: Theme.spacingTiny
            text: page.viewChapterTitle
            color: Theme.primary
            font.pixelSize: Theme.fontBody
            elide: Text.ElideRight
        }

        // 音源角标：流式 / 已缓存（回退到缓存时显示「已缓存」）
        Rectangle {
            id: sourceBadge
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingLarge
            anchors.verticalCenter: chapterText.verticalCenter
            visible: Player.playSource !== ""
            width: Player.playSource !== ""
                   ? (sourceBadgeText.implicitWidth + 2 * Theme.spacingSmall) : 0
            height: Math.max(16 * Theme.s, 13 * Theme.s)
            radius: height / 2
            color: Player.playSource === "stream" ? Theme.primaryDim : Theme.success

            Text {
                id: sourceBadgeText
                anchors.centerIn: parent
                text: Player.playSource === "stream" ? "流式" : "已缓存"
                color: "#FFFFFF"
                font.pixelSize: Theme.fontTiny
            }
        }

        Text {
            id: artistText
            anchors.left: titleText.left
            anchors.right: titleText.right
            anchors.top: chapterText.bottom
            anchors.topMargin: Theme.spacingTiny
            text: page.viewArtist !== "" ? ("演播：" + page.viewArtist) : ""
            color: Theme.textMuted
            font.pixelSize: Theme.fontSmall
            elide: Text.ElideRight
        }

        Text {
            id: statusText
            anchors.left: titleText.left
            anchors.right: titleText.right
            anchors.top: artistText.bottom
            anchors.topMargin: Theme.spacingTiny
            text: page.statusLine()
            color: Player.playState === "error" ? Theme.accent : Theme.textMuted
            font.pixelSize: Theme.fontTiny
            elide: Text.ElideRight
        }

        // 信息区最低点（封面底部 / 文本底部取大者），进度条从这里往下排，避免小屏重叠
        Item {
            id: infoBottom
            anchors.left: parent.left
            anchors.top: parent.top
            width: 1
            height: Math.max(cover.y + cover.height, statusText.y + statusText.height)
        }

        // 进度条 + 时间
        Text {
            id: timeCur
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingLarge
            anchors.top: infoBottom.bottom
            anchors.topMargin: Theme.spacingSmall
            width: 34 * Theme.s
            text: Format.duration(page.viewPosition)
            color: Theme.textMuted
            font.pixelSize: Theme.fontTiny
        }

        PlayerSlider {
            id: slider
            anchors.left: timeCur.right
            anchors.right: timeTotal.left
            anchors.verticalCenter: timeCur.verticalCenter
            value: page.viewDuration > 0 ? page.viewPosition / page.viewDuration : 0
            interactive: page.viewDuration > 0
            onSeekRequested: Player.seek(v * page.viewDuration)
        }

        Text {
            id: timeTotal
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingLarge
            anchors.verticalCenter: timeCur.verticalCenter
            width: 34 * Theme.s
            horizontalAlignment: Text.AlignRight
            text: Format.duration(page.viewDuration)
            color: Theme.textMuted
            font.pixelSize: Theme.fontTiny
        }

        // 控制按钮
        Row {
            id: controlRow
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingLarge
            anchors.top: slider.bottom
            anchors.topMargin: Theme.spacingSmall
            spacing: Theme.spacingSmall

            Item {
                width: Math.max(Theme.touchMin, 34 * Theme.s)
                height: Theme.touchMin
                Rectangle {
                    anchors.fill: parent
                    radius: Theme.radiusMedium
                    color: maPrev.pressed ? Theme.primaryDim : Theme.card
                    Text {
                        anchors.centerIn: parent
                        text: "上一章"
                        color: Theme.text
                        font.pixelSize: Theme.fontSmall
                    }
                }
                MouseArea {
                    id: maPrev
                    anchors.fill: parent
                    onClicked: Player.prev()
                }
            }

            Item {
                width: Math.max(Theme.touchMin, 40 * Theme.s)
                height: Theme.touchMin
                Rectangle {
                    anchors.fill: parent
                    radius: Theme.radiusMedium
                    color: maPlay.pressed ? Theme.primaryDim : Theme.primary
                    Text {
                        anchors.centerIn: parent
                        text: Player.playState === "playing" ? "暂停"
                              : (Player.playState === "buffering" ? "缓冲中"
                              : (Player.playState === "resolving" ? "解析中"
                              : (Player.playState === "downloading" ? "下载中" : "播放")))
                        color: "#FFFFFF"
                        font.pixelSize: Theme.fontBody
                        font.bold: true
                    }
                }
                MouseArea {
                    id: maPlay
                    anchors.fill: parent
                    onClicked: page.togglePlay()
                }
            }

            Item {
                width: Math.max(Theme.touchMin, 34 * Theme.s)
                height: Theme.touchMin
                Rectangle {
                    anchors.fill: parent
                    radius: Theme.radiusMedium
                    color: maNext.pressed ? Theme.primaryDim : Theme.card
                    Text {
                        anchors.centerIn: parent
                        text: "下一章"
                        color: Theme.text
                        font.pixelSize: Theme.fontSmall
                    }
                }
                MouseArea {
                    id: maNext
                    anchors.fill: parent
                    onClicked: Player.next()
                }
            }
        }

        Row {
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingLarge
            anchors.top: slider.bottom
            anchors.topMargin: Theme.spacingSmall
            spacing: Theme.spacingSmall

            Item {
                width: Math.max(Theme.touchMin, 48 * Theme.s)
                height: Theme.touchMin
                Rectangle {
                    anchors.fill: parent
                    radius: Theme.radiusMedium
                    color: maCache1.pressed ? Theme.cardHover : Theme.card
                    border.color: Theme.border
                    border.width: 1
                    Text {
                        anchors.centerIn: parent
                        text: "缓存本章"
                        color: Theme.text
                        font.pixelSize: Theme.fontSmall
                    }
                }
                MouseArea {
                    id: maCache1
                    anchors.fill: parent
                    onClicked: page.cacheChapter()
                }
            }

            Item {
                width: Math.max(Theme.touchMin, 48 * Theme.s)
                height: Theme.touchMin
                Rectangle {
                    anchors.fill: parent
                    radius: Theme.radiusMedium
                    color: maCache2.pressed ? Theme.cardHover : Theme.card
                    border.color: Theme.border
                    border.width: 1
                    Text {
                        anchors.centerIn: parent
                        text: "缓存本册"
                        color: Theme.text
                        font.pixelSize: Theme.fontSmall
                    }
                }
                MouseArea {
                    id: maCache2
                    anchors.fill: parent
                    onClicked: page.cacheBook()
                }
            }
        }
    }
}
