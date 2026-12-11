# server/testdata —— 真实抓包固件（2026-12-11，由 Lead 抓取）

内容全部来自 `itingshu.net` 的**真实响应**，用于离线单测（`go test` 不需要联网）。
**不要覆盖这些文件**；需要新页面时告诉 Lead。

| 文件 | 来源 | 用途 |
|---|---|---|
| `home.html` | `GET https://www.itingshu.net/` | `/api/home` 首页推荐/最近更新解析 |
| `search.html` | `GET /novelsearch/search/result.html?searchword=蛇小钰`（URL 编码） | `/api/search` 解析 |
| `book.html` | `GET /youshengxiaoshuo/31402/` | 书籍详情：书名/演播/封面/简介/章节入口 |
| `chapters.html` | `GET /itingshus/uiQlBg/WBwhVJvhUAuaOlEb.html`（第 1 页） | 章节列表，每页 50 条 |
| `chapters_p2.html` | 同上 `?page=2` | 分页 |
| `play_mobile.html` | `GET https://m.itingshu.net/play/31402_1_204803.html` | 取 `<meta name="_b">/_p/_c` |
| `readplay.json` | `POST https://m.itingshu.net/api/key/readplay` | 取音频地址的请求/响应固件（audioUrl 的 sign 已脱敏） |

## 抓包时确认的结构要点（写解析时必须遵守）

1. **章节列表路径是会话相关的混淆串，同一本书两次请求会不同**：
   第一次抓到 `/itingshus/uiQlBg/WBwhVJvgUJucPqAh.html`，第二次抓到
   `/itingshus/uiQlBg/WBwhVJvhUAuaOlEb.html`。所以**必须每次从书籍页里现解析**，不能缓存/硬编码。
2. 页面 meta 标签的 `name=` 与 `content=` 之间**没有空格**：`<meta name="_b"content="udLoAc"/>`。
   正则要写成 `name="_b"\s*content="([^"]*)"`。
3. `_c` 每次响应都变（是一次性 salt/sign），readplay 请求必须用**同一页面里读到的 `_c`**。
4. readplay 的 `encodedData` = `base64(encodeURIComponent(JSON.stringify({novelid,chapterid,type:2,salt})))`；
   `encodeURIComponent` 保留 `A-Za-z0-9-_.!~*'()`，其余按 UTF-8 百分号编码。`sign` 请求头 = `_c`。
5. 章节列表页的分页在 HTML 里以 `page=N` 链接出现（`chapters.html` 里最大页号 19，约 920 章）。
6. 音频直链主机实测为 `mp3hs.audio3.top`；下载需要 `Referer: https://m.itingshu.net/`。
7. 站点对连续请求敏感：两次请求至少间隔 1.2s，403/521 时冷却 60s。
