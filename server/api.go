package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"itingshu-server/cache"
	"itingshu-server/itingshu"
)

const (
	maxBodyBytes = 1 << 20
	coverMemCap  = 16 << 20
	coverMemMax  = 32
)

// siteClient 是 API 层依赖的站点能力（*itingshu.Client 实现；测试用假实现）。
type siteClient interface {
	Warmup(ctx context.Context) error
	Search(ctx context.Context, kw string) ([]itingshu.Book, error)
	Home(ctx context.Context) ([]itingshu.Book, error)
	Book(ctx context.Context, bookid string, page int) (itingshu.Book, []itingshu.Chapter, int, error)
	Audio(ctx context.Context, playURL string) (itingshu.Audio, error)
	FetchCover(ctx context.Context, raw string) ([]byte, string, error)
	DownloadAudio(ctx context.Context, audioURL string, w io.Writer, progress func(received, total int64)) (int64, error)
	SetInterval(d time.Duration)
	SiteStatus() string
}

type coverEntry struct {
	data        []byte
	contentType string
}

// App 是本地服务的全部状态。
type App struct {
	dataDir  string
	cache    *cache.Store
	client   siteClient
	log      *logger
	started  time.Time
	settings *settingsStore
	tasks    *taskTable

	coverMu    sync.Mutex
	covers     map[string]coverEntry
	coverOrder []string
	coverBytes int
}

// newApp 组装服务；client 为 nil 时创建真实客户端（测试可注入假实现）。
func newApp(dataDir string, log *logger, client siteClient) (*App, error) {
	cacheDir := dataDir + string(os.PathSeparator) + "cache"
	store, err := cache.Open(cacheDir)
	if err != nil {
		return nil, err
	}
	st := openSettings(dataDir)
	a := &App{
		dataDir:  dataDir,
		cache:    store,
		client:   client,
		log:      log,
		started:  time.Now(),
		settings: st,
		tasks:    newTaskTable(),
		covers:   make(map[string]coverEntry),
	}
	if a.client == nil {
		a.client = itingshu.NewClient(itingshu.Options{
			Interval: time.Duration(st.get().RequestIntervalMs) * time.Millisecond,
			Logf:     log.Logf,
		})
	}
	return a, nil
}

// warmupAsync 在后台预热 Cookie，不阻塞端口监听。
func (a *App) warmupAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if err := a.client.Warmup(ctx); err != nil {
			a.log.Logf("首页 cookie 预热失败: %v", err)
			return
		}
	}()
}

// ---------------------------------------------------------------- 路由 / 中间件

func (a *App) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", a.wrap(a.handleHealth))
	mux.HandleFunc("/api/home", a.wrap(a.handleHome))
	mux.HandleFunc("/api/search", a.wrap(a.handleSearch))
	mux.HandleFunc("/api/book", a.wrap(a.handleBook))
	mux.HandleFunc("/api/audio", a.wrap(a.handleAudio))
	mux.HandleFunc("/api/cache", a.wrap(a.handleCache))
	mux.HandleFunc("/api/cache/add", a.wrap(a.handleCacheAdd))
	mux.HandleFunc("/api/cache/task", a.wrap(a.handleCacheTask))
	mux.HandleFunc("/api/cache/delete", a.wrap(a.handleCacheDelete))
	mux.HandleFunc("/api/cover", a.wrap(a.handleCover))
	mux.HandleFunc("/api/settings", a.wrap(a.handleSettings))
	mux.HandleFunc("/", a.wrap(a.handleNotFound))
	return a.recoverer(mux)
}

// statusRecorder 记录响应码，供访问日志使用。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// wrap 记录每个请求（方法/路径/状态/耗时/来源）。
func (a *App) wrap(h func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		h(rec, r)
		a.log.Logf("%s %s?%s %d %s %s",
			r.Method, r.URL.Path, r.URL.RawQuery, rec.status, time.Since(start).Round(time.Millisecond), r.RemoteAddr)
	}
}

// recoverer 捕获 panic，保证任何情况下都返回 200 + JSON 信封。
func (a *App) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				a.log.LogStack(v)
				fail(w, "INTERNAL", "服务内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- JSON 信封

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(v)
}

func okJSON(w http.ResponseWriter, extra map[string]any) {
	m := map[string]any{"ok": true}
	for k, v := range extra {
		m[k] = v
	}
	writeJSON(w, m)
}

func fail(w http.ResponseWriter, code, msg string) {
	writeJSON(w, map[string]any{"ok": false, "code": code, "error": msg})
}

