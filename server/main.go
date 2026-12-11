// PenMods-Audiobook 本地服务（Go，零第三方依赖，linux/arm64 静态）。
// 只绑 127.0.0.1，所有响应 HTTP 200 + JSON 信封，契约见 docs/api-contract.md。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	port := flag.Int("port", 8731, "监听端口（只绑 127.0.0.1）")
	dataDir := flag.String("data", "", "数据根目录（设备上是插件目录；默认取可执行文件所在目录）")
	selftest := flag.Bool("selftest", false, "跑一次真实端到端自测（搜索→书籍→章节→取址→下载一章）后退出")
	kw := flag.String("kw", "蛇小钰", "selftest 使用的搜索关键词")
	flag.Parse()

	data := *dataDir
	if data == "" {
		data = defaultDataDir()
	}
	if err := os.MkdirAll(data, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "创建数据目录失败: %v\n", err)
		os.Exit(1)
	}

	log := openLogger(data)
	defer log.Close()

	if *selftest {
		os.Exit(runSelftest(data, *kw))
	}

	app, err := newApp(data, log, nil)
	if err != nil {
		log.Logf("初始化失败: %v", err)
		os.Exit(1)
	}
	app.warmupAsync()

	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Logf("监听 %s 失败: %v", addr, err)
		os.Exit(1)
	}
	srv := &http.Server{
		Handler:           app.handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Logf("server 启动: version=%s addr=%s data=%s pid=%d", version, addr, data, os.Getpid())

	idle := make(chan struct{})
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		close(idle)
	}()

	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Logf("服务异常退出: %v", err)
		os.Exit(1)
	}
	<-idle
	log.Logf("server 已退出")
}

// defaultDataDir 默认用可执行文件所在目录（设备上是插件目录）。
func defaultDataDir() string {
	exe, err := os.Executable()
	if err != nil {
		wd, werr := os.Getwd()
		if werr != nil {
			return "."
		}
		return wd
	}
	return filepath.Dir(exe)
}
