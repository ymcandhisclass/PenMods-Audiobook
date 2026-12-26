#!/bin/sh
# 把插件推到词典笔（三代 YDP03X）并重启宿主。
#
#   scripts/deploy.sh                      # 推送 dist/com.iting.audiobook/（没有就用仓库根），推完重启宿主
#   scripts/deploy.sh --no-restart         # 只推文件，不重启
#   scripts/deploy.sh --src .              # 显式指定要推的目录（默认优先 dist/com.iting.audiobook）
#   ADB="adb -s 1a2b3c" scripts/deploy.sh  # 指定设备（多设备时必须）
#
# 只推运行期文件：metadata.json、icon.png、qml/、server、run_server.sh。
# 顺序与纪律（踩过坑的地方）：
#   1. server 先推临时名再 mv —— 覆盖正在执行的二进制会 ETXTBSY / 旧映射错乱；
#   2. 推完必做 md5sum 校验 —— 某些路径 adb push 会「假成功」；
#   3. server 与 run_server.sh chmod 755 —— 否则 shell.startDetached 起不来；
#   4. 清 /.cache/NeteaseYoudao/YoudaoDictPen/qmlcache/* —— 不清等于 QML 改没生效；
#   5. 杀宿主用 /proc/<pid>/comm 精确匹配进程名，**不用 pkill/killall -f**
#      （采日志的 shell、adb 命令行里也可能出现 YoudaoDictPen，宽匹配会误杀别的进程）；
#   6. 两次重启之间等 pidof 稳定（约 10 秒），否则残留 .loading 会被宿主判成崩溃禁用插件。
#
# 设备不是 Android：`adb shell` 需要先 `adb shell auth <密码>`（未认证时所有命令都失败）。
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd) || {
    echo "error: 无法定位仓库根目录" >&2; exit 1;
}
cd "$ROOT"

ADB=${ADB:-adb}
NO_RESTART=0
SRC=""
while [ $# -gt 0 ]; do
    case "$1" in
        --no-restart) NO_RESTART=1 ;;
        --src)
            [ $# -ge 2 ] || { echo "error: --src 需要一个目录" >&2; exit 2; }
            SRC="$2"; shift ;;
        --src=*) SRC="${1#--src=}" ;;
        -h|--help)
            sed -n '2,25p' "$0" | sed 's/^# \{0,1\}//'
            exit 0 ;;
        *) echo "error: 未知参数: $1" >&2; exit 2 ;;
    esac
    shift
done

is_dir() { [ -d "$1" ] && return 0; env test -d "$1" 2>/dev/null && return 0; return 1; }
is_file() { [ -f "$1" ] && return 0; env test -f "$1" 2>/dev/null && return 0; return 1; }

for cand in python python3 py; do
    if command -v "$cand" >/dev/null 2>&1; then PY="$cand"; break; fi
done
[ -n "${PY:-}" ] || { echo "error: 找不到 python（md5 与 metadata 解析要用）" >&2; exit 1; }

# 默认推送打包产物；没有 dist 时退回仓库根（本地未打包也能推）
if [ -z "$SRC" ]; then
    if is_dir "dist/com.iting.audiobook"; then SRC="dist/com.iting.audiobook"; else SRC="."; fi
fi

# 服务端二进制位置：dist 里是 server；仓库根布局下是 build/server（仓库根的 server 是源码目录）
BIN=""
for cand in "$SRC/server" "build/server"; do
    if is_file "$cand"; then BIN="$cand"; break; fi
done
is_dir "$SRC" || { echo "error: 源目录不存在: $SRC" >&2; exit 1; }
is_file "$SRC/metadata.json" || { echo "error: $SRC/metadata.json 不存在（先跑 scripts/package.sh）" >&2; exit 1; }

ID=$("$PY" -c 'import json,sys;print(json.load(open(sys.argv[1],encoding="utf-8"))["id"])' "$SRC/metadata.json")
VERSION=$("$PY" -c 'import json,sys;print(json.load(open(sys.argv[1],encoding="utf-8")).get("version",""))' "$SRC/metadata.json")
[ -n "$ID" ] || { echo "error: metadata.json 缺少 id（宿主会静默忽略这个插件）" >&2; exit 1; }