// failErr 把内部错误映射成契约错误码。
func failErr(w http.ResponseWriter, err error) {
	code, msg := errCodeMsg(err)
	fail(w, code, msg)
}

func errCodeMsg(err error) (string, string) {
	if err == nil {
		return "INTERNAL", "未知错误"
	}
	var ie *itingshu.Error
	if errors.As(err, &ie) {
		switch ie.Code {
		case "WAF", "NET", "PARSE", "NOTFOUND", "DISK", "BADARG", "RATE", "INTERNAL":
			return ie.Code, ie.Message
		}
		return "INTERNAL", ie.Message
	}
	switch {
	case errors.Is(err, itingshu.ErrParse):
		return "PARSE", "页面解析失败：站点结构可能已改版"
	case errors.Is(err, cache.ErrDisk):
		return "DISK", "磁盘剩余空间不足 200MB，已停止写入"
	case errors.Is(err, cache.ErrLimit):
		return "DISK", "缓存已达上限，请清理缓存或在设置里调大上限"
	case errors.Is(err, cache.ErrCorrupt):
		return "PARSE", "下载内容不是有效音频（缺少 ftyp 或 mvhd）"
	case errors.Is(err, cache.ErrTooSmall):
		return "PARSE", "下载内容过小，疑似错误页"
	case errors.Is(err, context.DeadlineExceeded):
		return "NET", "请求超时"
	case errors.Is(err, context.Canceled):
		return "NET", "请求已取消"
	}
	return "INTERNAL", err.Error()
}

// ---------------------------------------------------------------- 参数小工具

func requireGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		fail(w, "BADARG", "该接口只支持 GET")
		return false
	}
	return true
}

func requirePOST(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		fail(w, "BADARG", "该接口只支持 POST")
		return false
	}
	return true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func intQuery(r *http.Request, name string, def int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, errors.New(name + " 必须是数字")
	}
	return n, nil
}

// decodeBody 读 POST JSON，限制 1MB。
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil {
		fail(w, "BADARG", "读取请求体失败")
		return false
	}
	if len(body) > maxBodyBytes {
		fail(w, "BADARG", "请求体过大")
		return false
	}
	if err := json.Unmarshal(body, dst); err != nil {
		fail(w, "BADARG", "请求体不是合法 JSON")
		return false
	}
	return true
}

// ---------------------------------------------------------------- 处理器

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	okJSON(w, map[string]any{
		"version": version,
		"pid":     os.Getpid(),
		"uptime":  int(time.Since(a.started).Seconds()),
	})
}

func (a *App) handleHome(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	books, err := a.client.Home(ctx)
	if err != nil {
		failErr(w, err)
		return
	}
	okJSON(w, map[string]any{"books": books})
}

