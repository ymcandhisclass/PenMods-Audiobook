package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"itingshu-server/cache"
	"itingshu-server/itingshu"
)

// fakeClient 是可编程的站点替身，让 API 层测试完全离线。
type fakeClient struct {
	mu sync.Mutex

	homeBooks   []itingshu.Book
	searchBooks []itingshu.Book
	searchErr   error
	book        itingshu.Book
	chapters    []itingshu.Chapter
	totalPages  int
	audio       itingshu.Audio
	cover       []byte
	coverType   string

	interval    time.Duration
	status      string
	panicHome   bool
	audioData   []byte
	coverCalls  int
	bookCalls   int
	searchCalls int
	audioCalls  int
	downloadURL string
}

func (f *fakeClient) Warmup(context.Context) error { return nil }

func (f *fakeClient) Search(_ context.Context, _ string) ([]itingshu.Book, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searchCalls++
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	return f.searchBooks, nil
}

func (f *fakeClient) Home(context.Context) ([]itingshu.Book, error) {
	if f.panicHome {
		panic("fake home panic")
	}
	return f.homeBooks, nil
}

func (f *fakeClient) Book(_ context.Context, _ string, _ int) (itingshu.Book, []itingshu.Chapter, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bookCalls++
	return f.book, f.chapters, f.totalPages, nil
}

func (f *fakeClient) Audio(_ context.Context, _ string) (itingshu.Audio, error) {
	f.mu.Lock()
	f.audioCalls++
	f.mu.Unlock()
	return f.audio, nil
}

func (f *fakeClient) FetchCover(context.Context, string) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.coverCalls++
	return f.cover, f.coverType, nil
}

func (f *fakeClient) DownloadAudio(_ context.Context, audioURL string, w io.Writer, progress func(int64, int64)) (int64, error) {
	f.mu.Lock()
	data := f.audioData
	f.downloadURL = audioURL
	f.mu.Unlock()
	n, err := w.Write(data)
	if progress != nil {
		progress(int64(n), int64(len(data)))
	}
	return int64(n), err
}

func (f *fakeClient) SetInterval(d time.Duration) {
	f.mu.Lock()
	f.interval = d
	f.mu.Unlock()
}

func (f *fakeClient) SiteStatus() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.status == "" {
		return "ok"
	}
	return f.status
}

// newTestApp 在临时目录里装配 App + httptest 服务。
func newTestApp(t *testing.T, fc *fakeClient) (*App, *httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	log := openLogger(dir)
	t.Cleanup(log.Close)
	app, err := newApp(dir, log, fc)
	if err != nil {
		t.Fatalf("newApp 失败: %v", err)
	}
	ts := httptest.NewServer(app.handler())
	t.Cleanup(ts.Close)
	return app, ts, dir
}

