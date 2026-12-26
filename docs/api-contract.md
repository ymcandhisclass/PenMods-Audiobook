# PenMods-Audiobook 接口契约（前后端唯一事实源）

- 仓库根 = 设备上的插件目录：`/userdisk/PenMods/plugins/com.iting.audiobook/`
- 本地服务：`server`（Go，linux/arm64 静态），监听 `http://127.0.0.1:8731`
- QML 通过 `XMLHttpRequest` 调它；**所有响应一律 HTTP 200 + JSON 信封**，失败用 `ok:false`：

```json
{"ok": false, "code": "WAF", "error": "站点校验拦截（403），已冷却 60 秒后重试"}
```

`code` ∈ `NET | WAF | PARSE | NOTFOUND | DISK | BADARG | RATE | INTERNAL`。
成功响应一律带 `"ok": true`。

## 数据模型

```ts
type Book = {
  bookid: string      // "31402"
  title: string
  author: string      // 演播
  cover: string       // 绝对 URL（image.itingshu.net），可为空串
  category: string    // "儿童故事"，可为空串
  episodes: string    // "连载至第920集"
  intro: string       // 简介，可为空串
  url: string         // "/youshengxiaoshuo/31402/"
}

type Chapter = {
  seq: number         // 章节序号（从 1 起，按列表顺序）
  cid: string         // "204803"
  title: string
  url: string         // "/play/31402_1_204803.html"（后续 /api/audio 直接用它）
  cached: boolean
  sizeBytes: number   // 已缓存时 >0
  durationMs: number  // 已缓存时 >0
}

type CacheItem = {
  bookid: string
  bookTitle: string
  cid: string
  title: string
  seq: number
  sizeBytes: number
  durationMs: number
  mtimeMs: number
  path: string        // 设备上的绝对路径
}
```

## 端点

| # | 方法 | 路径 | 请求 | 响应 |
|---|---|---|---|---|
| 1 | GET | `/health` | — | `{"ok":true,"version":"0.1.4","pid":123,"uptime":12}` |
| 2 | GET | `/api/home` | — | `{"ok":true,"books":[Book]}` 最近更新（≤20 条） |
| 3 | GET | `/api/search?kw=蛇小钰&page=1` | kw 必填（UTF-8 已 URL 编码） | `{"ok":true,"kw":"…","page":1,"books":[Book]}`；**无结果时 `books: []` 且 ok:true** |
| 4 | GET | `/api/book?id=31402&page=1` | id 数字；page 从 1 起 | `{"ok":true,"book":Book,"chapters":[Chapter],"page":1,"totalPages":19}` |
| 5 | GET | `/api/audio?url=%2Fplay%2F31402_1_204803.html` | 播放页路径（也可传完整 URL） | `{"ok":true,"audioUrl":"https://mp3hs…m4a?sign=…","name":"…","next":{"url":"/play/…","cid":"…"},"streamable":true,"bytes":0,"durationMs":0,"cached":false}` |
| 6 | GET | `/api/cache` | — | `{"ok":true,"items":[CacheItem],"totalBytes":0,"limitBytes":1073741824,"freeBytes":0}` |
| 7 | POST | `/api/cache/add` | `{"bookid":"31402","cid":"204803","url":"/play/…","bookTitle":"…","title":"…","seq":1}`；可选 `"audioUrl":"https://…m4a?sign=…"`（已解析好的直链，带上就不再取址，流式失败回退缓存时用） | `{"ok":true,"taskId":"t1"}` |
| 8 | GET | `/api/cache/task?id=t1` | — | `{"ok":true,"task":{"id":"t1","state":"running\|done\|error","received":0,"total":275858,"error":""}}` |
| 9 | POST | `/api/cache/delete` | `{"bookid":"…","cid":"…"}` 单章 / `{"bookid":"…"}` 整册 / `{"all":true}` 全部 | `{"ok":true,"deleted":3}` |
| 10 | GET | `/api/cover?u=<urlencoded>` | 图片绝对 URL | 图片二进制（非 JSON） |
| 11 | GET | `/api/settings` | — | `{"ok":true,"settings":{"node":1,"cacheLimitMB":1024,"requestIntervalMs":1200,"preferCache":false,"version":"0.1.4","siteStatus":"ok"}}` |
| 12 | POST | `/api/settings` | `{"node":1..4,"cacheLimitMB":256..8192,"requestIntervalMs":500..5000,"preferCache":true|false}`（字段可缺省，只改传了的） | `{"ok":true,"settings":{…}}` |