DEST="/userdisk/PenMods/plugins/$ID"
QML_CACHE="/.cache/NeteaseYoudao/YoudaoDictPen/qmlcache"

echo "source : $SRC"
echo "plugin : $ID ($VERSION)"
echo "target : $DEST"
echo

# adb 一律加超时：没有设备/守护进程起不来时，裸 adb 会一直等，脚本就卡死了。
HAVE_TIMEOUT=0
command -v timeout >/dev/null 2>&1 && HAVE_TIMEOUT=1
adb_run() {
    # $ADB 可能带 "-s <serial>"，所以要故意不加引号做分词
    # stdin 必须重定向：循环里逐文件 push 时，adb 会吃掉 while read 的输入导致只推 1 个文件
    if [ "$HAVE_TIMEOUT" -eq 1 ]; then
        timeout 20 $ADB "$@" </dev/null
    else
        $ADB "$@" </dev/null
    fi
}

# ---------------------------------------------------------------- 0) adb 可用性
ADB_BIN=${ADB%% *}
command -v "$ADB_BIN" >/dev/null 2>&1 || {
    echo "error: 找不到 adb（PATH 里没有 '$ADB_BIN'）。" >&2
    echo "       装 platform-tools 并加入 PATH，或用 ADB=\"adb -s <serial>\" scripts/deploy.sh" >&2
    exit 1
}
if ! adb_run get-state >/dev/null 2>&1; then
    echo "error: adb 连不上设备（get-state 失败）。" >&2
    echo "       检查：USB 线 / \`$ADB devices\` 是否显示设备 / 是否被其它 adb 进程占用" >&2
    exit 1
fi
if ! adb_run shell id >/dev/null 2>&1; then
    echo "error: adb shell 不可用（设备未认证）。三代词典笔需要先认证：" >&2
    echo "       adb shell auth <密码>" >&2
    echo "       认证后重跑本脚本；未认证时后面的 push/md5/chmod 会全部失败。" >&2
    exit 1
fi

# ---------------------------------------------------------------- 1) 本地产物自检
if [ -n "$BIN" ]; then
    echo "==> 检查本地 server 是否为 aarch64 静态二进制"
    if ! "$PY" scripts/verify_bin.py "$BIN"; then
        echo "error: $BIN 不是可用的 aarch64 静态二进制，拒绝推送。" >&2
        echo "       （跑 scripts/build.sh 重新交叉编译；--host 的产物只能留在本机）" >&2
        exit 1
    fi
    echo
fi

# ---------------------------------------------------------------- 工具函数
local_md5() {
    "$PY" -c 'import hashlib,sys;print(hashlib.md5(open(sys.argv[1],"rb").read()).hexdigest())' "$1"
}

remote_md5() {
    # $1 = 设备上的绝对路径
    adb_run shell "md5sum '$1' 2>/dev/null" 2>/dev/null | awk '{print $1}' | tr -d '\r' | head -n1
}

FAILED=0

push_verify() {
    # $1 = 本地文件，$2 = 设备绝对路径（调用方确保父目录存在）
    local_file=$1
    remote_file=$2
    if ! adb_run push "$local_file" "$remote_file" >/dev/null 2>&1; then
        echo "  FAIL push: $remote_file" >&2
        FAILED=$((FAILED + 1))
        return 1
    fi
    lmd5=$(local_md5 "$local_file")
    rmd5=$(remote_md5 "$remote_file")
    if [ -z "$rmd5" ]; then
        echo "  FAIL md5: $remote_file（设备上读不到 md5，可能不是普通文件）" >&2
        FAILED=$((FAILED + 1))
        return 1
    fi
    if [ "$lmd5" != "$rmd5" ]; then
        echo "  FAIL md5: $remote_file  local=$lmd5 remote=$rmd5（adb push 假成功）" >&2
        FAILED=$((FAILED + 1))
        return 1
    fi
    echo "  ok  $(basename "$remote_file")  md5 ${lmd5}"
    return 0
}