func doGet(t *testing.T, ts *httptest.Server, path string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatalf("GET %s 失败: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func doPostJSON(t *testing.T, ts *httptest.Server, path string, v any) (int, []byte) {
	t.Helper()
	data, _ := json.Marshal(v)
	resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("POST %s 失败: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func envelope(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("响应不是 JSON: %v (%s)", err, body)
	}
	return m
}

func TestHealthEnvelope(t *testing.T) {
	_, ts, _ := newTestApp(t, &fakeClient{})
	code, body := doGet(t, ts, "/health")
	if code != http.StatusOK {
		t.Fatalf("HTTP = %d, want 200", code)
	}
	m := envelope(t, body)
	if m["ok"] != true {
		t.Fatalf("ok != true: %v", m)
	}
	if m["version"] != version {
		t.Fatalf("version = %v", m["version"])
	}
	if _, hasPID := m["pid"]; !hasPID {
		t.Fatal("缺 pid")
	}
	if _, hasUp := m["uptime"]; !hasUp {
		t.Fatal("缺 uptime")
	}
}

func TestSearchAndBook(t *testing.T) {
	fc := &fakeClient{
		searchBooks: []itingshu.Book{{BookID: "31402", Title: "蛇小钰之天青破晓", Author: "奇喵君故事"}},
		book:        itingshu.Book{BookID: "31402", Title: "蛇小钰之天青破晓", Author: "奇喵君故事"},
		chapters: []itingshu.Chapter{
			{Seq: 1, CID: "204803", Title: "第1集", URL: "/play/31402_1_204803.html"},
		},
		totalPages: 19,
	}
	app, ts, _ := newTestApp(t, fc)

	code, body := doGet(t, ts, "/api/search?kw=%E8%9B%87%E5%B0%8F%E9%92%B0&page=1")
	if code != 200 {
		t.Fatalf("HTTP = %d", code)
	}
	m := envelope(t, body)
	if m["ok"] != true || m["kw"] != "蛇小钰" {
		t.Fatalf("search 响应异常: %v", m)
	}
	if books, _ := m["books"].([]any); len(books) != 1 {
		t.Fatalf("books = %v", m["books"])
	}

	// 预置一条缓存，/api/book 应该把 cached/size/duration 填进章节
	if err := app.cache.Add(cache.Item{
		BookID: "31402", CID: "204803", Path: filepath.Join(app.cache.Dir(), "31402", "204803.m4a"),
		SizeBytes: 1024, DurationMs: 275858,
	}); err != nil {
		t.Fatal(err)
	}
	code, body = doGet(t, ts, "/api/book?id=31402&page=1")
	if code != 200 {
		t.Fatalf("HTTP = %d", code)
	}
	m = envelope(t, body)
	if m["ok"] != true {
		t.Fatalf("book 响应异常: %v", m)
	}
	if m["page"].(float64) != 1 || m["totalPages"].(float64) != 19 {
		t.Fatalf("page/totalPages = %v/%v", m["page"], m["totalPages"])
	}
	chapters := m["chapters"].([]any)
	ch0 := chapters[0].(map[string]any)
	if ch0["cached"] != true {
		t.Fatalf("章节 cached 未填充: %v", ch0)
	}
	if ch0["sizeBytes"].(float64) != 1024 || ch0["durationMs"].(float64) != 275858 {
		t.Fatalf("章节缓存字段错误: %v", ch0)
	}
}

func TestBadArgsAreHTTP200WithEnvelope(t *testing.T) {
	_, ts, _ := newTestApp(t, &fakeClient{})
	cases := []struct{ path, code string }{
		{"/api/search", "BADARG"},
		{"/api/search?kw=", "BADARG"},
		{"/api/book", "BADARG"},
		{"/api/book?id=abc", "BADARG"},
		{"/api/book?id=31402&page=0", "BADARG"},
		{"/api/audio", "BADARG"},
		{"/api/audio?url=https%3A%2F%2Fevil.example.com%2Fplay%2F1_1_1.html", "BADARG"},
		{"/api/cache/task?id=t999", "NOTFOUND"},
		{"/api/cover", "BADARG"},
		{"/api/nope", "BADARG"},
	}
	for _, c := range cases {
		code, body := doGet(t, ts, c.path)
		if code != http.StatusOK {
			t.Fatalf("%s HTTP = %d, want 200", c.path, code)
		}
		m := envelope(t, body)
		if m["ok"] != false {
			t.Fatalf("%s 应该 ok:false: %v", c.path, m)
		}
		if m["code"] != c.code {
			t.Fatalf("%s code = %v, want %s", c.path, m["code"], c.code)
		}
		if m["error"] == "" || m["error"] == nil {
			t.Fatalf("%s 缺 error", c.path)
		}
	}
}

func TestPOSTEndpointsRejectGET(t *testing.T) {
	_, ts, _ := newTestApp(t, &fakeClient{})
	for _, path := range []string{"/api/cache/add", "/api/cache/delete"} {
		code, body := doGet(t, ts, path)
		if code != 200 {
			t.Fatalf("%s HTTP = %d", path, code)
		}
		if m := envelope(t, body); m["ok"] != false || m["code"] != "BADARG" {
			t.Fatalf("%s = %v", path, m)
		}
	}
}

func TestAudioEnvelope(t *testing.T) {
	fc := &fakeClient{audio: itingshu.Audio{
		AudioURL: "https://mp3hs.audio3.top/audios/x.m4a?sign=1_abc",
		Name:     "第1集",
		Next:     itingshu.Next{URL: "/play/31402_1_204804.html", CID: "204804"},
	}}
	_, ts, _ := newTestApp(t, fc)
	code, body := doGet(t, ts, "/api/audio?url=%2Fplay%2F31402_1_204803.html")
	if code != 200 {
		t.Fatalf("HTTP = %d", code)
	}
	m := envelope(t, body)
	if m["ok"] != true {
		t.Fatalf("audio 响应异常: %v", m)
	}
	if m["audioUrl"] != fc.audio.AudioURL || m["name"] != "第1集" {
		t.Fatalf("audio 字段错误: %v", m)
	}
	next := m["next"].(map[string]any)
	if next["url"] != "/play/31402_1_204804.html" || next["cid"] != "204804" {
		t.Fatalf("next = %v", next)
	}
	// 流式播放相关字段：audioUrl 可直接当媒体源；未缓存时 bytes/durationMs 为 0。
	if m["streamable"] != true {
		t.Fatalf("streamable = %v, want true", m["streamable"])
	}
	if m["bytes"].(float64) != 0 || m["durationMs"].(float64) != 0 || m["cached"] != false {
		t.Fatalf("未缓存时 bytes/durationMs/cached = %v/%v/%v", m["bytes"], m["durationMs"], m["cached"])
	}
}

// 已缓存的章节：/api/audio 应带上真实 bytes/durationMs 并标 cached=true（不额外请求 CDN）。
func TestAudioEnvelopeWithCachedChapter(t *testing.T) {
	fc := &fakeClient{audio: itingshu.Audio{
		AudioURL: "https://mp3hs.audio3.top/audios/x.m4a?sign=1_abc",
		Name:     "第1集",
		Next:     itingshu.Next{URL: "/play/31402_1_204804.html", CID: "204804"},
	}}
	app, ts, _ := newTestApp(t, fc)
	if err := app.cache.Add(cache.Item{
		BookID: "31402", CID: "204803",
		Path:      filepath.Join(app.cache.Dir(), "31402", "204803.m4a"),
		SizeBytes: 275858, DurationMs: 84103,
	}); err != nil {
		t.Fatal(err)
	}
	_, body := doGet(t, ts, "/api/audio?url=%2Fplay%2F31402_1_204803.html")
	m := envelope(t, body)
	if m["cached"] != true {
		t.Fatalf("cached = %v", m["cached"])
	}
	if m["bytes"].(float64) != 275858 || m["durationMs"].(float64) != 84103 {
		t.Fatalf("bytes/durationMs = %v/%v", m["bytes"], m["durationMs"])
	}
}

func TestCoverProxyAndMemoryCache(t *testing.T) {
	fc := &fakeClient{cover: []byte("\x89PNG\r\n\x1a\nfake"), coverType: "image/gif"}
	_, ts, _ := newTestApp(t, fc)
	urlPath := "/api/cover?u=https%3A%2F%2Fimage.itingshu.net%2Fcover%2Fyousheng%2Fx.gif"
	for i := 0; i < 2; i++ {
		resp, err := http.Get(ts.URL + urlPath)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("HTTP = %d", resp.StatusCode)
		}
		if resp.Header.Get("Content-Type") != "image/gif" {
			t.Fatalf("Content-Type = %q", resp.Header.Get("Content-Type"))
		}
		if !bytes.Equal(data, fc.cover) {
			t.Fatalf("封面字节不一致: %q", data)
		}
	}
	if fc.coverCalls != 1 {
		t.Fatalf("第二次封面应命中内存缓存，实际请求 %d 次", fc.coverCalls)
	}
}

