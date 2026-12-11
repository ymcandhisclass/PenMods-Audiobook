#!/usr/bin/env python3
"""离屏渲染验收：在开发机上把插件页按 800×254 渲染成 PNG，并统计 QML 告警/错误。

设备是 800×254 的 Qt 5.15.2；页面又依赖宿主的几十个 context property，所以这里：

  1. 若有本机版服务（server.exe / server.host，`scripts/build.sh --host` 产物）就先起它，
     让页面里的 XHR 拿到真实数据（连不上就只用内置样例数据，不算失败）；
  2. 用 PyQt5 + QT_QPA_PLATFORM=offscreen 起 QQmlEngine，QQuickView 加载 QML；
  3. rootContext 注入 shell / mediaSession / fileManager / pluginManager / qmlGlobal / mod 等桩对象
     —— 宿主对象缺失时 QML 会报 ReferenceError/TypeError，整页废掉，所以必须先把名字占住；
     桩对象的方法/属性是**扫描 QML 源码**后动态生成的，页面用了什么就有什么；
  4. 切页面：main.qml 若暴露了调试钩子（previewSetPage/debugSetPage/...）就用它；
     没有就退化为逐页单独加载 qml/Audiobook/pages/XxxPage.qml（注入 Theme 模块路径 + 样例数据）；
  5. 每页 grabWindow() 存 docs/preview-<page>.png，用 qInstallMessageHandler 收集 QML 告警/错误，
     错误级别（Critical/Fatal）或页面加载失败 → 退出码 1。

依赖：只装项目内虚拟环境（已 gitignore），不动系统 Python：

    python -m venv .venv
    .venv/Scripts/pip install PyQt5        # Windows
    .venv/bin/pip install PyQt5            # Linux / macOS
    # 或者直接让脚本自己装：python scripts/preview.py --bootstrap

用法：
    python scripts/preview.py                    # 全部页面
    python scripts/preview.py --pages home,player
    python scripts/preview.py --no-server        # 不启动本机服务，只用样例数据
    python scripts/preview.py --bootstrap        # 缺 PyQt5 时自动建 .venv 并安装
    python scripts/preview.py --mode pages       # 强制逐页加载（不依赖 main.qml 的页面栈）

退出码：0 全部页面无错误；1 有 error 级 QML 消息/页面加载失败；2 用法/环境错误；3 缺 PyQt5。
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
QML_ROOT = os.path.join(ROOT, "qml")
MODULE_DIR = os.path.join(QML_ROOT, "Audiobook")
MAIN_QML = os.path.join(MODULE_DIR, "main.qml")
PAGES_DIR = os.path.join(MODULE_DIR, "pages")
DOCS_DIR = os.path.join(ROOT, "docs")

SCREEN_W, SCREEN_H = 800, 254
BASE_URL = "http://127.0.0.1:8731"

DEFAULT_PAGES = ["home", "search", "book", "player", "cache", "settings"]

# 宿主注入的 context property（页面里出现哪个就注入哪个；顺序无关）
STUB_NAMES = [
    "shell", "mediaSession", "fileManager", "pluginManager", "qmlGlobal", "mod",
    "settingManager", "batteryInfo", "screenManager", "volumeGuard", "wallpaperManager",
    "musicPlayer", "videoPlayer", "textReader", "imageViewer", "torch",
    "mediaPlayerManager", "YEnum",
]

# main.qml 可能暴露的“调试切页”钩子，按优先级排列
HOOK_CANDIDATES = [
    "previewSetPage", "setPreviewPage", "previewPage", "debugSetPage",
    "debugPage", "previewGoto", "previewShowPage", "_previewGoto",
    # 本项目的 main.qml：_loadPage(page, params, direction) 是页面栈内核，
    # go(page, params) 是带历史栈的公开入口；两个都按钩子处理。
    "_loadPage", "go",
]

# 输出名 → QML 页面类型名（main.qml 的页面栈里写的是 HomePage / SearchPage ...）
DEFAULT_PAGE_TYPES = {
    "home": "HomePage",
    "search": "SearchPage",
    "book": "BookPage",
    "player": "PlayerPage",
    "cache": "CachePage",
    "settings": "SettingsPage",
}

# 页面文件名 → 输出名（docs/preview-<name>.png）
PAGE_ALIASES = {
    "home": "home", "homepage": "home", "index": "home",
    "search": "search", "searchpage": "search",
    "book": "book", "bookpage": "book", "detail": "book", "detailpage": "book",
    "player": "player", "playerpage": "player", "play": "player",
    "cache": "cache", "cachepage": "cache", "download": "cache", "downloads": "cache",
    "settings": "settings", "settingpage": "settings", "setting": "settings",
}

# ---------------------------------------------------------------- 样例数据（契约见 docs/api-contract.md）
SAMPLE_BOOKS = [
    {"bookid": "31402", "title": "斗罗大陆", "author": "蛇小钰", "cover": "",
     "category": "玄幻小说", "episodes": "连载至第920集",
     "intro": "唐门外门弟子唐三，因偷学内门绝学而选择跳崖明志……", "url": "/youshengxiaoshuo/31402/"},
    {"bookid": "31877", "title": "夜里发生的怪事", "author": "刘家三少", "cover": "",
     "category": "悬疑故事", "episodes": "已完结（共120集）",
     "intro": "都市夜归人，听见了不该听见的声音。", "url": "/youshengxiaoshuo/31877/"},
    {"bookid": "30110", "title": "小猪佩奇睡前故事", "author": "儿童频道", "cover": "",
     "category": "儿童故事", "episodes": "连载至第480集",
     "intro": "适合 3–8 岁孩子的睡前故事合集。", "url": "/youshengxiaoshuo/30110/"},
]
SAMPLE_CHAPTERS = [
    {"seq": i + 1, "cid": str(204800 + i), "title": f"第{i + 1}集 初入诺丁学院",
     "url": f"/play/31402_{i + 1}_{204800 + i}.html",
     "cached": i < 2, "sizeBytes": (i < 2) * 1234567, "durationMs": (i < 2) * 1234000}
    for i in range(8)
]
SAMPLE_CACHE = [
    {"bookid": "31402", "bookTitle": "斗罗大陆", "cid": "204800", "title": "第1集 初入诺丁学院",
     "seq": 1, "sizeBytes": 1234567, "durationMs": 1234000, "mtimeMs": 1765000000000,
     "path": "/userdisk/PenMods/plugins/com.iting.audiobook/cache/31402/204800.m4a"},
    {"bookid": "31402", "bookTitle": "斗罗大陆", "cid": "204801", "title": "第2集 蓝银草",
     "seq": 2, "sizeBytes": 2345678, "durationMs": 2345000, "mtimeMs": 1765000100000,
     "path": "/userdisk/PenMods/plugins/com.iting.audiobook/cache/31402/204801.m4a"},
]
SAMPLE_SETTINGS = {"node": 1, "cacheLimitMB": 1024, "requestIntervalMs": 1200,
                   "version": "0.1.0", "siteStatus": "ok"}

# 未知属性名 → 注入的样例值（按名字猜，页面声明了才注入）
SAMPLE_PROPS = {
    "books": SAMPLE_BOOKS,
    "bookList": SAMPLE_BOOKS,
    "results": SAMPLE_BOOKS,
    "book": SAMPLE_BOOKS[0],
    "currentBook": SAMPLE_BOOKS[0],
    "chapters": SAMPLE_CHAPTERS,
    "chapterList": SAMPLE_CHAPTERS,
    "items": SAMPLE_CACHE,
    "cacheItems": SAMPLE_CACHE,
    "list": SAMPLE_CACHE,
    "settings": SAMPLE_SETTINGS,
    "keyword": "蛇小钰",
    "kw": "蛇小钰",
    "bookTitle": SAMPLE_BOOKS[0]["title"],
    "title": SAMPLE_BOOKS[0]["title"],
    "author": SAMPLE_BOOKS[0]["author"],
    "intro": SAMPLE_BOOKS[0]["intro"],
    "cover": "",
    "episodes": SAMPLE_BOOKS[0]["episodes"],
    "totalBytes": 3579145,
    "limitBytes": 1073741824,
    "freeBytes": 812345678,
    "page": 1,
    "totalPages": 19,
    "loading": False,
    "busy": False,
    "errorText": "",
    "progress": 0.42,
    "position": 30000,
    "duration": 1234000,
    "durationMs": 1234000,
    "playing": False,
    "currentIndex": 0,
    "playingIndex": 0,
    "node": 1,
    "baseUrl": BASE_URL,
    "pluginName": "爱听书",
    "pluginId": "com.iting.audiobook",
    "pluginDir": ROOT,
    "serverOk": True,
    "siteStatus": "ok",
}

ERROR_LEVELS = {2, 3}  # QtCriticalMsg, QtFatalMsg

# 离屏渲染环境自带的噪音（不是插件代码的问题），统计时单列，不算进“真实 warning”
NOISE_PATTERNS = (
    "QFontDatabase: Cannot find font directory",
    "QQml_colorProvider: no color provider has been set",
    "This plugin does not support propagateSizeHints",
    "qt.qpa.fonts",
)


def is_noise(msg: str) -> bool:
    return any(p in msg for p in NOISE_PATTERNS)


# ---------------------------------------------------------------- 小工具
def log(msg: str) -> None:
    print(msg, flush=True)


def venv_python() -> str:
    if os.name == "nt":
        return os.path.join(ROOT, ".venv", "Scripts", "python.exe")
    return os.path.join(ROOT, ".venv", "bin", "python")


def pyqt_available() -> bool:
    try:
        import PyQt5  # noqa: F401
        return True
    except Exception:
        return False


def ensure_pyqt(bootstrap: bool) -> str | None:
    """确保当前解释器能 import PyQt5；需要时切到项目 .venv。返回 None 表示可用，
    否则返回给用户看的错误说明字符串。"""
    if pyqt_available():
        return None

    vpy = venv_python()
    if os.path.exists(vpy) and os.path.abspath(sys.executable) != os.path.abspath(vpy):
        # 用项目内虚拟环境重入（真正的 Qt 在那里）
        log(f"info: 切到项目虚拟环境解释器 {vpy}")
        sys.stdout.flush()
        os.execv(vpy, [vpy, os.path.abspath(__file__), *sys.argv[1:]])

    if bootstrap:
        log("info: --bootstrap：创建项目内 .venv 并安装 PyQt5（约 60MB，只装一次）")
        try:
            subprocess.check_call([sys.executable, "-m", "venv", os.path.join(ROOT, ".venv")])
            subprocess.check_call([venv_python(), "-m", "pip", "install", "--upgrade", "pip"])
            subprocess.check_call([venv_python(), "-m", "pip", "install", "PyQt5"])
        except (subprocess.CalledProcessError, OSError) as exc:
            return f"PyQt5 安装失败：{exc}"
        os.execv(venv_python(), [venv_python(), os.path.abspath(__file__), *sys.argv[1:]])

    off = "Scripts" if os.name == "nt" else "bin"
    return (
        "缺 PyQt5（只允许装在项目内虚拟环境，别动系统 Python）：\n"
        f"    python -m venv .venv\n"
        f"    .venv/{off}/pip install PyQt5\n"
        "或直接跑：python scripts/preview.py --bootstrap\n"
        "（.venv 已在 .gitignore；安装约 60MB）"
    )


def qml_sources() -> list[str]:
    out = []
    if not os.path.isdir(QML_ROOT):
        return out
    for dirpath, _dirnames, filenames in os.walk(QML_ROOT):
        for name in filenames:
            if name.endswith((".qml", ".js")):
                out.append(os.path.join(dirpath, name))
    return sorted(out)


def read_text(path: str) -> str:
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as fh:
            return fh.read()
    except OSError:
        return ""


def static_qml_checks() -> list[str]:
    """没有 PyQt5 时的退路：至少把明显会炸的写法/缺失文件报出来。"""
    problems: list[str] = []
    if not os.path.isdir(QML_ROOT):
        problems.append(f"缺少 QML 目录：{QML_ROOT}（UI 侧还没产出）")
        return problems
    files = qml_sources()
    if not files:
        problems.append(f"{QML_ROOT} 下没有 .qml/.js 文件")
        return problems
    forbidden = [
        (r"import\s+QtQuick\.Controls", "三代宿主没有 QtQuick.Controls，导入即整页失效"),
        (r"property\s+qint64\s+\w+", "QML 不支持 property qint64"),
        (r"Rectangle\s*\{[^}]*\bpadding\s*:", "Rectangle 没有 padding（那是 Controls 的属性）"),
    ]
    for path in files:
        text = read_text(path)
        rel = os.path.relpath(path, ROOT)
        for pattern, why in forbidden:
            for m in re.finditer(pattern, text):
                line = text[:m.start()].count("\n") + 1
                problems.append(f"{rel}:{line} 禁用写法 —— {why}")
        if text.count("{") != text.count("}"):
            problems.append(f"{rel} 花括号不配对（{text.count('{')} 个 '{{' vs {text.count('}')} 个 '}}'）")
        if text.strip() and not re.search(r"^\s*(import|pragma)\b", text, re.M):
            problems.append(f"{rel} 没有 import 语句（可能不是合法 QML 文件）")
    return problems


# ---------------------------------------------------------------- 桩对象
QVARIANT = None


def build_stub_factory():
    """返回 (make_stubs(methods, props) -> dict[str, QObject])。需要先 import PyQt5。"""
    from PyQt5.QtCore import QObject, QVariant, pyqtProperty, pyqtSlot

    def _make_class(name: str, methods: set[str], props: set[str]):
        def _slot_fn(member: str):
            def call(self, *args):
                self._calls.append((member,) + args)
                return ""
            call.__name__ = member
            return call

        ns = {"_stubName": name}

        def __init__(self, parent=None):
            QObject.__init__(self, parent)
            self._calls = []
            self._props = {}
        ns["__init__"] = __init__

        for member in sorted(methods):
            fn = _slot_fn(member)
            # 0 / 1 / 2 参数三种重载都登记，QML 传几个都接得住
            wrapped = pyqtSlot()(fn)
            wrapped = pyqtSlot(QVariant)(wrapped)
            wrapped = pyqtSlot(QVariant, QVariant)(wrapped)
            ns[member] = wrapped

        for member in sorted(props):
            def getter(self, _m=member):
                return self._props.get(_m, "")
            def setter(self, value, _m=member):
                self._props[_m] = value
            ns[f"get_{member}"] = getter
            ns[f"set_{member}"] = setter
            ns[member] = pyqtProperty(QVariant, getter, setter)

        return type(f"Stub_{name}", (QObject,), ns)

    def make_stubs(methods: dict[str, set[str]], props: dict[str, set[str]]) -> dict:
        out = {}
        for name in STUB_NAMES:
            cls = _make_class(name, methods.get(name, set()), props.get(name, set()))
            out[name] = cls()
        return out

    return make_stubs


def scan_stub_members(sources: list[str]) -> tuple[dict[str, set[str]], dict[str, set[str]]]:
    methods = {n: set() for n in STUB_NAMES}
    props = {n: set() for n in STUB_NAMES}
    for path in sources:
        text = read_text(path)
        for name in STUB_NAMES:
            pattern = re.compile(r"\b" + re.escape(name) + r"\s*\.\s*([A-Za-z_]\w*)")
            for m in pattern.finditer(text):
                member = m.group(1)
                tail = text[m.end():m.end() + 4]
                if re.match(r"\s*\(", tail):
                    methods[name].add(member)
                else:
                    props[name].add(member)
    return methods, props


# ---------------------------------------------------------------- 本机服务
def http_json(path: str, timeout: float = 1.2):
    try:
        with urllib.request.urlopen(BASE_URL + path, timeout=timeout) as resp:
            return json.loads(resp.read().decode("utf-8", "replace"))
    except Exception:
        return None


def server_health() -> bool:
    data = http_json("/health")
    return bool(data and data.get("ok"))


def preview_data_dir() -> str:
    """给本机服务挑一个**确实可写**的数据目录。

    坑：DSH / 受限沙箱的 %TEMP% 子目录有时连建目录都拒绝（server 会 exit=1），
    所以先探一下可写性，不行就退回仓库内 dist/.preview-data（dist/ 已 gitignore）。
    """
    candidates = [
        # 仓库内优先：DSH 沙箱下 %TEMP% 可能能 mkdir 但写不进文件（server 会 exit=1）
        os.path.join(ROOT, "dist", ".preview-data"),
        os.path.join(tempfile.gettempdir(), "audiobook-preview"),
        tempfile.gettempdir(),
    ]
    for base in candidates:
        try:
            os.makedirs(base, exist_ok=True)
            # 顺手清掉上一次运行留下的数据目录（best-effort，删不掉的忽略）
            try:
                for name in os.listdir(base):
                    if name.startswith("run-"):
                        shutil.rmtree(os.path.join(base, name), ignore_errors=True)
            except OSError:
                pass
            run_dir = os.path.join(base, f"run-{os.getpid()}-{int(time.time())}")
            os.makedirs(run_dir, exist_ok=True)
            probe = os.path.join(run_dir, ".probe")
            with open(probe, "wb") as fh:
                fh.write(b"ok")
            os.remove(probe)
            return run_dir
        except OSError:
            continue
    # 实在不行就把仓库根当数据目录（服务只写 server.log / cache/，已 gitignore）
    return ROOT


def start_host_server(wait: float = 12.0):
    """起本机版服务（仅 --host 产物）。返回 (proc, note)。proc 为 None 表示没起/不需要起。"""
    # scripts/build.sh --host 的产物在 build/ 下（仓库根的 server 是 Go 源码目录）
    names = ["server.exe", "server.host"] if os.name == "nt" else ["server.host", "server.exe"]
    exe = ""
    for base in (os.path.join(ROOT, "build"), ROOT):
        for name in names:
            cand = os.path.join(base, name)
            if os.path.isfile(cand):
                exe = cand
                break
        if exe:
            break
    if not exe:
        return None, ("没有本机版服务（build/server.exe），用样例数据渲染；"
                      "要真实数据先 scripts/build.sh --host")
    if server_health():
        return None, f"{BASE_URL} 已有服务在跑，直接复用"
    data_dir = preview_data_dir()
    log_path = os.path.join(data_dir, "server.out")
    log(f"info: 启动 {exe} -port 8731 -data {data_dir}")
    try:
        fh = open(log_path, "wb")
        proc = subprocess.Popen(
            [exe, "-port", "8731", "-data", data_dir],
            stdin=subprocess.DEVNULL, stdout=fh, stderr=subprocess.STDOUT,
        )
    except OSError as exc:
        return None, f"启动本机服务失败：{exc}；用样例数据渲染"

    def tail_log() -> str:
        try:
            fh.flush()
            with open(log_path, "r", encoding="utf-8", errors="replace") as rf:
                return "".join(rf.readlines()[-3:]).strip()
        except OSError:
            return ""

    deadline = time.time() + wait
    while time.time() < deadline:
        if server_health():
            return proc, "本机服务 /health ok"
        if proc.poll() is not None:
            # 本进程退出不一定是失败：端口 8731 可能已被别的实例占着，再给健康检查一点时间
            for _ in range(8):
                if server_health():
                    return None, "端口 8731 上已有服务实例，直接复用"
                time.sleep(0.25)
            detail = tail_log()
            return None, (f"本机服务启动后立刻退出（exit={proc.returncode}）"
                          + (f"：{detail}" if detail else "") + "；用样例数据渲染")
        time.sleep(0.25)
    proc.terminate()
    return None, f"本机服务 {wait:.0f}s 内没起来，用样例数据渲染"


# ---------------------------------------------------------------- QML 渲染
def page_types() -> dict[str, str]:
    """输出名 → QML 页面类型名（扫描 pages/ 得到，比写死映射可靠）。"""
    found: dict[str, str] = {}
    if not os.path.isdir(PAGES_DIR):
        return found
    for name in sorted(os.listdir(PAGES_DIR)):
        if name.endswith(".qml"):
            found[page_output_name(name[:-4])] = name[:-4]
    return found


def page_params(page: str, books: list) -> dict:
    """给需要参数的页面灌一份可渲染的 params（book 页需要 book，播放页需要章节）。"""
    book = books[0] if books else SAMPLE_BOOKS[0]
    if page in ("book", "detail"):
        return {"book": book}
    if page == "player":
        return {"book": book, "chapter": SAMPLE_CHAPTERS[0],
                "chapters": SAMPLE_CHAPTERS}
    if page == "search":
        return {"kw": "蛇小钰"}
    return {}


def invoke_page_hook(root, hook: str, page_type: str, params: dict) -> bool:
    """按钩子的真实签名切页。

    QML 里声明的函数在 metaobject 里是方法，参数个数固定（本项目 main.qml 的
    _loadPage 是 (page, params, direction) 三个 QVariant）。两个坑都踩过：
      1) 参数必须包成 QVariant 传（Q_ARG("QVariant", QVariant(v))），
         直接传 Python str/dict 匹配不上；
      2) QML 函数多返回 void → PyQt 的 invokeMethod 返回 None，
         不能拿返回值真假判断成功与否。
    metaobject 里找不到方法时，退回 QQmlExpression 在页面上下文里直接求值。
    """
    from PyQt5.QtCore import QMetaObject, Q_ARG, Qt, QVariant

    values = [page_type, params, 1]
    counts: list[int] = []
    meta = root.metaObject()
    try:
        for i in range(meta.methodCount()):
            method = meta.method(i)
            name = method.name()
            if isinstance(name, bytes):
                name = name.decode("utf-8", "replace")
            if name == hook:
                counts.append(method.parameterCount())
    except Exception:
        counts = []

    if counts:
        for n in sorted(set(counts)):
            argv = tuple(values[:n])
            args = [Q_ARG("QVariant", QVariant(v)) for v in argv]
            try:
                QMetaObject.invokeMethod(root, hook, Qt.DirectConnection, *args)
            except (TypeError, RuntimeError):
                continue
            except Exception:
                continue
            return True

    # 兜底：直接在 QML 上下文里求值（钩子不是 invokable 方法时也能切页）
    try:
        from PyQt5.QtQml import QQmlExpression
        js = "%s(%s, %s, 1)" % (hook, json.dumps(page_type, ensure_ascii=False),
                                json.dumps(params, ensure_ascii=False))
        expr = QQmlExpression(root.engine().rootContext(), root, js)
        expr.evaluate()
        return not expr.hasError()
    except Exception:
        return False


def setup_fonts(app) -> None:
    """离屏环境没有 fontconfig，Qt 默认找不到任何字体（中文全是方块 + 刷警告）。
    直接从系统字体目录挂一个中文字体给应用。"""
    from PyQt5.QtGui import QFont, QFontDatabase

    candidates = [
        r"C:\Windows\Fonts\msyh.ttc",      # 微软雅黑
        r"C:\Windows\Fonts\msyhbd.ttc",
        r"C:\Windows\Fonts\simsun.ttc",    # 宋体
        r"C:\Windows\Fonts\simhei.ttf",    # 黑体
        r"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
        r"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
        r"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    ]
    for path in candidates:
        if not os.path.isfile(path):
            continue
        font_id = QFontDatabase.addApplicationFont(path)
        if font_id < 0:
            continue
        families = QFontDatabase.applicationFontFamilies(font_id)
        if not families:
            continue
        app.setFont(QFont(families[0], 12))
        log(f"info: 字体 {os.path.basename(path)} -> {families[0]}")
        return
    log("warn: 没找到可用字体文件，中文可能显示为方块（不影响布局/告警判定）")


def setup_qt_plugin_paths() -> str:
    """给 PyQt5 指定 Qt 插件目录。

    不设这个，离屏渲染会直接 qFatal 崩掉：
        Could not find the Qt platform plugin "offscreen" in ""
    而且路径必须是 Windows 原生形式（D:/...），MSYS 的 /d/... Qt 不认。
    """
    try:
        import PyQt5
    except ImportError:
        return ""
    plugins = os.path.join(os.path.dirname(os.path.abspath(PyQt5.__file__)), "Qt5", "plugins")
    if not os.path.isdir(plugins):
        return ""
    os.environ.setdefault("QT_PLUGIN_PATH", plugins)
    os.environ.setdefault("QT_QPA_PLATFORM_PLUGIN_PATH", os.path.join(plugins, "platforms"))
    return plugins


def qt_qml_import_path() -> str:
    """PyQt5 自带的 Qt QML 模块目录（QtQuick / QtQml / ...）。

    QGuiApplication 从拷贝/非标准前缀启动时，engine 默认导入路径可能不含它，
    表现是 `Timer is not a type`（Timer 属于 QtQml 模块），所以显式加进去。
    """
    try:
        import PyQt5
    except ImportError:
        return ""
    path = os.path.join(os.path.dirname(os.path.abspath(PyQt5.__file__)), "Qt5", "qml")
    return path if os.path.isdir(path) else ""


def register_qml_import_paths(engine) -> None:
    """给 QQmlEngine 挂上 Qt 模块目录 + 插件自己的 qml/ 根目录。"""
    qml_dir = qt_qml_import_path()
    if qml_dir:
        os.environ.setdefault("QML2_IMPORT_PATH", qml_dir)
        engine.addImportPath(qml_dir)
    if os.path.isdir(QML_ROOT):
        engine.addImportPath(QML_ROOT)


def drive_page_action(engine, root, page: str) -> bool:
    """对需要用户操作才能出数据的页面，替用户点一下（目前只有搜索页）。

    SearchPage 默认不自动搜索（keyword 为空 → 空态）。这里设好关键词并调用它的
    doSearch(1)，让截图反映真实搜索结果，而不是样例数据。
    """
    if page != "search":
        return False
    from PyQt5.QtQml import QQmlExpression

    target = None
    for item in _walk_items(root):
        if _has_prop(item, "keyword") and _has_prop(item, "results"):
            target = item
            break
    if target is None:
        return False
    keyword = "蛇小钰"
    try:
        target.setProperty("keyword", keyword)
        # 注意：QQuickItem 没有 engine()（只有 QQuickView/QQuickWindow 有），
        # 所以 engine 从调用方传进来
        expr = QQmlExpression(engine.rootContext(), target, "doSearch(1)")
        expr.evaluate()
        log(f"info: 搜索页已用关键词「{keyword}」驱动真实搜索")
        return True
    except Exception as exc:
        log(f"warn: 驱动搜索页失败: {exc}")
        return False


def qml_message_handler_factory(store: list):
    from PyQt5.QtCore import QtMsgType, QMessageLogContext

    def handler(mode, ctx: QMessageLogContext, msg: str):
        try:
            kind = int(mode.value if hasattr(mode, "value") else mode)
        except Exception:
            kind = int(mode)
        store.append((kind, msg))
        if kind in ERROR_LEVELS:
            # fatal 会让进程 fail-fast（0xC0000409），不立即输出就什么都看不到
            label = "critical" if kind == 2 else "fatal"
            sys.stderr.write(f"[qml-{label}] {msg}\n")
            sys.stderr.flush()
    return handler


def pump(app, seconds: float = 0.15) -> None:
    deadline = time.time() + seconds
    while time.time() < deadline:
        app.processEvents()
        time.sleep(0.01)


def wait_ready(view, app, timeout: float = 8.0) -> bool:
    from PyQt5.QtQuick import QQuickView
    deadline = time.time() + timeout
    while time.time() < deadline:
        app.processEvents()
        status = view.status()
        if status == QQuickView.Error:
            return False
        if status == QQuickView.Ready:
            pump(app, 0.2)
            return True
        time.sleep(0.02)
    return False


def _walk_items(root):
    """广度遍历 QQuickItem 树（Loader 加载出来的页面也是子 item）。"""
    out = []
    stack = [root]
    while stack:
        item = stack.pop()
        out.append(item)
        try:
            stack.extend(item.childItems())
        except Exception:
            pass
    return out


def _has_prop(item, name: str) -> bool:
    try:
        return item.metaObject().indexOfProperty(name) >= 0
    except Exception:
        return False


def page_loading(root) -> bool:
    """页面上还有没有 loading=true 的 item（页面数据还没回来）。"""
    for item in _walk_items(root):
        if _has_prop(item, "loading"):
            try:
                if bool(item.property("loading")):
                    return True
            except Exception:
                pass
    return False


FIXTURE_VALUES = {
    "books": SAMPLE_BOOKS,
    "bookList": SAMPLE_BOOKS,
    "results": SAMPLE_BOOKS,
    "chapters": SAMPLE_CHAPTERS,
    "chapterList": SAMPLE_CHAPTERS,
    "items": SAMPLE_CACHE,
    "cacheItems": SAMPLE_CACHE,
    "settings": SAMPLE_SETTINGS,
    "book": SAMPLE_BOOKS[0],
    "currentBook": SAMPLE_BOOKS[0],
    "keyword": "蛇小钰",
    "kw": "蛇小钰",
}


def _to_py(value):
    """QML 的 property var 在 PyQt5 里常是 QJSValue，先转成 Python 值再判断。"""
    try:
        if hasattr(value, "toVariant"):
            return value.toVariant()
    except Exception:
        pass
    return value


# 「这一页已经有真实数据」的判据：这些属性任意一个非空，就不该再灌样例
DATA_PROPS = ("books", "results", "book", "currentBook", "chapters",
              "chapterList", "items", "cacheItems", "settings")


def _non_empty(value) -> bool:
    value = _to_py(value)
    if value is None:
        return False
    try:
        return len(value) > 0
    except TypeError:
        return True


def _item_has_data(item) -> bool:
    for name in DATA_PROPS:
        if not _has_prop(item, name):
            continue
        try:
            if _non_empty(item.property(name)):
                return True
        except Exception:
            continue
    return False


def apply_fixture(root) -> bool:
    """上游给不出数据时，给页面灌契约里的样例数据，让截图能看排版。

    关键：**页面已经有真实数据就整页跳过**（之前出现过 book 页明明是真数据、
    却因为某个空属性被灌样例而误标 fixture 的情况）。
    返回值 = 是否真的灌了样例数据（报告里 fixture=true 只在真灌时出现）。
    """
    touched = False
    for item in _walk_items(root):
        if _item_has_data(item):
            continue  # 已有真实数据：一个字段都不动
        for name, value in FIXTURE_VALUES.items():
            if not _has_prop(item, name):
                continue
            try:
                current = _to_py(item.property(name))
            except Exception:
                continue
            empty = current is None
            if not empty:
                try:
                    empty = len(current) == 0
                except TypeError:
                    empty = False
            if empty:
                try:
                    item.setProperty(name, value)
                    touched = True
                except Exception:
                    pass
        if _has_prop(item, "loading"):
            try:
                if bool(_to_py(item.property("loading"))):
                    item.setProperty("loading", False)
                    touched = True
            except Exception:
                pass
        for flag in ("loadingMore", "busy"):
            if _has_prop(item, flag):
                try:
                    if bool(_to_py(item.property(flag))):
                        item.setProperty(flag, False)
                        touched = True
                except Exception:
                    pass
        if _has_prop(item, "errorText"):
            try:
                if _to_py(item.property("errorText")):
                    item.setProperty("errorText", "")
                    touched = True
            except Exception:
                pass
    return touched


def apply_sample_props(root, extra: dict | None = None) -> None:
    """只给 QML 里真实声明过的属性灌样例值（不存在就当没这回事）。"""
    if root is None:
        return
    meta = root.metaObject()
    wanted = dict(SAMPLE_PROPS)
    if extra:
        wanted.update(extra)
    for name, value in wanted.items():
        try:
            if meta.indexOfProperty(name) >= 0:
                root.setProperty(name, value)
        except Exception:
            pass


def page_output_name(stem: str) -> str:
    key = stem.lower()
    if key.endswith("page"):
        key = key[: -len("page")]
    return PAGE_ALIASES.get(key, page_output_name_raw(stem))


def page_output_name_raw(stem: str) -> str:
    return re.sub(r"[^a-z0-9]+", "-", stem.lower()).strip("-") or "page"


def find_page_files() -> dict[str, str]:
    found: dict[str, str] = {}
    if not os.path.isdir(PAGES_DIR):
        return found
    for name in sorted(os.listdir(PAGES_DIR)):
        if not name.endswith(".qml"):
            continue
        stem = name[:-4]
        found[page_output_name(stem)] = os.path.join(PAGES_DIR, name)
    return found


def detect_hook(main_text: str) -> str | None:
    for name in HOOK_CANDIDATES:
        if re.search(r"\b" + re.escape(name) + r"\b", main_text):
            return name
    return None


def run_qt(args, note: str, proc) -> int:
    """真正的渲染流程。"""
    # 中文字体目录（离屏 QPA 没 fontconfig 时靠这个 + addApplicationFont 兜底）
    for fonts_dir in (r"C:\Windows\Fonts", "/usr/share/fonts"):
        if os.path.isdir(fonts_dir):
            os.environ.setdefault("QT_QPA_FONTDIR", fonts_dir)
            break
    os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
    os.environ.setdefault("QT_QUICK_BACKEND", "software")
    os.environ.setdefault("QSG_RENDER_LOOP", "basic")
    # Qt 的日志走我们的 handler，所以这行要在 QGuiApplication 之前设
    os.environ.setdefault("QT_LOGGING_RULES", "qt.qpa.*=false")

    plugins = setup_qt_plugin_paths()
    if plugins:
        log(f"info: Qt 插件目录 {plugins}")

    from PyQt5.QtCore import QUrl, QCoreApplication, qInstallMessageHandler
    from PyQt5.QtGui import QGuiApplication
    from PyQt5.QtQuick import QQuickView
    from PyQt5.QtCore import QMetaObject, Q_ARG, Qt

    messages: list = []
    qInstallMessageHandler(qml_message_handler_factory(messages))

    app = QGuiApplication.instance() or QGuiApplication(sys.argv[:1])
    setup_fonts(app)
    make_stubs = build_stub_factory()

    if not os.path.isdir(QML_ROOT):
        log(f"error: 缺少 QML 目录 {QML_ROOT}（UI 侧还没产出）")
        return 2

    sources = qml_sources()
    methods, props = scan_stub_members(sources)
    stubs = make_stubs(methods, props)

    # 真实数据（服务起得来就用；起不来用样例）
    books = SAMPLE_BOOKS
    if proc is not None:
        home = http_json("/api/home", timeout=3.0)
        if home and home.get("ok") and home.get("books"):
            books = home["books"]
            log(f"info: 从本机服务取到 {len(books)} 本书（真实数据）")
    extra = {"books": books, "bookList": books, "results": books,
             "book": books[0] if books else SAMPLE_BOOKS[0],
             "currentBook": books[0] if books else SAMPLE_BOOKS[0]}

    main_text = read_text(MAIN_QML) if os.path.isfile(MAIN_QML) else ""
    hook = detect_hook(main_text) if main_text else None
    mode = args.mode
    if mode == "auto":
        mode = "main" if (hook and os.path.isfile(MAIN_QML)) else "pages"
    if mode == "main" and not hook:
        log("warn: main.qml 没有调试切页钩子，退化为逐页加载")
        mode = "pages"

    os.makedirs(DOCS_DIR, exist_ok=True)

    results: list[dict] = []

    def report_page(name: str, path: str, errors: list, warns: list, img_path: str | None,
                    load_failed: bool, extra_info: str = "") -> None:
        noise = [w for w in warns if is_noise(w)]
        warns = [w for w in warns if not is_noise(w)]
        results.append({
            "page": name,
            "source": os.path.relpath(path, ROOT),
            "screenshot": os.path.relpath(img_path, ROOT) if img_path else None,
            "ok": bool(img_path) and not load_failed and not errors,
            "loadFailed": load_failed,
            "errors": len(errors),
            "warnings": len(warns),
            "warningsNoise": len(noise),
            "messages": {"error": errors[:12], "warning": warns[:12]},
            "note": extra_info,
        })
        status = "FAIL" if (load_failed or errors or not img_path) else "ok  "
        line = f"  {status} {name:<10} errors={len(errors):<2} warnings={len(warns):<2} -> {os.path.relpath(img_path, ROOT) if img_path else '(无截图)'}"
        log(line)
        for msg in errors[:5]:
            log(f"         error: {msg}")
        for msg in warns[:3]:
            log(f"         warn : {msg}")

    if mode == "main":
        log(f"==> main.qml 模式（调试钩子: {hook}）")
        view = QQuickView()
        view.setResizeMode(QQuickView.SizeRootObjectToView)
        view.resize(SCREEN_W, SCREEN_H)
        ctx = view.rootContext()
        for name, obj in stubs.items():
            ctx.setContextProperty(name, obj)
        for k in ("pluginName", "pluginId", "pluginDir", "baseUrl"):
            ctx.setContextProperty(k, SAMPLE_PROPS[k])
        register_qml_import_paths(view.engine())
        messages.clear()
        view.setSource(QUrl.fromLocalFile(MAIN_QML))
        view.show()
        ok = wait_ready(view, app)
        root = view.rootObject()
        if not ok or root is None:
            errs = [m for kind, m in messages if kind in ERROR_LEVELS]
            report_page("main", MAIN_QML, errs, [m for k, m in messages if k == 1], None, True,
                        "main.qml 加载失败")
            return finish(results, messages)

        types = page_types()
        pages = args.pages or DEFAULT_PAGES
        for page in pages:
            page_type = types.get(page) or DEFAULT_PAGE_TYPES.get(page)
            if not page_type:
                log(f"  skip {page}: pages/ 里没有对应页面文件")
                continue
            messages.clear()
            params = page_params(page, books)
            called = invoke_page_hook(root, hook, page_type, params)
            pump(app, 0.7)  # 页面过渡 120ms + 本地 XHR 取数
            drive_page_action(view.engine(), root, page)
            deadline = time.time() + args.page_wait
            while time.time() < deadline and page_loading(root):
                app.processEvents()
                time.sleep(0.02)
            fixture = False
            if not args.no_fixture:
                fixture = apply_fixture(root)
                if fixture:
                    pump(app, 0.35)
            img_path = os.path.join(DOCS_DIR, f"preview-{page}.png")
            saved = grab(view, app, img_path)
            errs = [m for k, m in messages if k in ERROR_LEVELS]
            warns = [m for k, m in messages if k == 1]
            current = None
            try:
                current = root.property("currentPage")
            except Exception:
                pass
            note = f"page={page_type}"
            if current:
                note += f", currentPage={current}"
            if fixture:
                note += ", fixture=样例数据（上游 WAF/超时，非真实内容）"
            if not called:
                note += f", 钩子 {hook} 调用失败"
                log(f"         hint: {hook} 调用失败（看上面的 QML 参数个数），可考虑 --mode pages")
            report_page(page, MAIN_QML, errs, warns, saved, not saved, note)
        view.close()
        return finish(results, messages)

    # ---- 逐页加载模式 ----
    page_files = find_page_files()
    if not page_files:
        log(f"error: {PAGES_DIR} 下没有页面文件（UI 侧还没产出？）")
        log("       也可以 --mode auto 让脚本等 main.qml 有钩子后再用 main 模式")
        return 2

    wanted = args.pages or [k for k in DEFAULT_PAGES if k in page_files]
    if not wanted:
        wanted = list(page_files.keys())
    missing = [p for p in wanted if p not in page_files]
    if missing:
        log(f"warn: 这些页面没有对应文件，跳过：{', '.join(missing)}")

    log(f"==> 逐页模式（{len(page_files)} 个页面文件：{', '.join(page_files)}）")
    for page in wanted:
        path = page_files.get(page)
        if not path:
            continue
        messages.clear()
        view = QQuickView()
        view.setResizeMode(QQuickView.SizeRootObjectToView)
        view.resize(SCREEN_W, SCREEN_H)
        ctx = view.rootContext()
        for name, obj in stubs.items():
            ctx.setContextProperty(name, obj)
        for k in ("pluginName", "pluginId", "pluginDir", "baseUrl"):
            ctx.setContextProperty(k, SAMPLE_PROPS[k])
        register_qml_import_paths(view.engine())
        view.setSource(QUrl.fromLocalFile(path))
        view.show()
        ok = wait_ready(view, app)
        root = view.rootObject()
        if ok and root is not None:
            apply_sample_props(root, extra)
            deadline = time.time() + args.page_wait
            while time.time() < deadline and page_loading(root):
                app.processEvents()
                time.sleep(0.02)
            if not args.no_fixture and apply_fixture(root):
                pump(app, 0.35)
        img_path = os.path.join(DOCS_DIR, f"preview-{page}.png")
        saved = grab(view, app, img_path)
        errs = [m for k, m in messages if k in ERROR_LEVELS]
        warns = [m for k, m in messages if k == 1]
        report_page(page, path, errs, warns, saved, not ok)
        view.close()
        del view
        pump(app, 0.05)

    return finish(results, messages)


def _grab_item(view, app, timeout: float = 8.0):
    """QQuickItem.grabToImage()：离屏环境下唯一可靠抓图方式。

    为什么不直接 view.grabWindow()：QT_QPA_PLATFORM=offscreen + software 渲染后端时
    窗口没有 backing store，grabWindow() 返回空 QImage（实测 0×0），而 grabToImage()
    走的是 item 渲染路径，能稳定出 800×254。
    """
    root = view.rootObject()
    if root is None:
        return None
    try:
        result = root.grabToImage()
    except Exception as exc:  # pragma: no cover
        log(f"  grabToImage 调用失败: {exc}")
        return None
    if result is None:
        return None
    state = {"done": False, "image": None}

    def on_ready():
        try:
            state["image"] = result.image()
        except Exception:
            state["image"] = None
        state["done"] = True

    try:
        result.ready.connect(on_ready)
    except Exception:
        pass
    deadline = time.time() + timeout
    while not state["done"] and time.time() < deadline:
        app.processEvents()
        time.sleep(0.01)
    return state["image"]


def grab(view, app, img_path: str) -> str | None:
    """离屏抓图：show() 建窗口 → grabToImage()（失败再试 grabWindow()）。"""
    try:
        if not view.isVisible():
            view.show()
    except Exception:
        pass
    pump(app, 0.25)

    image = None
    for _ in range(2):
        image = _grab_item(view, app)
        if image is not None and not image.isNull():
            break
        pump(app, 0.2)
    if image is None or image.isNull():
        try:
            image = view.grabWindow()
        except Exception:
            image = None
    if image is None or image.isNull():
        log("  grabToImage/grabWindow 都返回空图（离屏后端不可用？确认 QT_QUICK_BACKEND=software）")
        return None
    image.save(img_path, "PNG")
    if not os.path.exists(img_path) or os.path.getsize(img_path) == 0:
        log(f"  截图没写出来: {img_path}")
        return None
    return img_path


def finish(results: list[dict], tail_messages: list) -> int:
    report = {
        "generatedAt": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "screen": f"{SCREEN_W}x{SCREEN_H}",
        "platform": os.environ.get("QT_QPA_PLATFORM", ""),
        "pages": results,
        "summary": {
            "pages": len(results),
            "failed": sum(1 for r in results if not r["ok"]),
            "errors": sum(r["errors"] for r in results),
            "warnings": sum(r["warnings"] for r in results),
        },
    }
    os.makedirs(DOCS_DIR, exist_ok=True)
    report_path = os.path.join(DOCS_DIR, "preview-report.json")
    with open(report_path, "w", encoding="utf-8") as fh:
        json.dump(report, fh, ensure_ascii=False, indent=2)
    log("")
    log(f"summary: {report['summary']['pages']} 页, "
        f"{report['summary']['failed']} 页失败, "
        f"{report['summary']['errors']} 条 error, "
        f"{report['summary']['warnings']} 条 warning")
    log(f"report : {os.path.relpath(report_path, ROOT)}")
    if report["summary"]["failed"] or report["summary"]["errors"]:
        log("FAIL: 有页面/QML 错误，把上面的 error 行和 preview-report.json 一起报给 Lead")
        return 1
    log("PASS: 所有页面离屏渲染无 error 级 QML 消息")
    return 0


def write_fallback_note(problems: list[str]) -> None:
    os.makedirs(DOCS_DIR, exist_ok=True)
    note = os.path.join(DOCS_DIR, "preview-NOT-RUN.md")
    lines = [
        "# 离屏预览未执行（缺 PyQt5）",
        "",
        "本机没有装 PyQt5，所以只做了 QML 静态检查，没有出截图。",
        "",
        "## 怎么补跑",
        "",
        "```sh",
        "python -m venv .venv",
        ".venv/Scripts/pip install PyQt5     # Windows",
        ".venv/bin/pip install PyQt5         # Linux / macOS",
        "python scripts/preview.py",
        "```",
        "",
        f"- 平台：{sys.platform}",
        f"- 时间：{time.strftime('%Y-%m-%d %H:%M:%S')}",
        "",
        "## 静态检查结果",
        "",
    ]
    lines += [f"- {p}" for p in problems] or ["- 未发现问题（但没有渲染，不能当作通过）"]
    lines.append("")
    with open(note, "w", encoding="utf-8") as fh:
        fh.write("\n".join(lines))


def main(argv: list[str] | None = None) -> int:
    global DOCS_DIR
    ap = argparse.ArgumentParser(
        description="800×254 离屏渲染插件页并统计 QML 告警/错误（PyQt5 装在项目内 .venv）",
    )
    ap.add_argument("--pages", help="逗号分隔的页面名（默认 home,search,book,player,cache,settings）")
    ap.add_argument("--mode", choices=("auto", "main", "pages"), default="auto",
                    help="auto=main.qml 有调试钩子就用它，否则逐页加载（默认）")
    ap.add_argument("--out-dir", default=DOCS_DIR, help="截图输出目录（默认 docs/）")
    ap.add_argument("--no-server", action="store_true", help="不启动本机版服务，只用样例数据")
    ap.add_argument("--page-wait", type=float, default=5.0,
                    help="每页等数据落定的最长时间（秒，默认 5；上游 WAF 慢时可调大）")
    ap.add_argument("--no-fixture", action="store_true",
                    help="不灌样例数据（默认在上游 403/超时导致页面空/loading 时灌，方便看排版）")
    ap.add_argument("--bootstrap", action="store_true", help="缺 PyQt5 时自动创建 .venv 并安装")
    args = ap.parse_args(argv)

    DOCS_DIR = os.path.abspath(args.out_dir)
    if args.pages:
        args.pages = [p.strip() for p in args.pages.split(",") if p.strip()]

    problem = ensure_pyqt(args.bootstrap)
    if problem:
        log("error: " + problem)
        problems = static_qml_checks()
        log("")
        log("==> 静态检查（fallback，无渲染）")
        if problems:
            for p in problems:
                log(f"  FAIL {p}")
        else:
            log("  ok   没有发现禁用写法/语法问题（注意：这不等于渲染通过）")
        write_fallback_note(problems)
        log(f"  note: {os.path.relpath(os.path.join(DOCS_DIR, 'preview-NOT-RUN.md'), ROOT)}")
        return 3

    proc = None
    note = "跳过本机服务（--no-server），用样例数据"
    if not args.no_server:
        proc, note = start_host_server()
    log(f"info: {note}")

    try:
        return run_qt(args, note, proc)
    finally:
        if proc is not None:
            try:
                proc.terminate()
                proc.wait(timeout=5)
            except Exception:
                try:
                    proc.kill()
                except Exception:
                    pass


if __name__ == "__main__":
    sys.exit(main())
