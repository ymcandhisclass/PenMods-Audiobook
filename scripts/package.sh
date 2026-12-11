#!/bin/sh
# 打包插件：产出 dist/com.iting.audiobook/ 与 dist/PenMods-Audiobook-v<version>.zip
#
#   scripts/package.sh                # 编译 + 自检 + 打包（CI / 发布都跑这个）
#   scripts/package.sh --skip-build   # 复用已有的 ./server（本地迭代时省时间）
#   scripts/package.sh --skip-verify  # 不做 ELF 自检（仅当没有 python 时）
#
# 包内只放运行期文件（严格 5 项 + qml 树）：
#   metadata.json  icon.png  qml/  server  run_server.sh
# 源码（server/、scripts/、docs/、.github/）一律不进包。
# zip 内顶层目录是 com.iting.audiobook/，解压到 /userdisk/PenMods/plugins/ 即可用。
#
# 依赖：sh、python（Windows 上是 python，Linux/macOS 上是 python3）。
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd) || {
    echo "error: 无法定位仓库根目录" >&2; exit 1;
}
cd "$ROOT"

SKIP_BUILD=0
SKIP_VERIFY=0
for arg in "$@"; do
    case "$arg" in
        --skip-build) SKIP_BUILD=1 ;;
        --skip-verify) SKIP_VERIFY=1 ;;
        -h|--help)
            sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'
            exit 0 ;;
        *) echo "error: 未知参数: $arg" >&2; exit 2 ;;
    esac
done

# MSYS/Git-Bash 的 bash 内建 `[ -d ]` / `[ -f ]` 偶尔假阴性（目录被占用时），
# 统一用 is_dir/is_file：内建失败再问外部 test。
is_dir() { [ -d "$1" ] && return 0; env test -d "$1" 2>/dev/null && return 0; return 1; }
is_file() { [ -f "$1" ] && return 0; env test -f "$1" 2>/dev/null && return 0; return 1; }

# 找一个可用的 python（Windows MSYS 上通常只有 python；Linux 上是 python3）
PY=""
for cand in python python3 py; do
    if command -v "$cand" >/dev/null 2>&1; then PY="$cand"; break; fi
done
[ -n "$PY" ] || { echo "error: 找不到 python（打包/取版本号/md5 都需要它）" >&2; exit 1; }

ID=$("$PY" -c 'import json,sys;print(json.load(open("metadata.json",encoding="utf-8"))["id"])')
VERSION=$("$PY" -c 'import json,sys;print(json.load(open("metadata.json",encoding="utf-8"))["version"])')
[ -n "$ID" ] || { echo "error: metadata.json 缺少 id" >&2; exit 1; }
[ -n "$VERSION" ] || { echo "error: metadata.json 缺少 version" >&2; exit 1; }

echo "plugin : $ID"
echo "version: $VERSION"

# 1) 图标（缺失就生成；有就沿用，避免每次打包改二进制）
if ! is_file icon.png; then
    echo "==> icon.png 不存在，生成：$PY scripts/make_icon.py"
    "$PY" scripts/make_icon.py
fi

# 交叉编译产物路径（仓库根的 server 是源码目录，不能同名，见 scripts/build.sh 注释）
BIN="build/server"

# 2) 编译 + 自检
if [ "$SKIP_BUILD" -eq 1 ]; then
    is_file "$BIN" || { echo "error: --skip-build 但 $BIN 不存在（先跑 scripts/build.sh）" >&2; exit 1; }
    echo "==> 复用已有 $BIN"
else
    echo "==> build"
    if [ "$SKIP_VERIFY" -eq 1 ]; then
        sh scripts/build.sh --no-verify || { echo "error: scripts/build.sh 失败" >&2; exit 1; }
    else
        sh scripts/build.sh || { echo "error: scripts/build.sh 失败" >&2; exit 1; }
    fi
fi

if [ "$SKIP_VERIFY" -eq 0 ]; then
    echo "==> verify"
    "$PY" scripts/verify_bin.py "$BIN" | sed 's/^/    /'
fi

# 3) 组装 dist/<id>/
DIST="$ROOT/dist"
STAGE="$DIST/$ID"
rm -rf "$STAGE"
mkdir -p "$STAGE"

for f in metadata.json icon.png run_server.sh; do
    is_file "$f" || { echo "error: 缺少运行期文件 $f" >&2; exit 1; }
    cp "$f" "$STAGE/$f"
done
is_file "$BIN" || { echo "error: 缺少服务端二进制 $BIN（先跑 scripts/build.sh）" >&2; exit 1; }
cp "$BIN" "$STAGE/server"

is_dir qml || { echo "error: 缺少 qml/ 目录（QML 源码由 UI 侧提供）" >&2; exit 1; }
cp -R qml "$STAGE/qml"

chmod 755 "$STAGE/server" "$STAGE/run_server.sh" 2>/dev/null || true

# 4) 打 zip：顶层目录 com.iting.audiobook/；可执行文件保留 0755 权限位
ZIP="$DIST/PenMods-Audiobook-v$VERSION.zip"
rm -f "$ZIP"
"$PY" - "$STAGE" "$ZIP" <<'PY'
import os
import sys
import time
import zipfile

stage, zip_path = sys.argv[1], sys.argv[2]
top = os.path.basename(stage.rstrip("/\\"))
exec_files = {"server", "run_server.sh"}

entries = []
for dirpath, dirnames, filenames in os.walk(stage):
    dirnames.sort()
    for name in sorted(filenames):
        full = os.path.join(dirpath, name)
        rel = os.path.relpath(full, stage).replace(os.sep, "/")
        entries.append((os.path.join(top, rel), full))

with zipfile.ZipFile(zip_path, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as zf:
    for arcname, full in entries:
        info = zipfile.ZipInfo(arcname, date_time=time.localtime(os.path.getmtime(full))[:6])
        info.compress_type = zipfile.ZIP_DEFLATED
        # 权限位：可执行文件 0755，其余 0644（Windows 上不影响解压，Linux 上有用）
        mode = 0o755 if os.path.basename(full) in exec_files else 0o644
        info.external_attr = (0o100000 | mode) << 16
        with open(full, "rb") as src:
            zf.writestr(info, src.read())

print(f"zip: {zip_path}")
print(f"  {len(entries)} 个条目，{os.path.getsize(zip_path)} 字节")
with zipfile.ZipFile(zip_path) as zf:
    bad = zf.testzip()
    if bad:
        raise SystemExit(f"error: zip 自检失败，损坏条目: {bad}")
    tops = sorted({n.split("/")[0] for n in zf.namelist()})
    print(f"  顶层目录: {', '.join(tops)}")
    if tops != [top]:
        raise SystemExit(f"error: zip 顶层目录不是唯一的 {top}/: {tops}")
    for n in zf.namelist():
        print(f"    {n}")
PY

# 5) 汇总
is_dir "$STAGE" || { echo "error: 暂存目录没有生成: $STAGE" >&2; exit 1; }
STAGE_SIZE=$(du -sk "$STAGE" 2>/dev/null | awk '{print $1}')
echo
echo "ok: $STAGE"
[ -n "${STAGE_SIZE:-}" ] && echo "    目录体积 ${STAGE_SIZE} KiB"
echo "    $ZIP"
echo
echo "部署：scripts/deploy.sh            # 推送 dist/$ID/ 到设备并重启宿主"
echo "      scripts/deploy.sh --no-restart"
