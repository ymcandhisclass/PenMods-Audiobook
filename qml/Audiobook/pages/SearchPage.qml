import QtQuick 2.12
import ".."
import "../components"
import "../Api.js" as Api

// 搜索页：GET /api/search?kw=&page=
Item {
    id: page

    width: parent ? parent.width : 800
    height: parent ? parent.height : 254
    property var params: ({})

    property string keyword: ""
    property var results: []
    property int pageNo: 0
    property bool loading: false
    property bool loadingMore: false
    property string errorText: ""

    function doSearch(p) {
        var kw = "" + page.keyword
        if (kw === "") {
            Router.toast("请输入关键词")
            return
        }
        if (p <= 1) {
            page.loading = true
            page.errorText = ""
            page.results = []
        } else {
            page.loadingMore = true
        }
        Api.search(kw, p).then(function (res) {
            var books = res.books || []
            if (p <= 1) page.results = books
            else page.results = page.results.concat(books)
            page.pageNo = p
            page.loading = false
            page.loadingMore = false
        }).catch(function (err) {
            page.loading = false
            page.loadingMore = false
            page.errorText = err.message || "搜索失败"
        })
    }

    Component.onCompleted: {
        if (Theme.screenH === Theme.designH) Theme.sync(width, height)
    }

    TitleBar {
        id: bar
        width: page.width
        title: "搜索"
        showBack: true
        onBackClicked: Router.back()
    }

    SearchBar {
        id: searchBar
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: bar.bottom
        anchors.leftMargin: Theme.spacingNormal
        anchors.rightMargin: Theme.spacingNormal
        anchors.topMargin: Theme.spacingSmall
        text: page.keyword
        onEditRequested: {
            kb.text = page.keyword
            kb.visible = true
        }
        onSearchClicked: {
            var kw = "" + searchBar.text
            page.keyword = kw
            if (kw.replace(/\s/g, "") === "") {
                Router.toast("请输入关键词")
                return
            }
            page.doSearch(1)
        }
    }

    ListView {
        id: list
        anchors.top: searchBar.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.margins: Theme.spacingNormal
        anchors.topMargin: Theme.spacingSmall
        clip: true
        model: page.results
        spacing: 1

        delegate: BookRow {
            width: list.width
            book: modelData
            onClicked: Router.go("BookPage", { book: modelData })
        }

        onAtYEndChanged: {
            if (atYEnd && !page.loading && !page.loadingMore && page.results.length > 0) {
                page.doSearch(page.pageNo + 1)
            }
        }
    }

    // 翻页 loading：右下角小提示，不占列表行
    Rectangle {
        anchors.right: list.right
        anchors.bottom: list.bottom
        anchors.rightMargin: Theme.spacingSmall
        anchors.bottomMargin: Theme.spacingSmall
        visible: page.loadingMore
        width: moreText.implicitWidth + 2 * Theme.spacingNormal
        height: Math.max(24 * Theme.s, 18 * Theme.s)
        radius: height / 2
        color: Theme.card
        border.color: Theme.border
        border.width: 1

        Text {
            id: moreText
            anchors.centerIn: parent
            text: "加载中…"
            color: Theme.textMuted
            font.pixelSize: Theme.fontTiny
        }
    }

    Loading {
        anchors.centerIn: parent
        visible: page.loading && page.results.length === 0
        text: "正在搜索"
    }

    Text {
        anchors.centerIn: parent
        visible: !page.loading && page.errorText === "" && page.results.length === 0 && page.keyword === ""
        text: "输入关键词搜索书名 / 演播"
        color: Theme.textMuted
        font.pixelSize: Theme.fontBody
    }

    Text {
        anchors.centerIn: parent
        width: parent.width - 4 * Theme.spacingXLarge
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.WordWrap
        visible: !page.loading && page.errorText !== ""
        text: page.errorText
        color: Theme.textMuted
        font.pixelSize: Theme.fontBody
    }

    // 虚拟键盘输入层（宿主输入页优先，失败自绘兜底）
    VirtualKeyboardInput {
        id: kb
        anchors.fill: parent
        z: 500
        visible: false
        title: "输入关键词"
        onAccepted: {
            kb.visible = false
            page.keyword = "" + value
            page.doSearch(1)
        }
        onCancelled: kb.visible = false
    }
}
