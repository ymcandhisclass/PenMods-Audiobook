.pragma library

// QML 侧唯一的 HTTP 入口：本地 Go 服务 http://127.0.0.1:8731
// 所有响应都是 HTTP 200 + JSON 信封；ok:false 时 reject({code, message})。
// Promise 风格（Qt 5.15 的 QML JS 引擎自带 Promise）。

var BASE = "http://127.0.0.1:8731"
var DEFAULT_TIMEOUT = 15000

function _error(code, message) {
    return { ok: false, code: code || "NET", message: message || "网络请求失败" }
}

function request(method, path, body, timeoutMs) {
    return new Promise(function (resolve, reject) {
        var xhr = new XMLHttpRequest()
        var finished = false
        var timer = null

        function fail(code, message) {
            if (finished) return
            finished = true
            if (timer) { try { timer.stop() } catch (e0) {} }
            reject(_error(code, message))
        }

        function ok(data) {
            if (finished) return
            finished = true
            if (timer) { try { timer.stop() } catch (e0) {} }
            resolve(data)
        }

        xhr.onreadystatechange = function () {
            if (xhr.readyState !== 4) return
            if (finished) return
            var text = ""
            try { text = xhr.responseText || "" } catch (e1) { text = "" }
            if (xhr.status !== 200) {
                fail("NET", "本地服务返回 HTTP " + xhr.status)
                return
            }
            var data = null
            try { data = JSON.parse(text) } catch (e2) {
                fail("PARSE", "响应不是合法 JSON")
                return
            }
            if (!data || data.ok !== true) {
                var code = (data && data.code) ? data.code : "INTERNAL"
                var msg = (data && data.error) ? data.error : "服务返回失败"
                fail(code, msg)
                return
            }
            ok(data)
        }

        try {
            xhr.open(method, BASE + path, true)
            xhr.timeout = timeoutMs || DEFAULT_TIMEOUT
            xhr.ontimeout = function () { fail("NET", "请求超时") }
            xhr.onerror = function () { fail("NET", "无法连接本地服务") }
            if (method === "POST") {
                xhr.setRequestHeader("Content-Type", "application/json")
                xhr.send(JSON.stringify(body || {}))
            } else {
                xhr.send()
            }
        } catch (e3) {
            fail("NET", "请求发送失败: " + e3)
        }
    })
}

function get(path, params, timeoutMs) {
    var url = path
    if (params) {
        var parts = []
        for (var k in params) {
            if (!params.hasOwnProperty(k)) continue
            var v = params[k]
            if (v === undefined || v === null) continue
            parts.push(encodeURIComponent(k) + "=" + encodeURIComponent("" + v))
        }
        if (parts.length > 0) url += (url.indexOf("?") >= 0 ? "&" : "?") + parts.join("&")
    }
    return request("GET", url, null, timeoutMs)
}

function post(path, body, timeoutMs) {
    return request("POST", path, body || {}, timeoutMs)
}

// ---- 契约端点封装（qml/Audiobook 里只用这些名字，端点变了只改这里）----
function health(timeoutMs) { return get("/health", null, timeoutMs || 2500) }
function home() { return get("/api/home") }
function search(kw, page) { return get("/api/search", { kw: kw, page: page || 1 }) }
function book(id, page) { return get("/api/book", { id: id, page: page || 1 }) }
function audio(url) { return get("/api/audio", { url: url }) }
function cacheList() { return get("/api/cache") }
function cacheAdd(payload) { return post("/api/cache/add", payload) }
function cacheTask(id) { return get("/api/cache/task", { id: id }) }
function cacheDelete(payload) { return post("/api/cache/delete", payload) }
function getSettings() { return get("/api/settings") }
function saveSettings(patch) { return post("/api/settings", patch) }

// 封面走本地代理 /api/cover（二进制，直接给 Image.source）
function coverUrl(u) {
    if (!u) return ""
    return BASE + "/api/cover?u=" + encodeURIComponent(u)
}
