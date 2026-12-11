import QtQuick 2.12
import ".."

// 服务不可用/致命错误浮层：提示看 server.log，带重试
Rectangle {
    id: overlay

    property string message: "本地服务未启动"
    property string hint: "请查看插件目录下的 server.log（/userdisk/PenMods/plugins/com.iting.audiobook/server.log）"
    signal retryClicked()

    color: Theme.overlay

    Column {
        anchors.centerIn: parent
        width: Math.min(parent.width - 4 * Theme.spacingXLarge, 480 * Theme.s)
        spacing: Theme.spacingNormal

        Text {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            text: "! 出错了"
            color: Theme.accent
            font.pixelSize: Theme.fontTitle
            font.bold: true
        }

        Text {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
            text: overlay.message
            color: Theme.text
            font.pixelSize: Theme.fontBody
        }

        Text {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
            text: overlay.hint
            color: Theme.textMuted
            font.pixelSize: Theme.fontSmall
        }

        Item {
            width: parent.width
            height: Theme.touchMin

            Rectangle {
                anchors.centerIn: parent
                width: Math.max(Theme.touchMin, 60 * Theme.s)
                height: Math.max(Theme.touchMin, 24 * Theme.s)
                radius: Theme.radiusMedium
                color: Theme.primary

                Text {
                    anchors.centerIn: parent
                    text: "重试"
                    color: "#FFFFFF"
                    font.pixelSize: Theme.fontBody
                    font.bold: true
                }
                MouseArea {
                    anchors.fill: parent
                    onClicked: overlay.retryClicked()
                }
            }
        }
    }
}