## 上游调用（服务端内部，已实测）

```text
# 搜索（SSR HTML）
GET https://www.itingshu.net/novelsearch/search/result.html?searchword=<kw>
    → a[href*="/youshengxiaoshuo/{bookid}/"] + 封面 img + "连载至第N集"

# 书籍详情
GET https://www.itingshu.net/youshengxiaoshuo/{bookid}/
    → title / 演播 / 封面 / 简介 / "查看全部章节" 的 /itingshus/{a}/{b}.html

# 章节列表（每页 50 条）
GET https://www.itingshu.net/itingshus/{a}/{b}.html?page=N

# 取音频地址（移动站，纯 HTTP 可通；**不要**用 www 的 /api/mapi/play，已返回 404）
GET  https://m.itingshu.net/play/{bookid}_{seq}_{cid}.html
     → <meta name="_b" content="…">  _p  _c   （源码里 name= 与 content= 之间没有空格！）
POST https://m.itingshu.net/api/key/readplay
     Headers: Content-Type: application/json ; sign: <meta _c>
     Body:    {"encodedData": base64(encodeURIComponent(JSON{novelid:_b,chapterid:_p,type:2,salt:_c}))}
     → {"status":200,"audioUrl":"https://mp3hs.audio3.top/audios/…m4a?sign=…","sign":"<下一章 _c>",
        "name":"…","info":{"preinfo":{"url":…},"nextinfo":{"id":…,"url":…}}}

# 音频下载（签名会过期 → 取址后立刻下载）
GET <audioUrl>  Headers: Referer: https://m.itingshu.net/    → audio/mp4, ftyp 头
```

### 两个必须遵守的上游约束（实测，2026-12）

1. **TLS 指纹**：itingshu.net 在 Cloudflare 后按 JA3/JA4 拦客户端。Go 标准库
   `crypto/tls` 会被稳定 403 `Your request was blocked.`（同机 OpenSSL/python 正常）。
   站内请求必须走 `uTLS`（`HelloChrome_Auto` / `HelloIOS_Auto`）+ HTTP/2。
2. **移动站 UA 决定页面变体**：`m.itingshu.net/play/…` 会按 UA 返回两套前端：
   - **iOS/Safari UA** → `<meta name="_c">` 是五段下划线格式（如 `9d8d1_a0e22_9e5b7_2e877_121067`），
     这套 `_c` 直接能换到 `audioUrl`；
   - Android/桌面 Chrome UA → `_c` 是 32 位 hex，属于另一套流程，用它调 readplay
     只会拿到「回显请求体」的 JSON 数组 `[{"novelid":…}]`。
   所以**移动站请求必须用 iPad/iPhone Safari UA**；拿到回显数组时应判 `PARSE`
   并重新取一份播放页（换新 `_c`）重试。

编码细节（`encodedData`）：按 JS 的 `encodeURIComponent` 语义转义（不转义
`A-Z a-z 0-9 - _ . ! ~ * ' ( )`），再对这段 ASCII 做标准 base64。

### 搜索「无结果」与提示页（2026-12-12 实测）

无结果时站点不返回结果列表，而是一张「友情提示信息」页（约 2.8KB）：

```html
<title>爱听书 友情提示信息</title> … <h2>爱听书失败提示</h2> <p>抱歉，无相关内容！</p> …
```

后端必须把这类页面判成 **`ok:true` + `books: []`**（前端显示"没找到相关书籍"空态），
不能当成解析失败。若提示页写的是「搜索过于频繁」「请稍后再试」之类，返回
`code:"RATE"`，并把页面里的提示文字放进 `error` 供前端原样展示。