adb_run shell "mkdir -p '$DEST' '$DEST/qml' '$DEST/run' '$DEST/cache'" >/dev/null 2>&1 || {
    echo "error: 无法在设备上创建 $DEST（/userdisk 未挂载或权限不足）" >&2
    exit 1
}

# ---------------------------------------------------------------- 2) 普通文件
echo "==> 推送运行期文件"
for f in metadata.json icon.png run_server.sh; do
    is_file "$SRC/$f" || { echo "  warn: 缺少 $f，跳过" >&2; continue; }
    push_verify "$SRC/$f" "$DEST/$f" || true
done

# ---------------------------------------------------------------- 3) QML 树（逐文件 + md5）
if is_dir "$SRC/qml"; then
    echo "==> 推送 qml/"
    LIST=$(mktemp 2>/dev/null || echo "/tmp/audiobook_qml_list.$$")
    # 换行分隔的清单；文件名里即使有空格也安全
    find "$SRC/qml" -type f | sed "s|^$SRC/||" > "$LIST"
    COUNT=0
    while IFS= read -r rel; do
        [ -n "$rel" ] || continue
        remote_dir=$(dirname "$rel")
        adb_run shell "mkdir -p '$DEST/$remote_dir'" >/dev/null 2>&1 || true
        push_verify "$SRC/$rel" "$DEST/$rel" >/dev/null 2>&1 || true
        COUNT=$((COUNT + 1))
    done < "$LIST"
    rm -f "$LIST"
    if [ "$FAILED" -eq 0 ]; then
        echo "  ok  qml/ 共 $COUNT 个文件，md5 全部一致"
    else
        echo "  FAIL qml/ 有 $FAILED 个文件不一致"
    fi
else
    echo "  warn: $SRC/qml 不存在，跳过 QML" >&2
fi

# ---------------------------------------------------------------- 4) server（tmp + rename）
if [ -f "$SRC/server" ]; then
    echo "==> 推送 server（tmp + rename）"
    # 先停掉插件自己的旧服务（只按 run/server.pid 且校验 cmdline，避免误杀）
    OLD_PID=$(adb_run shell "cat '$DEST/run/server.pid' 2>/dev/null" 2>/dev/null | tr -d '\r' | head -n1)
    if [ -n "${OLD_PID:-}" ]; then
        OLD_CMD=$(adb_run shell "tr '\0' ' ' < /proc/$OLD_PID/cmdline 2>/dev/null" 2>/dev/null | tr -d '\r')
        case "$OLD_CMD" in
            *"$DEST/server"*)
                adb_run shell "kill -9 '$OLD_PID' 2>/dev/null" >/dev/null 2>&1 || true
                echo "  stopped: 旧 server pid $OLD_PID" ;;
            *)
                echo "  skip: run/server.pid=$OLD_PID 的 cmdline 不匹配本插件，不杀" ;;
        esac
        adb_run shell "rm -f '$DEST/run/server.pid'" >/dev/null 2>&1 || true
    fi
    if push_verify "$BIN" "$DEST/server.tmp"; then
        adb_run shell "chmod 755 '$DEST/server.tmp' && mv -f '$DEST/server.tmp' '$DEST/server'" >/dev/null 2>&1 || {
            echo "  FAIL: mv server.tmp → server 失败" >&2; FAILED=$((FAILED + 1));
        }
        # rename 后再校验一次最终路径
        LMD5=$(local_md5 "$BIN")
        RMD5=$(remote_md5 "$DEST/server")
        [ "$LMD5" = "$RMD5" ] || { echo "  FAIL: 最终 $DEST/server md5 不一致" >&2; FAILED=$((FAILED + 1)); }
    fi
else
    echo "  warn: 没找到服务端二进制（$SRC/server 或 build/server），跳过（先跑 scripts/build.sh）" >&2