func (a *App) handleSearch(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	kw := strings.TrimSpace(r.URL.Query().Get("kw"))
	if kw == "" {
		fail(w, "BADARG", "kw 不能为空")
		return
	}
	if len([]rune(kw)) > 50 {
		fail(w, "BADARG", "kw 过长")
		return
	}
	page, err := intQuery(r, "page", 1)
	if err != nil || page < 1 {
		fail(w, "BADARG", "page 必须是 >=1 的整数")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	books, err := a.client.Search(ctx, kw)
	if err != nil {
		failErr(w, err)
		return
	}
	okJSON(w, map[string]any{"kw": kw, "page": page, "books": books})
}

func (a *App) handleBook(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if !isDigits(id) {
		fail(w, "BADARG", "id 必须是数字 bookid")
		return
	}
	page, err := intQuery(r, "page", 1)
	if err != nil || page < 1 {
		fail(w, "BADARG", "page 必须是 >=1 的整数")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	book, chapters, totalPages, err := a.client.Book(ctx, id, page)
	if err != nil {
		failErr(w, err)
		return
	}
	for i := range chapters {
		if it, ok := a.cache.Get(book.BookID, chapters[i].CID); ok {
			chapters[i].Cached = true
			chapters[i].SizeBytes = it.SizeBytes
			chapters[i].DurationMs = it.DurationMs
		}
	}
	okJSON(w, map[string]any{
		"book":       book,
		"chapters":   chapters,
		"page":       page,
		"totalPages": totalPages,
	})
}

func (a *App) handleAudio(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		fail(w, "BADARG", "url 不能为空")
		return
	}
	if _, _, ok := itingshu.NormalizePlayURL(raw); !ok {
		fail(w, "BADARG", "url 必须是 /play/… 或 itingshu.net 的播放页")
		return
	}
	// 取址可能包含一次 60s 冷却后的自动重试，超时给到 150s。
	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()
	audio, err := a.client.Audio(ctx, raw)
	if err != nil {
		failErr(w, err)
		return
	}
	// 已缓存的章节顺手带上大小/时长（不为此额外请求 CDN）；未缓存时为 0。
	var cachedBytes, cachedDurationMs int64
	cached := false
	if bookid, _, cid, ok := itingshu.ParsePlayPath(raw); ok {
		if it, hit := a.cache.Get(bookid, cid); hit {
			cached = true
			cachedBytes = it.SizeBytes
			cachedDurationMs = it.DurationMs
		}
	}
	okJSON(w, map[string]any{
		"audioUrl": audio.AudioURL,
		"name":     audio.Name,
		"next":     audio.Next,
		// 流式播放：audioUrl 可直接当媒体源（CDN 不需要 Referer）。
		// 注意该 CDN 不返回 Accept-Ranges（Range 请求返回整包），seek 精度不保证。
		"streamable": true,
		"bytes":      cachedBytes,
		"durationMs": cachedDurationMs,
		"cached":     cached,
	})
}

func (a *App) handleCache(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	st := a.settings.get()
	items := a.cache.List()
	if items == nil {
		items = []cache.Item{}
	}
	okJSON(w, map[string]any{
		"items":      items,
		"totalBytes": a.cache.TotalBytes(),
		"limitBytes": int64(st.CacheLimitMB) << 20,
		"freeBytes":  a.cache.FreeBytes(),
	})
}

type cacheAddRequest struct {
	BookID string `json:"bookid"`
	CID    string `json:"cid"`
	URL    string `json:"url"`
	// AudioURL 可选：调用方已解析好的音频直链（流式失败回退缓存时复用），
	// 非空时服务端直接下载它，不再调一次取址接口。
	AudioURL  string `json:"audioUrl"`
	BookTitle string `json:"bookTitle"`
	Title     string `json:"title"`
	Seq       int    `json:"seq"`
}

func (a *App) handleCacheAdd(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req cacheAddRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if !isDigits(req.BookID) || !isDigits(req.CID) {
		fail(w, "BADARG", "bookid/cid 必须是数字")
		return
	}
	if _, _, ok := itingshu.NormalizePlayURL(req.URL); !ok {
		fail(w, "BADARG", "url 必须是 /play/… 或 itingshu.net 的播放页")
		return
	}
	if req.AudioURL != "" {
		if u, err := url.Parse(req.AudioURL); err != nil || u.Host == "" ||
			(u.Scheme != "http" && u.Scheme != "https") {
			fail(w, "BADARG", "audioUrl 必须是 http(s) 链接")
			return
		}
	}
	if prev, ok := a.cache.Get(req.BookID, req.CID); ok {
		t := a.tasks.newTask()
		t.progress(prev.SizeBytes, prev.SizeBytes)
		t.finish("")
		okJSON(w, map[string]any{"taskId": t.id})
		return
	}
	t := a.tasks.newTask()
	go a.runCacheTask(t, req)
	okJSON(w, map[string]any{"taskId": t.id})
}

// runCacheTask 在后台完成“取址 → 下载 → 校验 → 落盘”。
// 请求里带了 audioUrl 时直接下载它（流式回退复用已取直链），不再调取址接口。
func (a *App) runCacheTask(t *task, req cacheAddRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	a.log.Logf("cache task %s 开始: book=%s cid=%s url=%s audioUrl=%t",
		t.id, req.BookID, req.CID, req.URL, req.AudioURL != "")

	audioURL := req.AudioURL
	if audioURL == "" {
		audio, err := a.client.Audio(ctx, req.URL)
		if err != nil {
			_, msg := errCodeMsg(err)
			t.finish(msg)
			a.log.Logf("cache task %s 取址失败: %v", t.id, err)
			return
		}
		audioURL = audio.AudioURL
	}
	st := a.settings.get()
	item, err := a.cache.Download(ctx, a.client, cache.DownloadRequest{
		BookID:     req.BookID,
		BookTitle:  req.BookTitle,
		CID:        req.CID,
		Title:      req.Title,
		Seq:        req.Seq,
		AudioURL:   audioURL,
		LimitBytes: int64(st.CacheLimitMB) << 20,
	}, t.progress)
	if err != nil {
		_, msg := errCodeMsg(err)
		t.finish(msg)
		a.log.Logf("cache task %s 下载失败: %v", t.id, err)
		return
	}
	t.progress(item.SizeBytes, item.SizeBytes)
	t.finish("")
	a.log.Logf("cache task %s 完成: %d 字节 / %d ms", t.id, item.SizeBytes, item.DurationMs)
}

func (a *App) handleCacheTask(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		fail(w, "BADARG", "id 不能为空")
		return
	}
	t, ok := a.tasks.get(id)
	if !ok {
		fail(w, "NOTFOUND", "任务不存在")
		return
	}
	okJSON(w, map[string]any{"task": t.snapshot()})
}

