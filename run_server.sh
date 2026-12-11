#!/bin/sh
# 启动（或复用）本地 Go 服务。由 QML 通过 shell.startDetached 调用。
# 注意：stdout/stderr 必须重定向到文件，不要接管道（宿主重启后管道会断，Go 写日志会 SIGPIPE 静默退出）。
set -u

DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd) || exit 1
cd "$DIR" || exit 1
mkdir -p run cache 2>/dev/null

PORT=8731

# 已有存活实例则直接返回（QML 侧调用前已探过 /health，这里兜底并发/重复拉起）
if [ -f run/server.pid ]; then
    PID=$(cat run/server.pid 2>/dev/null || true)
    if [ -n "${PID:-}" ] && kill -0 "$PID" 2>/dev/null; then
        exit 0
    fi
fi

# 日志超过 2MB 就滚动一份，避免设备上无限增长
if [ -f server.log ] && [ "$(wc -c < server.log 2>/dev/null || echo 0)" -gt 2097152 ]; then
    mv -f server.log server.log.1 2>/dev/null
fi

nohup ./server -port "$PORT" -data "$DIR" >> server.log 2>&1 &
echo $! > run/server.pid
exit 0