### 播放方式设置（preferCache，2026-12-26）

`/api/settings` 的 `preferCache` 决定**未缓存章节**怎么播（已缓存章节始终直接播本地 `file://`）：

| 值 | 行为 | 请求链 |
|----|------|--------|
| `false`（默认） | 流式优先：边听边缓冲，失败回退缓存 | `GET /api/audio`（1 次）→ 播流；失败 → `POST /api/cache/add{audioUrl:已取直链}` |
| `true` | 先缓存后播：先下载到本地再播 | `POST /api/cache/add`（不带 audioUrl，服务端取址）→ 轮询 task → 播本地 |

- 持久化在 `<data>/data/settings.json`；`POST /api/settings {"preferCache":true}` 立即生效。
- QML 在每次播放未缓存章节前读一次 `GET /api/settings` 再决定路径（设置读不到时按默认流式优先）。
- 设置页「播放方式」两个选项：`流式播放` / `先缓存后播`。

### 流式播放（边听边缓冲，2026-12-12 实测）

`/api/audio` 的 `audioUrl` 可以**直接当媒体源**：

- 不需要 `Referer`，直接 `GET` 返回 `200 audio/mp4`（单章 0.3–5MB）；
- `streamable:true` 表示可直接流式播放；`cached:true` 时 `bytes`/`durationMs` 取自本地缓存索引
  （未缓存时两者为 0，后端不会为了填这两个字段额外请求 CDN）；
- 但 CDN **不支持 Range**（没有 `Accept-Ranges`，Range 请求返回整包且无 `Content-Range`），
  所以流式播放的 seek 可能不精确；QML 侧应「流式优先、失败回退到缓存后播放」，
  显式缓存仍走 `/api/cache/add`（落盘后可用 `file://` 离线播）。
- 签名直链有有效期（`sign` 内含过期时间，约 1 小时）。
- **每次播放只解析一次直链**（2026-12-26 定稿）：QML 流式起播失败/超时**不再重新取址**，
  直接回退缓存，并在 `POST /api/cache/add` 里带上这次已取到的 `audioUrl`，服务端按它下载
  （`audioUrl` 非空时不再调取址接口）。取址本身失败则直接报错，不自动重试。
  背景：取址接口重复调用会拿到 `404` 干扰链接（随机喜马拉雅直链），且请求越密越易触发 WAF 冷却；
  移动站 `readplay` 实测同章连取 3 次仍为真地址，但为了稳妥仍按「一次播放一次取址」实现。

## 服务端约束

- 只绑 `127.0.0.1`；`-port` 可覆盖，默认 8731。
- 缓存：`<插件目录>/cache/<bookid>/<cid>.m4a` + `cache/index.json`（tmp+rename 原子写）。
- 下载：`.part` → 校验 `ftyp` + 大小 >10KB + mvhd 时长 → rename；并发 ≤2。
- 站点请求：全局最小间隔（默认 1200ms）；403/521 冷却 60s；失败重试 ≤2 次。
- 磁盘：写入前检查剩余空间，<200MB 返回 `code:"DISK"`。
- 日志：`<插件目录>/server.log` 追加；**不要**写 stdout 管道（会 SIGPIPE）。
- 参数校验：bookid/cid 只允许数字；`url` 只接受 `/play/` 相对路径或 `https://(www|m).itingshu.net/play/…`。

## QML 侧约定

- 基础地址 `http://127.0.0.1:8731`，封装在 `qml/Audiobook/Api.js`。
- 启动：`/health` 失败 → `shell.startDetached("sh " + pluginDir + "/run_server.sh")` → 300ms 轮询，最多 8s。
- 看门狗：15s 一次 `/health`，连续 3 次失败重启服务。
- 插件的目录：`qml/Audiobook/`，模块名 `Audiobook`，`import Audiobook 1.0`。
- 禁止：`import QtQuick.Controls`、`property qint64`、`Rectangle` 上的 `padding`、大面积阴影/模糊。
- 屏幕：逻辑 800×254，`Theme.s = height/170`，`Theme.sv` 宽屏纵向收一档；可点区 ≥40×40。
