# PenMods-Audiobook · 爱听书（三代词典笔听书插件）

[![build](https://github.com/ymcandhisclass/PenMods-Audiobook/actions/workflows/build.yml/badge.svg)](https://github.com/ymcandhisclass/PenMods-Audiobook/actions/workflows/build.yml)
[![release](https://img.shields.io/github/v/release/ymcandhisclass/PenMods-Audiobook)](https://github.com/ymcandhisclass/PenMods-Audiobook/releases)

给网易有道词典笔三代 **YDP03X（800×254）** 用的有声书插件：在笔上搜索、选集、播放并离线缓存「爱听书」的有声书。

- 形态：**纯 QML 插件 + 本地 Go 服务**，没有 `.so`，不依赖 zig / Qt 交叉工具链，也不需要 Hook 宿主。
- 界面：沿用 BiliPocket 的布局语言（顶部标题栏 + 页面栈 + 深色卡片列表），按 800×254 重新排版。
- 播放：**流式播放**（点章节直接播 CDN 直链，边听边缓冲；**每次播放只请求一次直链**）；流式失败直接回退到「下载到本地再播」（复用已取到的直链，不重复取址）；缓存变成手动按钮，随时可离线听。设置里可切换「先缓存后播」（未缓存章节直接先下载到本地再播放，不走流式）。
- 输入：搜索框用**宿主自带的全屏输入法页**（`YInputPage`，经 `YPagePopHelper` 容器加载），开发机无宿主时才回退自绘键盘。

> ⚠️ 仅供个人在自有设备上收听与本地缓存，请遵守 [itingshu.net](https://www.itingshu.net/) 的服务条款与著作权要求；本项目不提供下载导出、再分发或绕过付费/登录的功能。

---

## 功能

| 模块 | 说明 |
|---|---|
| 首页 | 站点「最近更新」有声书列表，封面/书名/演播/更新集数 |
| 搜索 | 输入关键词 → 结果列表（宿主原生输入法页；搜不到时显示空态，站点限流提示原样展示） |
| 书籍页 | 封面、书名、演播、简介、章节分页列表（每页 50 章，滚动加载） |
| 播放页 | 章节标题、进度条、播放/暂停、上一章/下一章、缓存本章/缓存本册；右上角标注「流式 / 已缓存」 |
| 缓存管理 | 按书分组、已缓存章节、单条删除、清空、占用与剩余空间 |
| 设置 | 缓存上限、请求间隔、**播放方式**（流式播放 / 先缓存后播，即 `preferCache`）、清空缓存、服务状态/日志、版本（「音源节点」为预留项：移动站取址接口不接受节点参数，暂时只做展示） |
| 下拉音乐卡 | 播放时接管宿主下拉快捷面板的音乐卡片（`mediaSession`） |

## 架构

```
┌─ 插件页 qml/Audiobook/ (800×254) ─┐      ┌─ server (Go, linux/arm64 静态) ─┐
│ main.qml 页面栈 + 服务引导/看门狗   │ XHR  │ 127.0.0.1:8731                  │
│ pages/*  Home/Search/Book/Player/  │─────►│ /api/* 搜索/书籍/章节/取址/缓存  │
│ Player.qml MediaPlayer + 扬声器    │◄─────│ cookie 预热 + 限速 + HTML 解析   │
└────────────────────────────────────┘      │ cache/<bookid>/<cid>.m4a        │
        ▲ shell.startDetached(run_server.sh)  └──────────────┬─────────────────┘
        └──────────────────────────────────────────────  itingshu.net / CDN
```

- 宿主每次打开插件都会**新建页面、返回即销毁**，所以播放器、任务轮询都放在 QML 单例（`Player.qml`）里，页面只管画面。
- 后端除 `utls`（伪装浏览器 TLS 指纹）与 `golang.org/x/net/http2` 外不引入其他依赖；单文件静态二进制，`CGO_ENABLED=0` 交叉编译。
- 前端接口契约见 [`docs/api-contract.md`](docs/api-contract.md)。

> 为什么需要 uTLS：itingshu.net 在 Cloudflare 后面，会按 TLS 指纹（JA3/JA4）把 Go 标准库客户端判成爬虫并返回 403 `Your request was blocked.`（同一 IP 用 OpenSSL/python 客户端则正常）。所以站内请求走「伪装 Chrome 指纹的 uTLS + HTTP/2」；音频 CDN 不需要伪装，仍用标准库下载。

## 目录

```
├── metadata.json            插件元数据（id=com.iting.audiobook）
├── icon.png                 插件图标
├── run_server.sh            启动器（QML 探测失败时拉起本地服务）
├── qml/Audiobook/           QML 模块：main.qml / Theme / Player / Api.js / components / pages
├── server/                  Go 服务源码（不随插件推送）
├── scripts/                 build / verify / package / deploy / preview / make_icon
├── docs/api-contract.md     前后端契约（唯一事实源）
└── .github/workflows/       CI：test + 构建 + Release
```

## 构建

```sh
# 交叉编译 aarch64 静态二进制（无需 zig / Qt 工具链）
sh scripts/build.sh                       # 产出 build/server（不污染源码目录）
python scripts/verify_bin.py build/server # AArch64 / 静态 / 无动态依赖 / 体积
sh scripts/package.sh                     # dist/com.iting.audiobook/ + dist/PenMods-Audiobook-v0.1.3.zip

# 本机调试用（Windows 可执行，供 selftest / 离屏预览）
sh scripts/build.sh --host                # build/server.exe
.venv/Scripts/python.exe scripts/preview.py   # 800×254 离屏渲染 6 张页面截图 → docs/preview-*.png
```

首次构建会拉取 Go 模块（`utls`、`golang.org/x/net`）；受限环境如遇 `error obtaining VCS status`，脚本已带 `-buildvcs=false`。

本地自测（真实联网，会访问 itingshu.net，注意站点有频率限制）：

```sh
cd server && go test ./...          # 解析/编码/缓存单测，离线可跑
./server -selftest -kw 蛇小钰       # 搜索→书籍→章节→取址→下载一章 的端到端报告
```

## 部署到词典笔

```sh
scripts/deploy.sh                   # 推送到 /userdisk/PenMods/plugins/com.iting.audiobook/
                                    # chmod、md5 校验、清 qmlcache、精确重启宿主
scripts/deploy.sh --no-restart      # 只推不重启
ADB="adb -s <serial>" scripts/deploy.sh
```

## 安装

**方式一：下载 Release zip**（推荐给只想用的同学）

1. 到 [Releases](https://github.com/ymcandhisclass/PenMods-Audiobook/releases) 下载 `PenMods-Audiobook-v0.1.3.zip`；
2. 解压出的顶层目录是 `com.iting.audiobook/`，整目录放到设备的 `/userdisk/PenMods/plugins/` 下
   （adb：`adb push com.iting.audiobook /userdisk/PenMods/plugins/`）；
3. 确认 `server` 与 `run_server.sh` 有执行权限：`adb shell "chmod 755 /userdisk/PenMods/plugins/com.iting.audiobook/server /userdisk/PenMods/plugins/com.iting.audiobook/run_server.sh"`；
4. 清 QML 缓存并重启宿主：`adb shell "rm -rf /.cache/NeteaseYoudao/YoudaoDictPen/qmlcache/*"`，然后重启设备或在插件列表里重新进入。

**方式二：本地构建后推送**

```sh
sh scripts/build.sh && sh scripts/package.sh        # 或直接
sh scripts/deploy.sh                                # adb 推送 + chmod + md5 校验 + 清 qmlcache + 精确重启宿主
```

设备侧路径：

| 用途 | 路径 |
|---|---|
| 插件目录 | `/userdisk/PenMods/plugins/com.iting.audiobook/` |
| 缓存 | `/userdisk/PenMods/plugins/com.iting.audiobook/cache/` |
| 服务日志 | `/userdisk/PenMods/plugins/com.iting.audiobook/server.log` |
| 宿主日志 | `/userdata/applog/DictPen_*.log` |
| 截图 | `adb shell touch /tmp/penmods_shot` |

> 缓存放在插件目录内 —— **卸载插件会连缓存一起删掉**，卸载前请先在「缓存管理」里确认。

## 截图（真机 800×254）

![真机首页](docs/device-plugin-home.png)

> 上方是词典笔上真实运行的界面：4 张卡片来自站点「最近更新」，封面走 `/api/cover` 代理。
> 更多页面（搜索/书籍/播放/缓存/设置）见 `docs/preview-*.png`（PyQt5 离屏渲染，同尺寸）。

## 验收清单

1. `go test ./...` 全绿；`server -selftest` 输出 `ok:true` 报告（音频主机、下载字节、mvhd 时长）。
2. `scripts/verify_bin.py build/server` 通过（aarch64、静态、无动态依赖）。
3. 离屏预览：`scripts/preview.py` 输出 800×254 页面截图，QML 无 error 级告警。
4. 真机：日志出现 `Found plugin` → 插件列表能打开 → 搜索"蛇小钰" → 进书 → 缓存 1 章 → 断网后缓存仍在。
5. 发声测试留给使用者本人：插件只在用户点播放时才给扬声器上电（`ubus ... {"action":"Open"}`）。

### 已完成的验收记录（2026-12-12）

| 项 | 结果 |
|---|---|
| 离线单测 | `go vet ./...` 干净；`go test ./... -count=1` 三个包全绿（36 条用例，含 `-race`） |
| 交叉编译 | `build/server` **8,519,842 B**，`verify_bin.py` PASS（AArch64 / 无 PT_INTERP / 无 DT_NEEDED / 已 strip） |
| 宿主自测 | `-selftest -kw 蛇小钰` → `ok:true`：搜索 2 条 → 书籍 31402 → 19 页 50 章 → readplay → 下载 275,858 B / 84.1s |
| 离屏渲染 | 6 页 800×254，`errors=0 warnings=0`（`docs/preview-*.png`） |
| **真机（词典笔）** | 宿主日志 `Found plugin: 爱听书 (ID: com.iting.audiobook, Enabled: true)`；设备上直接跑 `./server -selftest` → `ok:true`（275,858 B）；打开插件页面真实渲染出首页 4 本书与封面（见上图），`server.log` 记录 `/api/home`、`/api/cover`、`/api/cache`、`/api/settings`、`/health` 全部 200 |
| 发声 | **全程未做**：未点播放、未调用 `ubus … Open`，仅验证页面与下载链路 |

> 首次打开时站点可能因前序请求处于 60s 冷却而先返回 `403`，插件会显示提示并在冷却后自动重试——这是上游限流，不是插件故障。


## 已知限制与风险

| 项 | 说明 |
|---|---|
| 站点接口 | 上游是私有接口（移动站 `/api/key/readplay`），随时可能改版；解析层已隔离在 `server/itingshu/`，改版只需改一处 |
| 反爬 | 站点在 Cloudflare 后按 TLS 指纹拦 Go 标准库（403），站内请求因此走 uTLS 伪装 Chrome 指纹 + HTTP/2；默认请求间隔 1.2s，403/521 自动冷却 60s，不绕过登录/付费 |
| 登录态 | 不实现登录；播放历史等需要登录的功能不做 |
| 音频格式 | 章节是 m4a/AAC；若设备解码失败，可退化为「用系统播放器打开」（设置页开关） |
| 缓存目录 | 随插件目录，卸载即删；默认上限 1GB，可在设置页调整 |
| 二进制执行 | 依赖 `/userdisk` 允许执行（BiliPocket 的 Go 服务已在同目录验证过） |
| 付费/VIP 章节 | 部分章节的音频直链会返回 `403`（需要登录/VIP），后端会以 `code:"WAF"` 提示下载失败；免费章节实测可正常缓存（真机缓存 3.03MB / 1.79MB 两章成功） |
| 播放方式 | 默认「流式播放」；在设置页可切换为「先缓存后播」（`preferCache=true`）：未缓存章节跳过流式，直接下载到本地后播放；已缓存章节始终直接播本地。该开关持久化在 `settings.json`，切换立即生效（每次播放前读取一次设置） |
| 流式播放 | 音频 CDN **不支持 Range**（无 `Accept-Ranges`），所以进度条拖动定位可能不精确；**每次播放只解析一次直链**（不换链重试）：流式起播失败/超时直接回退「下载后播放」，回退时把本次取到的直链交给缓存下载复用，全程只请求一次取址接口。若取址本身失败则直接提示错误，再点一次会重新取址 |
| 站点限流 | 连续请求过多时站点会短时全站 403（60s 冷却），此时首页/取址可能先失败再自动重试成功 |

## License

MIT（代码本身）。站点内容版权归原权利人所有。
