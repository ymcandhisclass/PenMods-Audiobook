pragma Singleton
import QtQuick 2.12

// 页面栈的宿主桥：main.qml 启动时把 Router.host 指向自己的根对象。
// 页面/组件只调用 Router.xxx，脱离宿主单独加载时全部静默 no-op。
Item {
    id: router

    property var host: null

    function go(page, params) {
        if (host && typeof host.go === "function") host.go(page, params || ({}))
    }

    function back() {
        if (host && typeof host.back === "function") host.back()
    }

    function toast(message) {
        if (host && typeof host.toast === "function") host.toast("" + message)
    }

    function currentPage() {
        return host ? ("" + host.currentPage) : ""
    }
}