fi

# ---------------------------------------------------------------- 5) 权限
echo "==> chmod 755 server run_server.sh"
adb_run shell "chmod 755 '$DEST/server' '$DEST/run_server.sh' 2>/dev/null; ls -l '$DEST'" >/dev/null 2>&1 || true
adb_run shell "test -x '$DEST/server' && echo server-exec-ok; test -x '$DEST/run_server.sh' && echo launcher-exec-ok" \
    2>/dev/null | tr -d '\r' | sed 's/^/  /' || true

adb_run shell 'sync' >/dev/null 2>&1 || true

if [ "$FAILED" -ne 0 ]; then
    echo
    echo "error: 有 $FAILED 项校验失败，先修好再重启（否则可能起不来）" >&2
    exit 1
fi

# ---------------------------------------------------------------- 6) 清 QML 缓存
echo "==> 清 QML 缓存"
if adb_run shell "test -d '$QML_CACHE'" >/dev/null 2>&1; then
    adb_run shell "rm -rf '$QML_CACHE'/*" >/dev/null 2>&1 || true
    echo "  cleared: $QML_CACHE/*"
else
    echo "  skip: $QML_CACHE 不存在"
fi

# ---------------------------------------------------------------- 7) 重启宿主
# 精确取宿主 pid：只看 /proc/<pid>/comm（进程名），不看 cmdline。
# 不用 pkill -f / killall -f：宿主拉起的采日志 shell、adb 命令行里也可能带 YoudaoDictPen。
host_pids() {
    adb_run shell 'for p in /proc/[0-9]*; do [ -r "$p/comm" ] || continue; c=$(cat "$p/comm" 2>/dev/null); [ "$c" = "YoudaoDictPen" ] && basename "$p"; done' \
        2>/dev/null | tr -d '\r' | sed '/^$/d'
}

PIDS=$(host_pids || true)
if [ -z "$PIDS" ]; then
    echo "==> 宿主进程当前未运行（guardian 可能正在拉起），跳过 kill"
else
    echo "==> 宿主 pid（按 comm 精确匹配）: $(echo "$PIDS" | tr '\n' ' ')"
fi

if [ "$NO_RESTART" -eq 1 ]; then
    echo "--no-restart：不重启宿主。改动要生效需自己 kill 宿主（或重启设备）。"
    exit 0
fi

for pid in $PIDS; do
    echo "  kill -9 $pid"
    adb_run shell "kill -9 '$pid' 2>/dev/null" >/dev/null 2>&1 || true
done

echo
echo "restarted: guardian 会在 1~3 秒内拉起主进程。"
echo "           等 pidof YoudaoDictPen 稳定（约 10 秒）再做下一次重启/部署，"
echo "           否则残留 .loading 会被宿主当成崩溃而自动禁用插件。"
echo
echo "查加载日志（设备没有 logcat）："
echo "  adb_run shell 'L=\$(ls -t /userdata/applog/DictPen_*.log | head -1); grep -E \"Found plugin|init_plugin|Successfully loaded|Failed to load|Auto-disabling|not installed\" \"\$L\"'"
echo "查 QML 报错："
echo "  adb_run shell 'L=\$(ls -t /userdata/applog/DictPen_*.log | head -1); grep -E \"ReferenceError|TypeError|Unable to assign|Cannot read|is not a function|component error\" \"\$L\"'"
echo "查残留标记："
echo "  adb_run shell 'ls -a $DEST'          # 出现 .loading = 上次加载途中崩了；.disabled = 被禁用"
echo "截图（先 cp 到 /userdisk 再 pull，绕开 MSYS 的 /tmp 路径转换）："
echo "  adb_run shell 'rm -f /tmp/penmods_shot*; touch /tmp/penmods_shot; sleep 3; cp -f /tmp/penmods_shot-0.png /userdisk/shot.png'"
echo "  $ADB pull /userdisk/shot.png ./shot.png"
echo
echo "ok: 部署完成（$DEST）"
