#!/bin/sh
# 编译本地 Go 服务。
#
#   scripts/build.sh              # 交叉编译 linux/arm64 静态二进制 → 仓库根 ./server（随插件分发）
#   scripts/build.sh --host       # 编译本机可执行（Windows 上是 server.exe）→ 供 selftest / 离屏预览
#   scripts/build.sh --no-verify  # 跳过产物自检（仅在根本没装 python 时用）
#
# 设备是 aarch64-linux-gnu（glibc 2.27）；Go 用 CGO_ENABLED=0 全静态，不依赖设备 glibc，
# 也不需要 zig / Qt 交叉工具链（本插件没有 .so）。产物用 scripts/verify_bin.py 自检。
#
# 输出路径（相对仓库根）：linux/arm64 → server；--host → server.exe。
set -eu

usage() {
    cat >&2 <<'EOF'
usage: scripts/build.sh [--host] [--no-verify] [-o <path>]

  --host        编译本机版本（Windows: server.exe；Linux/macOS: server.host），
                只用于本地 selftest 与 scripts/preview.py 离屏预览
  --no-verify   不对 linux/arm64 产物跑 scripts/verify_bin.py
  -o <path>     自定义输出路径（相对仓库根或绝对路径）
EOF
}

HOST=0
VERIFY=1
OUT=""
while [ $# -gt 0 ]; do
    case "$1" in
        --host) HOST=1 ;;
        --no-verify) VERIFY=0 ;;
        -o|--out)
            [ $# -ge 2 ] || { echo "error: $1 需要一个路径参数" >&2; usage; exit 2; }
            OUT="$2"; shift ;;
        -h|--help) usage; exit 0 ;;
        *) echo "error: 未知参数: $1" >&2; usage; exit 2 ;;
    esac
    shift
done

# ---------------------------------------------------------------------------
# 文件测试兜底：MSYS/Git-Bash 的 bash 内建 `[ -d ]` / `[ -f ]` 在某些情况下会假阴性
# （典型：目录正被其它进程占用时，内建 stat 失败，而外部 test/stat/python 都是对的）。
# 所以统一走 is_dir/is_file：内建不行再问一次外部 test，脚本就不会莫名报“找不到目录”。
is_dir() {
    [ -d "$1" ] && return 0
    env test -d "$1" 2>/dev/null && return 0
    return 1
}

is_file() {
    [ -f "$1" ] && return 0
    env test -f "$1" 2>/dev/null && return 0
    return 1
}

# 仓库根 = 本脚本所在目录的上一级（脚本可以放在任意 cwd 下调用）
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd) || {
    echo "error: 无法定位仓库根目录" >&2; exit 1;
}
cd "$ROOT"

is_dir server || {
    echo "error: 找不到 $ROOT/server （Go 服务源码目录）" >&2
    exit 1
}

GO=${GO:-go}
command -v "$GO" >/dev/null 2>&1 || {
    echo "error: 找不到 go（PATH 里没有 $GO）。装 Go 1.21+ 或设置 GO=/path/to/go" >&2
    exit 1
}

# Go 的构建缓存 / 模块缓存必须落在**可写目录**。
# 受限沙箱（比如 DSH）里 %LOCALAPPDATA%\go-build 不可写，go 会直接报
#   failed to initialize build cache ... Access is denied.
# 所以默认把 GOCACHE/GOPATH 指到仓库内（已在 .gitignore），CI 上也可以用环境变量覆盖。
# 注意：MSYS/Git-Bash 的 pwd 是 /d/... 形式，Go 只认 Windows 绝对路径（D:/...），
# 有 cygpath 就转一下（-m = 正斜杠混合路径，Go 认）。
if command -v cygpath >/dev/null 2>&1; then
    ROOT_NATIVE=$(cygpath -m "$ROOT")
else
    ROOT_NATIVE="$ROOT"
fi
export GOCACHE="${GOCACHE:-$ROOT_NATIVE/.gocache}"
export GOPATH="${GOPATH:-$ROOT_NATIVE/.gopath}"
mkdir -p "$GOCACHE" "$GOPATH" 2>/dev/null || true

# 找 python（Linux/macOS 一般只有 python3；Windows MSYS 一般只有 python）
PY=""
for cand in python3 python py; do
    if command -v "$cand" >/dev/null 2>&1; then PY="$cand"; break; fi
done

file_size() {
    # 跨平台取字节数（busybox / MSYS / GNU 都有 wc -c）
    wc -c < "$1" 2>/dev/null | tr -d ' \r' || echo 0
}

human() {
    # $1 = 字节数 → 人类可读
    python - "$1" <<'PY' 2>/dev/null || echo "$1 bytes"
import sys
n = int(sys.argv[1])
for unit in ("B", "KiB", "MiB", "GiB"):
    if n < 1024 or unit == "GiB":
        print(f"{n:.1f} {unit}" if unit != "B" else f"{n} B")
        break
    n /= 1024.0
PY
}

# 输出路径默认值：
#   --host   → build/server.exe（Windows）/ build/server.host（其它）：本机 selftest / preview 用
#   交叉编译 → build/server
#     为什么不是仓库根 ./server：仓库根的 server 是 **Go 源码目录**，`go build -o ../server`
#     会把它当输出目录，把按 module 名命名的二进制塞进 server/ 里（已踩过）。
#     插件包内那层文件名仍然是 server（打包时改名），设备侧路径契约不受影响。
#     -buildvcs=false：受限沙箱/git 权限异常时 go 会报
#       `error obtaining VCS status: exit status 128`，这个参数让构建完全不依赖 VCS 状态。
if [ -z "$OUT" ]; then
    if [ "$HOST" -eq 1 ]; then
        case "$(uname -s 2>/dev/null || echo unknown)" in
            MINGW*|MSYS*|CYGWIN*) OUT=build/server.exe ;;
            *) OUT=build/server.host ;;
        esac
    else
        OUT=build/server
    fi
fi
mkdir -p "$(dirname "$OUT")" 2>/dev/null || true

if [ "$HOST" -eq 1 ]; then
    echo "==> host build: go build -o $OUT ."
    ( cd server && CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false -ldflags="-s -w" -o "../$OUT" . )
    SIZE=$(file_size "$OUT")
    case "$SIZE" in ''|*[!0-9]*) SIZE=0 ;; esac
    [ "$SIZE" -gt 0 ] || { echo "error: 产物 $OUT 是空文件，编译失败" >&2; exit 1; }
    echo "ok: $ROOT/$OUT ($(human "$SIZE"))"
    echo "   本机跑：./$OUT -selftest -kw 蛇小钰   或   ./$OUT -port 8731 -data <目录>"
    exit 0
fi

echo "==> cross build: GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags=\"-s -w\" -o ../$OUT ."
( cd server && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 "$GO" build \
    -trimpath -buildvcs=false -ldflags="-s -w" -o "../$OUT" . )

SIZE=$(file_size "$OUT")
case "$SIZE" in ''|*[!0-9]*) SIZE=0 ;; esac
[ "$SIZE" -gt 0 ] || { echo "error: 产物 $OUT 是空文件，编译失败" >&2; exit 1; }
echo "ok: $ROOT/$OUT ($(human "$SIZE"))"

if [ "$VERIFY" -eq 1 ]; then
    command -v python >/dev/null 2>&1 || {
        echo "warn: 没有 python，跳过产物自检（script/verify_bin.py）" >&2
        exit 0
    }
    echo "==> verify: python scripts/verify_bin.py $OUT"
    python scripts/verify_bin.py "$OUT"
fi
