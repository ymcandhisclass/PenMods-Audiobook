pragma Singleton
import QtQuick 2.12

// 屏幕缩放单例（三代 YDP03X：逻辑 800x254，s = height / 170 ≈ 1.49）
// 用法：main.qml 的 Component.onCompleted 里写入 screenW/screenH/s；
//       其它文件用 `import ".."`（模块目录的 qmldir 声明了 singleton）即可拿到 Theme。
Item {
    id: theme

    property real s: 1.0
    readonly property real designW: 320
    readonly property real designH: 170

    property real screenW: designW
    property real screenH: designH

    // 三代宽高比 3.15 > (320/170)*1.25 ≈ 2.35，wide = true
    readonly property real aspect: screenH > 0 ? screenW / screenH : designW / designH
    readonly property bool wide: aspect > (designW / designH) * 1.25
    // 宽屏纵向收一档
    readonly property real sv: wide ? s * 0.9 : s

    // ---- 配色（BiliPocket 深色系）----
    readonly property color bg: "#0D0D0D"
    readonly property color card: "#1E1E1E"
    readonly property color cardHover: "#2A2A2A"
    readonly property color surface: "#161616"
    readonly property color border: "#2C2C2C"
    readonly property color text: "#F0F0F0"
    readonly property color textMuted: "#8F8F9A"
    readonly property color primary: "#00A1D6"
    readonly property color primaryDim: "#0A6E8C"
    readonly property color accent: "#FB7299"
    readonly property color danger: "#E05A5A"
    readonly property color success: "#3CB371"
    readonly property color overlay: "#F70D0D0D"

    // ---- 字号（按高度缩放）----
    readonly property real fontTiny: 7 * s
    readonly property real fontSmall: 8 * s
    readonly property real fontBody: 9 * s
    readonly property real fontNormal: 10 * s
    readonly property real fontLarge: 12 * s
    readonly property real fontTitle: 14 * s
    readonly property real fontHuge: 18 * s

    // ---- 间距 / 圆角 ----
    readonly property real spacingTiny: 2 * s
    readonly property real spacingSmall: 4 * s
    readonly property real spacingNormal: 6 * s
    readonly property real spacingLarge: 10 * s
    readonly property real spacingXLarge: 14 * s

    readonly property real radiusSmall: 4 * s
    readonly property real radiusMedium: 6 * s
    readonly property real radiusLarge: 10 * s

    // ---- 固定尺寸 ----
    readonly property real titleBarHeight: 30 * s
    readonly property real rowHeight: 40 * s
    readonly property real listRowHeight: 34 * s
    readonly property real buttonHeight: 24 * s
    // 触控笔尖抖动，命中区不小于 40x40
    readonly property real touchMin: Math.max(40, 28 * s)
    readonly property real coverW: 26 * s
    readonly property real coverH: 35 * s

    // main.qml 启动时写入；页面单独加载（离屏预览）时兜底调用
    function sync(w, h) {
        screenW = w
        screenH = h
        s = h > 0 ? h / designH : 1.0
    }
}
