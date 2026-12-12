package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"
)

// version 是插件版本，/health 与 /api/settings 都会带上。
const version = "0.1.3"

// logger 追加写 <data>/server.log。
// 契约要求日志写文件、**不要**写 stdout 管道（宿主重启后管道断开会让 Go 因 SIGPIPE 静默退出）。
type logger struct {
	mu sync.Mutex
	f  *os.File
}

// openLogger 打开（或创建）日志文件；失败时退化成丢弃日志，不影响服务。
func openLogger(dataDir string) *logger {
	l := &logger{}
	path := filepath.Join(dataDir, "server.log")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return l
	}
	l.f = f
	return l
}

// Logf 写一行带时间戳的日志。
func (l *logger) Logf(format string, args ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return
	}
	msg := fmt.Sprintf(format, args...)
	line := time.Now().Format("2006-01-02 15:04:05.000") + " " + msg + "\n"
	_, _ = l.f.WriteString(line)
}

// Close 关闭日志文件。
func (l *logger) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
}

// LogStack 记录 panic 现场。
func (l *logger) LogStack(v any) {
	l.Logf("PANIC: %v\n%s", v, string(debug.Stack()))
}