func TestSettingsGetAndPost(t *testing.T) {
	_, ts, dir := newTestApp(t, &fakeClient{})
	_, body := doGet(t, ts, "/api/settings")
	m := envelope(t, body)
	st := m["settings"].(map[string]any)
	if st["node"].(float64) != 1 || st["cacheLimitMB"].(float64) != 1024 || st["requestIntervalMs"].(float64) != 1200 {
		t.Fatalf("默认设置错误: %v", st)
	}
	if st["preferCache"] != false {
		t.Fatalf("preferCache 默认应为 false: %v", st)
	}
	if st["version"] != version || st["siteStatus"] != "ok" {
		t.Fatalf("version/siteStatus = %v/%v", st["version"], st["siteStatus"])
	}

	code, body := doPostJSON(t, ts, "/api/settings", map[string]any{"node": 3, "cacheLimitMB": 512})
	if code != 200 {
		t.Fatalf("HTTP = %d", code)
	}
	m = envelope(t, body)
	if m["ok"] != true {
		t.Fatalf("settings POST 响应异常: %v", m)
	}
	st = m["settings"].(map[string]any)
	if st["node"].(float64) != 3 || st["cacheLimitMB"].(float64) != 512 || st["requestIntervalMs"].(float64) != 1200 {
		t.Fatalf("更新后设置错误: %v", st)
	}
	// 只改 preferCache 不影响其它字段
	_, body = doPostJSON(t, ts, "/api/settings", map[string]any{"preferCache": true})
	st = envelope(t, body)["settings"].(map[string]any)
	if st["preferCache"] != true || st["node"].(float64) != 3 || st["cacheLimitMB"].(float64) != 512 {
		t.Fatalf("preferCache 更新后设置错误: %v", st)
	}
	// 持久化到 <data>/data/settings.json
	raw, err := os.ReadFile(filepath.Join(dir, "data", "settings.json"))
	if err != nil {
		t.Fatalf("settings.json 未落盘: %v", err)
	}
	var saved settings
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Node != 3 || !saved.PreferCache {
		t.Fatalf("settings.json 内容错误: %s (%v)", raw, err)
	}

	// 非法值 → BADARG，且不改动
	_, body = doPostJSON(t, ts, "/api/settings", map[string]any{"node": 9})
	if m := envelope(t, body); m["ok"] != false || m["code"] != "BADARG" {
		t.Fatalf("非法 node 应该 BADARG: %v", m)
	}
}