type cacheDeleteRequest struct {
	BookID string `json:"bookid"`
	CID    string `json:"cid"`
	All    bool   `json:"all"`
}

func (a *App) handleCacheDelete(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req cacheDeleteRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.All {
		n, err := a.cache.DeleteAll()
		if err != nil {
			failErr(w, err)
			return
		}
		a.log.Logf("清空缓存: 删除 %d 章", n)
		okJSON(w, map[string]any{"deleted": n})
		return
	}
	if !isDigits(req.BookID) {
		fail(w, "BADARG", "bookid 必须是数字")
		return
	}
	if req.CID != "" {
		if !isDigits(req.CID) {
			fail(w, "BADARG", "cid 必须是数字")
			return
		}
		n, err := a.cache.Delete(req.BookID, req.CID)
		if err != nil {
			failErr(w, err)
			return
		}
		okJSON(w, map[string]any{"deleted": n})
		return
	}
	n, err := a.cache.DeleteBook(req.BookID)
	if err != nil {
		failErr(w, err)
		return
	}
	okJSON(w, map[string]any{"deleted": n})
}

// handleCover 代理封面图：成功返回图片二进制，失败仍走 JSON 信封。
func (a *App) handleCover(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("u"))
	if raw == "" {
		fail(w, "BADARG", "u 不能为空")
		return
	}
	if entry, ok := a.coverLookup(raw); ok {
		writeCover(w, entry)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	data, ct, err := a.client.FetchCover(ctx, raw)
	if err != nil {
		failErr(w, err)
		return
	}
	entry := coverEntry{data: data, contentType: ct}
	a.coverStore(raw, entry)
	writeCover(w, entry)
}

func writeCover(w http.ResponseWriter, entry coverEntry) {
	w.Header().Set("Content-Type", entry.contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Content-Length", strconv.Itoa(len(entry.data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(entry.data)
}

func (a *App) coverLookup(u string) (coverEntry, bool) {
	a.coverMu.Lock()
	defer a.coverMu.Unlock()
	e, ok := a.covers[u]
	return e, ok
}

func (a *App) coverStore(u string, e coverEntry) {
	a.coverMu.Lock()
	defer a.coverMu.Unlock()
	if _, ok := a.covers[u]; ok {
		return
	}
	a.covers[u] = e
	a.coverOrder = append(a.coverOrder, u)
	a.coverBytes += len(e.data)
	// 简单的 FIFO 淘汰：条数或内存超限就丢最旧的。
	for len(a.coverOrder) > coverMemMax || a.coverBytes > coverMemCap {
		oldest := a.coverOrder[0]
		a.coverOrder = a.coverOrder[1:]
		if old, ok := a.covers[oldest]; ok {
			a.coverBytes -= len(old.data)
			delete(a.covers, oldest)
		}
	}
}

func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		st := a.settings.get()
		st.SiteStatus = a.client.SiteStatus()
		okJSON(w, map[string]any{"settings": st})
	case http.MethodPost:
		var patch settingsPatch
		if !decodeBody(w, r, &patch) {
			return
		}
		st, err := a.settings.apply(patch)
		if err != nil {
			fail(w, "BADARG", err.Error())
			return
		}
		a.client.SetInterval(time.Duration(st.RequestIntervalMs) * time.Millisecond)
		a.log.Logf("设置已更新: node=%d cacheLimitMB=%d intervalMs=%d preferCache=%t", st.Node, st.CacheLimitMB, st.RequestIntervalMs, st.PreferCache)
		st.SiteStatus = a.client.SiteStatus()
		okJSON(w, map[string]any{"settings": st})
	default:
		fail(w, "BADARG", "只支持 GET / POST")
	}
}

func (a *App) handleNotFound(w http.ResponseWriter, r *http.Request) {
	fail(w, "BADARG", "接口不存在: "+r.URL.Path)
}
