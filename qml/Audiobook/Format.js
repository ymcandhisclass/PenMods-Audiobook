.pragma library

// 纯展示用的格式化函数

function pad2(n) {
    n = Math.floor(n)
    return n < 10 ? "0" + n : "" + n
}

// ms -> mm:ss / h:mm:ss
function duration(ms) {
    var total = Math.floor((ms || 0) / 1000)
    if (total < 0) total = 0
    var h = Math.floor(total / 3600)
    var m = Math.floor((total % 3600) / 60)
    var s = total % 60
    if (h > 0) return h + ":" + pad2(m) + ":" + pad2(s)
    return m + ":" + pad2(s)
}

// bytes -> "12.3 MB" / "812 KB"
function size(bytes) {
    var b = bytes || 0
    if (b <= 0) return "0 B"
    if (b >= 1024 * 1024 * 1024) return (b / (1024 * 1024 * 1024)).toFixed(1) + " GB"
    if (b >= 1024 * 1024) return (b / (1024 * 1024)).toFixed(1) + " MB"
    if (b >= 1024) return Math.round(b / 1024) + " KB"
    return Math.round(b) + " B"
}

// 章节序号
function seq(n) {
    if (n === undefined || n === null || n === "") return ""
    return "第" + n + "集"
}

// 短序号（列表左侧用，标题里通常已含"第N集"）
function seqShort(n) {
    if (n === undefined || n === null || n === "") return ""
    var v = Math.floor(n)
    return v < 10 ? ("0" + v) : ("" + v)
}

// 百分比文字
function percent(part, total) {
    if (!total || total <= 0) return "0%"
    return Math.round(100 * part / total) + "%"
}

function clamp(v, lo, hi) {
    return v < lo ? lo : (v > hi ? hi : v)
}
