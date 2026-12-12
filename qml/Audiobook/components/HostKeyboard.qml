import QtQuick 2.12
import "qrc:/qml/commons"

// 宿主原生输入页弹层（照抄 BiliPocket 真机可跑实现）
//
// 注意：本文件依赖宿主的 qrc:/qml/commons（YPagePopHelper）与 YInputPage，
// 只在运行时被 VirtualKeyboardInput.qml 用 Qt.createComponent 动态创建；
// 不要被任何页面静态 import，也不要写进 qmldir，否则离屏预览会加载失败。
//
// 关键三处（与 BiliPocket 一致）：
//   1) 根节点是宿主原生 YPagePopHelper（isShowing 跟随 keyboardOpen）；
//   2) YInputPage 用 component.incubateObject(helper.containerItem) 孵到容器里；
//   3) 创建成功后 enterText(initialText) + show()，再接 backButtonClicked / inputFinished。
YPagePopHelper {
    id: helper
    z: 99

    property string title: ""
    property string initialText: ""
    property bool keyboardOpen: false

    signal accepted(string content)
    signal dismissed()

    isShowing: keyboardOpen

    function open(prefill) {
        if (prefill !== undefined && prefill !== null) initialText = String(prefill)

        // 先按 2 代路径创建；3 代宿主若未部署别名则退回 input/ 下的实现
        var component = Qt.createComponent("qrc:/qml/YInputPage.qml")
        if (component.status === Component.Error) {
            component.destroy()
            component = Qt.createComponent("qrc:/qml/input/YInputPage.qml")
        }
        if (component.status === Component.Error) {
            console.error("HostKeyboard: 创建 YInputPage 失败: " + component.errorString())
            component.destroy()
            return
        }

        if (Component.Ready === component.status) {
            var incubator = component.incubateObject(helper.containerItem)
            if (incubator.status !== Component.Ready) {
                incubator.onStatusChanged = function (status) {
                    if (status === Component.Ready) {
                        helper.inputPageCreated(incubator.object)
                    } else if (status === Component.Error) {
                        console.error("HostKeyboard: YInputPage 孵化失败: " + component.errorString())
                    }
                }
            } else {
                helper.inputPageCreated(incubator.object)
            }
        }
    }

    function inputPageCreated(keyboardPage) {
        keyboardPage.backButtonClicked.connect(function () {
            keyboardOpen = false
            if (keyboardPage.todoDestroy) keyboardPage.todoDestroy()
            keyboardPage = null
            helper.dismissed()
        })

        keyboardPage.inputFinished.connect(function (content) {
            keyboardOpen = false
            if (keyboardPage.todoDestroy) keyboardPage.todoDestroy()
            helper.accepted(content)
        })

        keyboardPage.enterText(helper.initialText)
        if (keyboardPage.show) keyboardPage.show()
        keyboardOpen = true
    }
}