func TestCacheListAndDelete(t *testing.T) {
	app, ts, _ := newTestApp(t, &fakeClient{})
	bookDir := filepath.Join(app.cache.Dir(), "31402")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, it := range []cache.Item{
		{BookID: "31402", BookTitle: "蛇小钰", CID: "204803", Title: "第1集", Seq: 1, SizeBytes: 100},
		{BookID: "31402", BookTitle: "蛇小钰", CID: "204804", Title: "第2集", Seq: 2, SizeBytes: 200},
	} {
		it.Path = filepath.Join(bookDir, it.CID+".m4a")
		if err := os.WriteFile(it.Path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := app.cache.Add(it); err != nil {
			t.Fatal(err)
		}
	}

	_, body := doGet(t, ts, "/api/cache")
	m := envelope(t, body)
	if m["ok"] != true {
		t.Fatalf("cache 响应异常: %v", m)
	}
	if items := m["items"].([]any); len(items) != 2 {
		t.Fatalf("items = %d", len(items))
	}
	if m["totalBytes"].(float64) != 300 {
		t.Fatalf("totalBytes = %v", m["totalBytes"])
	}
	if m["limitBytes"].(float64) != 1024*1024*1024 {
		t.Fatalf("limitBytes = %v", m["limitBytes"])
	}

	_, body = doPostJSON(t, ts, "/api/cache/delete", map[string]any{"bookid": "31402", "cid": "204803"})
	if m := envelope(t, body); m["deleted"].(float64) != 1 {
		t.Fatalf("单章删除 = %v", m)
	}
	_, body = doPostJSON(t, ts, "/api/cache/delete", map[string]any{"bookid": "31402"})
	if m := envelope(t, body); m["deleted"].(float64) != 1 {
		t.Fatalf("整册删除 = %v", m)
	}
	_, body = doPostJSON(t, ts, "/api/cache/delete", map[string]any{"all": true})
	if m := envelope(t, body); m["ok"] != true {
		t.Fatalf("全部删除 = %v", m)
	}
}

func TestCacheAddRunsTaskAsync(t *testing.T) {
	fc := &fakeClient{
		audio: itingshu.Audio{
			AudioURL: "https://mp3hs.audio3.top/audios/x.m4a?sign=1_abc",
			Name:     "第1集",
			Next:     itingshu.Next{URL: "/play/31402_1_204804.html", CID: "204804"},
		},
		audioData: makeTestM4A(275858, 20<<10),
	}
	app, ts, _ := newTestApp(t, fc)

	code, body := doPostJSON(t, ts, "/api/cache/add", map[string]any{
		"bookid": "31402", "cid": "204803", "url": "/play/31402_1_204803.html",
		"bookTitle": "蛇小钰之天青破晓", "title": "第1集", "seq": 1,
	})
	if code != 200 {
		t.Fatalf("HTTP = %d", code)
	}
	m := envelope(t, body)
	if m["ok"] != true {
		t.Fatalf("cache/add 响应异常: %v", m)
	}
	taskID := m["taskId"].(string)

	deadline := time.Now().Add(10 * time.Second)
	var task map[string]any
	for time.Now().Before(deadline) {
		_, body = doGet(t, ts, "/api/cache/task?id="+taskID)
		task = envelope(t, body)["task"].(map[string]any)
		if task["state"] != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if task["state"] != "done" {
		t.Fatalf("任务未完成: %v", task)
	}
	if task["received"].(float64) <= 10000 || task["total"].(float64) != task["received"].(float64) {
		t.Fatalf("任务进度异常: %v", task)
	}
	item, ok := app.cache.Get("31402", "204803")
	if !ok {
		t.Fatal("缓存索引里没有新章节")
	}
	if item.DurationMs != 275858 {
		t.Fatalf("durationMs = %d", item.DurationMs)
	}
	if _, err := os.Stat(item.Path); err != nil {
		t.Fatalf("缓存文件不存在: %v", err)
	}
	// 再提交同一章：直接返回 done 任务，不重复下载
	_, body = doPostJSON(t, ts, "/api/cache/add", map[string]any{
		"bookid": "31402", "cid": "204803", "url": "/play/31402_1_204803.html",
	})
	m = envelope(t, body)
	id2 := m["taskId"].(string)
	_, body = doGet(t, ts, "/api/cache/task?id="+id2)
	if st := envelope(t, body)["task"].(map[string]any)["state"]; st != "done" {
		t.Fatalf("已缓存章节应直接 done，实际 %v", st)
	}
}

// 流式失败回退缓存时，cache/add 带 audioUrl：直接下载该直链，不再调取址接口。
func TestCacheAddWithAudioURLSkipsResolve(t *testing.T) {
	direct := "https://mp3hs.audio3.top/audios/direct.m4a?sign=1_abc"
	fc := &fakeClient{
		audio:     itingshu.Audio{AudioURL: "https://mp3hs.audio3.top/audios/resolved.m4a"},
		audioData: makeTestM4A(275858, 20<<10),
	}
	_, ts, _ := newTestApp(t, fc)

	// 非法 audioUrl 直接 BADARG
	_, body := doPostJSON(t, ts, "/api/cache/add", map[string]any{
		"bookid": "31402", "cid": "204803", "url": "/play/31402_1_204803.html",
		"audioUrl": "file:///etc/passwd",
	})
	if m := envelope(t, body); m["ok"] == true || m["code"] != "BADARG" {
		t.Fatalf("非法 audioUrl 应返回 BADARG: %v", m)
	}

	_, body = doPostJSON(t, ts, "/api/cache/add", map[string]any{
		"bookid": "31402", "cid": "204803", "url": "/play/31402_1_204803.html",
		"audioUrl": direct, "bookTitle": "蛇小钰之天青破晓", "title": "第1集", "seq": 1,
	})
	m := envelope(t, body)
	if m["ok"] != true {
		t.Fatalf("cache/add 响应异常: %v", m)
	}
	taskID := m["taskId"].(string)

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, body = doGet(t, ts, "/api/cache/task?id="+taskID)
		if task := envelope(t, body)["task"].(map[string]any); task["state"] != "running" {
			if task["state"] != "done" {
				t.Fatalf("任务未完成: %v", task)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	fc.mu.Lock()
	calls, used := fc.audioCalls, fc.downloadURL
	fc.mu.Unlock()
	if calls != 0 {
		t.Fatalf("带 audioUrl 时不应再调取址接口，实际调用 %d 次", calls)
	}
	if used != direct {
		t.Fatalf("下载应使用传入的 audioUrl，实际 %q", used)
	}
}

// 普通 error（例如 itingshu.ErrParse）必须映射成契约里的 PARSE，而不是 INTERNAL。
func TestParseErrorMapsToPARSE(t *testing.T) {
	fc := &fakeClient{searchErr: itingshu.ErrParse}
	_, ts, _ := newTestApp(t, fc)
	code, body := doGet(t, ts, "/api/search?kw=huyisi")
	if code != http.StatusOK {
		t.Fatalf("HTTP = %d", code)
	}
	m := envelope(t, body)
	if m["ok"] != false || m["code"] != "PARSE" {
		t.Fatalf("ErrParse 应映射成 PARSE: %v", m)
	}
}

func TestPanicReturnsEnvelope(t *testing.T) {
	fc := &fakeClient{panicHome: true}
	_, ts, _ := newTestApp(t, fc)
	code, body := doGet(t, ts, "/api/home")
	if code != http.StatusOK {
		t.Fatalf("HTTP = %d, want 200（panic 也必须 200）", code)
	}
	m := envelope(t, body)
	if m["ok"] != false || m["code"] != "INTERNAL" {
		t.Fatalf("panic 响应异常: %v", m)
	}
}

func TestRequestLogWritten(t *testing.T) {
	_, ts, dir := newTestApp(t, &fakeClient{})
	doGet(t, ts, "/health")
	raw, err := os.ReadFile(filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatalf("server.log 未生成: %v", err)
	}
	if !bytes.Contains(raw, []byte("GET /health")) {
		t.Fatalf("server.log 里没有访问记录: %s", raw)
	}
}

// makeTestM4A 造一个带 ftyp + mvhd 的合法 m4a（和 cache 包测试同构）。
func makeTestM4A(durationMs uint32, totalSize int) []byte {
	box := func(typ string, body []byte) []byte {
		out := make([]byte, 8+len(body))
		binary.BigEndian.PutUint32(out[0:4], uint32(8+len(body)))
		copy(out[4:8], typ)
		copy(out[8:], body)
		return out
	}
	ftyp := box("ftyp", append([]byte("M4A \x00\x00\x00\x00mp42isommp42"), make([]byte, 8)...))
	body := make([]byte, 20)
	binary.BigEndian.PutUint32(body[12:16], 1000)
	binary.BigEndian.PutUint32(body[16:20], durationMs)
	mvhd := box("mvhd", body)
	moov := box("moov", mvhd)
	padding := totalSize - len(ftyp) - len(moov)
	if padding < 8 {
		padding = 8
	}
	return append(append(ftyp, box("free", make([]byte, padding-8))...), moov...)
}
