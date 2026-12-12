import QtQuick 2.12
import ".."
import "../components"
import "../Api.js" as Api
import "../Format.js" as Format

// 缓存管理：GET /api/cache（按书分组）、POST /api/cache/delete（单章/整册/全部）
Item {
    id: page

    width: parent ? parent.width : 800
    height: parent ? parent.height : 254
    property var params: ({})

    property var groups: []
    property int totalBytes: 0
    property int limitBytes: 0
    property int freeBytes: 0
    property bool loading: true
    property string errorText: ""
    property bool pendingClear: false

    function load() {
        page.loading = true
        page.errorText = ""
        Api.cacheList().then(function (res) {
            page.totalBytes = res.totalBytes || 0
            page.limitBytes = res.limitBytes || 0
            page.freeBytes = res.freeBytes || 0
            page.groups = page._group(res.items || [])
            page.loading = false
        }).catch(function (err) {
            page.groups = []
            page.loading = false
            page.errorText = err.message || "加载失败"
        })
    }

    function _group(items) {
        var list = []
        var map = ({})
        for (var i = 0; i < items.length; i++) {
            var it = items[i]
            var bid = "" + it.bookid
            if (!map[bid]) {
                map[bid] = { bookid: bid, bookTitle: "" + (it.bookTitle || "未知书籍"), items: [], totalBytes: 0 }
                list.push(map[bid])
            }
            map[bid].items.push(it)
            map[bid].totalBytes += (it.sizeBytes || 0)
        }
        return list
    }

    function deleteChapter(group, item) {
        Api.cacheDelete({ bookid: group.bookid, cid: "" + item.cid }).then(function () {
            Router.toast("已删除 1 章")
            page.load()
        }).catch(function (err) {
            Router.toast(err.message || "删除失败")
        })
    }

    function deleteBook(group) {
        Api.cacheDelete({ bookid: group.bookid }).then(function () {
            Router.toast("已删除整册缓存")
            page.load()
        }).catch(function (err) {
            Router.toast(err.message || "删除失败")
        })
    }

    function clearAll() {
        if (!page.pendingClear) {
            page.pendingClear = true
            Router.toast("再点一次「清空」确认删除全部缓存")
            confirmTimer.restart()
            return
        }
        page.pendingClear = false
        Api.cacheDelete({ all: true }).then(function () {
            Router.toast("缓存已清空")
            page.load()
        }).catch(function (err) {
            Router.toast(err.message || "清空失败")
        })
    }

    Timer {
        id: confirmTimer
        interval: 3500
        repeat: false
        onTriggered: page.pendingClear = false
    }

    Connections {
        target: Player
        function onCacheChanged(bookid, cid) { page.load() }
    }

    property bool _started: false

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
        title: "缓存管理"
        showBack: true
        onBackClicked: Router.back()
    }

    // 汇总条
    Item {
        id: summary
        anchors.top: bar.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        height: 30 * Theme.s

        Text {
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingLarge
            anchors.verticalCenter: parent.verticalCenter
            text: "共 " + page.groups.length + " 本 · "
                  + Format.size(page.totalBytes)
                  + (page.limitBytes > 0 ? (" / 上限 " + Format.size(page.limitBytes)) : "")
            color: Theme.textMuted
            font.pixelSize: Theme.fontSmall
        }

        Item {
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingNormal
            anchors.top: parent.top
            anchors.bottom: parent.bottom
            width: Math.max(Theme.touchMin, 34 * Theme.s)

            Rectangle {
                anchors.fill: parent
                radius: Theme.radiusMedium
                color: page.pendingClear ? Theme.danger : Theme.card
                Text {
                    anchors.centerIn: parent
                    text: page.pendingClear ? "确认清空" : "清空"
                    color: Theme.text
                    font.pixelSize: Theme.fontSmall
                }
            }
            MouseArea {
                anchors.fill: parent
                onClicked: page.clearAll()
            }
        }
    }

    Flickable {
        id: flick
        anchors.top: summary.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.leftMargin: Theme.spacingNormal
        anchors.rightMargin: Theme.spacingNormal
        clip: true
        contentWidth: width
        contentHeight: groupColumn.height + 2 * Theme.spacingNormal
        boundsBehavior: Flickable.StopAtBounds

        Column {
            id: groupColumn
            width: flick.width
            spacing: Theme.spacingSmall

            Repeater {
                model: page.groups

                delegate: Column {
                    id: groupCol
                    property var group: modelData

                    width: groupColumn.width
                    spacing: 1

                    Item {
                        width: parent.width
                        height: Math.max(Theme.touchMin, 24 * Theme.s)

                        Text {
                            anchors.left: parent.left
                            anchors.verticalCenter: parent.verticalCenter
                            anchors.right: sizeText.left
                            text: groupCol.group.bookTitle
                            color: Theme.text
                            font.pixelSize: Theme.fontBody
                            elide: Text.ElideRight
                        }

                        Text {
                            id: sizeText
                            anchors.right: delBookBtn.left
                            anchors.rightMargin: Theme.spacingSmall
                            anchors.verticalCenter: parent.verticalCenter
                            text: Format.size(groupCol.group.totalBytes)
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontTiny
                        }

                        Item {
                            id: delBookBtn
                            anchors.right: parent.right
                            anchors.top: parent.top
                            anchors.bottom: parent.bottom
                            width: Math.max(Theme.touchMin, 30 * Theme.s)

                            Rectangle {
                                anchors.fill: parent
                                radius: Theme.radiusSmall
                                color: Theme.card
                                Text {
                                    anchors.centerIn: parent
                                    text: "删除本册"
                                    color: Theme.danger
                                    font.pixelSize: Theme.fontTiny
                                }
                            }
                            MouseArea {
                                anchors.fill: parent
                                onClicked: page.deleteBook(groupCol.group)
                            }
                        }
                    }

                    Repeater {
                        model: groupCol.group.items

                        delegate: Item {
                            width: groupColumn.width
                            height: Theme.listRowHeight

                            Text {
                                anchors.left: parent.left
                                anchors.leftMargin: Theme.spacingNormal
                                anchors.right: rowSize.left
                                anchors.verticalCenter: parent.verticalCenter
                                text: (modelData.seq ? Format.seqShort(modelData.seq) + ". " : "") + (modelData.title || "")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontSmall
                                elide: Text.ElideRight
                            }

                            Text {
                                id: rowSize
                                anchors.right: rowDel.left
                                anchors.rightMargin: Theme.spacingSmall
                                anchors.verticalCenter: parent.verticalCenter
                                text: Format.size(modelData.sizeBytes || 0)
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontTiny
                            }

                            Item {
                                id: rowDel
                                anchors.right: parent.right
                                anchors.top: parent.top
                                anchors.bottom: parent.bottom
                                width: Theme.touchMin

                                Text {
                                    anchors.centerIn: parent
                                    text: "删除"
                                    color: Theme.danger
                                    font.pixelSize: Theme.fontTiny
                                }
                                MouseArea {
                                    anchors.fill: parent
                                    onClicked: page.deleteChapter(groupCol.group, modelData)
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    Loading {
        anchors.centerIn: parent
        visible: page.loading
        text: "正在加载"
    }

    Text {
        anchors.centerIn: parent
        visible: !page.loading && page.errorText === "" && page.groups.length === 0
        text: "还没有缓存章节"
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
}
