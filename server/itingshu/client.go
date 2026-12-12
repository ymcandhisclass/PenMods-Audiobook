package itingshu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"
)

// 站点响应码与冷却策略（实测结论：403/521 后必须停一会儿，否则整段 IP 被拦）。
const (
	cooldownDuration = 60 * time.Second
	maxHTMLBytes     = 4 << 20
	maxCoverBytes    = 6 << 20
)

const (
	desktopUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
	// 移动站按 UA 选择页面变体：Safari 系 UA 的播放页 _c 是五段下划线格式，
	// 也是 readplay 接受的那一套；Android/Desktop Chrome UA 拿到 32 位 hex salt，
	// readplay 会回显请求体而不是返回音频地址（2026-12-11 实测）。
	mobileUA = "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 " +
		"(KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
)

// Error 是带契约错误码的上游错误。
type Error struct {
	Code    string
	Message string
	Status  int
	Err     error
}

func (e *Error) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Code, e.Message, e.Status)
	}
	return e.Code + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.Err }

func newError(code, msg string) *Error { return &Error{Code: code, Message: msg} }

// IsCode 判断错误链里是否是某个契约错误码。
func IsCode(err error, code string) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Code == code
	}
	return false
}

// Options 是客户端配置。
type Options struct {
	Interval time.Duration // 全局最小请求间隔
	Logf     func(format string, args ...any)
}

// Client 是 itingshu 站点客户端：一个 CookieJar、两套 UA、全局限速与冷却。
type Client struct {
	web   *http.Client // 网页/接口：uTLS 伪装 Chrome 指纹 + h2（失败回退 h1）
	audio *http.Client // 音频 CDN：标准库 Transport（CDN 不在 Cloudflare 后面）
	jar   http.CookieJar

	mu        sync.Mutex
	interval  time.Duration
	last      time.Time
	coolUntil time.Time
	status    string // ok / waf
	lastPlay  []byte // 最近一次移动站播放页原文（诊断用，最多 4MB）

	logf func(string, ...any)
}

// LastPlayPage 返回最近一次取到的移动站播放页原文（诊断用）。
func (c *Client) LastPlayPage() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]byte, len(c.lastPlay))
	copy(out, c.lastPlay)
	return out
}

func (c *Client) setLastPlay(b []byte) {
	c.mu.Lock()
	c.lastPlay = append(c.lastPlay[:0], b...)
	c.mu.Unlock()
}

// NewClient 创建客户端；默认请求间隔 1200ms。
func NewClient(opts Options) *Client {
	jar, _ := cookiejar.New(nil)
	interval := opts.Interval
	if interval <= 0 {
		interval = 1200 * time.Millisecond
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	redirect := func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &Client{
		web: &http.Client{
			Transport:     newSiteRoundTripper(),
			Jar:           jar,
			Timeout:       40 * time.Second,
			CheckRedirect: redirect,
		},
		audio: &http.Client{
			Transport:     plainTransport(),
			Jar:           jar,
			CheckRedirect: redirect,
		},
		jar:      jar,
		interval: interval,
		status:   "ok",
		logf:     logf,
	}
}

// SetInterval 更新全局最小请求间隔（来自 /api/settings）。
func (c *Client) SetInterval(d time.Duration) {
	if d <= 0 {
		return
	}
	c.mu.Lock()
	c.interval = d
	c.mu.Unlock()
}

// SiteStatus 返回 ok / waf。
func (c *Client) SiteStatus() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func (c *Client) setStatus(s string) {
	c.mu.Lock()
	c.status = s
	c.mu.Unlock()
}

// wait 按全局最小间隔排队；冷却期内先等冷却结束。
func (c *Client) wait(ctx context.Context) error {
	for {
		c.mu.Lock()
		now := time.Now()
		if now.Before(c.coolUntil) {
			d := time.Until(c.coolUntil)
			c.mu.Unlock()
			if err := sleepCtx(ctx, d); err != nil {
				return err
			}
			continue
		}
		next := c.last.Add(c.interval)
		var d time.Duration
		if now.Before(next) {
			d = next.Sub(now)
			c.last = next
		} else {
			c.last = now
		}
		c.mu.Unlock()
		return sleepCtx(ctx, d)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// cooldown 进入 60s 冷却（403/521）。
func (c *Client) cooldown() {
	c.mu.Lock()
	c.coolUntil = time.Now().Add(cooldownDuration)
	c.status = "waf"
	c.mu.Unlock()
	c.logf("上游返回拦截，冷却 %s", cooldownDuration)
}

// get 发一次 GET（自动限速、重试 ≤2、403/521 冷却）。
// mobile 为 true 时用移动端 UA。
func (c *Client) get(ctx context.Context, rawURL string, mobile bool, referer string) ([]byte, error) {
	ua := desktopUA
	if mobile {
		ua = mobileUA
	}
	var lastErr error
	for attempt := 0; attempt <= 2; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, time.Duration(attempt)*1500*time.Millisecond); err != nil {
				return nil, err
			}
		}
		if err := c.wait(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, newError("BADARG", "无效的 URL: "+rawURL)
		}
		setCommonHeaders(req, ua)
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		resp, err := c.web.Do(req)
		if err != nil {
			lastErr = &Error{Code: "NET", Message: "请求站点失败: " + err.Error(), Err: err}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHTMLBytes))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusForbidden || resp.StatusCode == 521:
			c.cooldown()
			return nil, &Error{
				Code:    "WAF",
				Message: "站点校验拦截（" + fmt.Sprint(resp.StatusCode) + "），已冷却 60 秒后重试",
				Status:  resp.StatusCode,
			}
		case resp.StatusCode == http.StatusNotFound:
			return nil, &Error{Code: "NOTFOUND", Message: "页面不存在（404）: " + rawURL, Status: 404}
		case resp.StatusCode >= 500:
			lastErr = &Error{Code: "NET", Message: "站点错误（" + fmt.Sprint(resp.StatusCode) + "）", Status: resp.StatusCode}
			continue
		case resp.StatusCode != http.StatusOK:
			return nil, &Error{Code: "NET", Message: "站点返回异常状态: " + fmt.Sprint(resp.StatusCode), Status: resp.StatusCode}
		}
		if readErr != nil {
			lastErr = &Error{Code: "NET", Message: "读取站点响应失败: " + readErr.Error(), Err: readErr}
			continue
		}
		c.setStatus("ok")
		return body, nil
	}
	if lastErr == nil {
		lastErr = newError("NET", "请求站点失败")
	}
	return nil, lastErr
}

func setCommonHeaders(req *http.Request, ua string) {
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	// 浏览器会发的安全头，缺了容易被 WAF 判定成脚本客户端。
	req.Header.Set("Upgrade-Insecure-Requests", "1")
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-User", "?1")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")
	// 不手动设 Accept-Encoding：交给 Go 自己加 gzip 并透明解压。
}

// setXHRHeaders 模拟页内 fetch/XHR 的请求头。
// readplay 是 fetch 发出的 XHR，如果沿用页面导航头（Sec-Fetch-Dest: document 等），
// 站点 WAF 会把请求当异常并回显请求体而不是返回音频地址。
func setXHRHeaders(req *http.Request, ua, referer, origin string) {
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", referer)
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
}

// Warmup 预热 Cookie：先访问 www 首页（拿 visitor_id / server_session_*），
// 再访问移动站首页（m 站的 cookie 与 www 分开，取音频前最好先建立会话）。
// www 失败会返回错误；m 站失败只记录，不阻断（音频请求会自己重试）。
func (c *Client) Warmup(ctx context.Context) error {
	body, err := c.get(ctx, "https://www.itingshu.net/", false, "")
	if err != nil {
		return err
	}
	if len(body) < 512 {
		return newError("PARSE", "首页预热响应过短（疑似 WAF 壳页）")
	}
	names := c.cookieNames("www.itingshu.net")
	c.logf("cookie 预热完成（%d 个 cookie: %s）", len(names), strings.Join(names, ","))
	if _, err := c.get(ctx, "https://m.itingshu.net/", true, "https://www.itingshu.net/"); err != nil {
		c.logf("移动站预热失败（忽略）: %v", err)
	} else {
		c.logf("移动站 cookie 预热完成（%d 个）", len(c.cookieNames("m.itingshu.net")))
	}
	return nil
}

// cookieNames 列出某个域下已拿到的 cookie 名。
func (c *Client) cookieNames(host string) []string {
	u := &url.URL{Scheme: "https", Host: host, Path: "/"}
	cs := c.jar.Cookies(u)
	names := make([]string, 0, len(cs))
	for _, ck := range cs {
		names = append(names, ck.Name)
	}
	return names
}

// Search 搜索书籍（SSR HTML）。
func (c *Client) Search(ctx context.Context, kw string) ([]Book, error) {
	kw = strings.TrimSpace(kw)
	if kw == "" {
		return nil, newError("BADARG", "搜索关键词不能为空")
	}
	u := "https://www.itingshu.net/novelsearch/search/result.html?searchword=" + url.QueryEscape(kw)
	body, err := c.get(ctx, u, false, "https://www.itingshu.net/")
	if err != nil {
		return nil, err
	}
	// 无结果时站点返回的是“友情提示信息”页 → 空列表；
	// “搜索过于频繁/访问受限”提示页 → RATE / WAF（error 带页面提示文字）。
	return ParseSearchResponse(string(body))
}

// Home 抓首页的最近更新卡片。
func (c *Client) Home(ctx context.Context) ([]Book, error) {
	body, err := c.get(ctx, "https://www.itingshu.net/", false, "")
	if err != nil {
		return nil, err
	}
	books := ParseHomeBooks(string(body), 20)
	if err := HintError(string(body)); err != nil {
		return nil, err
	}
	if len(books) == 0 {
		return nil, ErrParse
	}
	return books, nil
}

// Book 抓书籍详情 + 指定页的章节列表。章节列表路径是会话相关的混淆串，
// 必须每次从详情页现解析，不能缓存。
func (c *Client) Book(ctx context.Context, bookid string, page int) (Book, []Chapter, int, error) {
	if !isDigits(bookid) {
		return Book{}, nil, 0, newError("BADARG", "bookid 必须是数字")
	}
	if page < 1 {
		page = 1
	}
	detailURL := "https://www.itingshu.net/youshengxiaoshuo/" + bookid + "/"
	body, err := c.get(ctx, detailURL, false, "")
	if err != nil {
		return Book{}, nil, 0, err
	}
	if herr := HintError(string(body)); herr != nil {
		return Book{}, nil, 0, herr
	}
	book, chaptersPath := ParseBookDetail(string(body), bookid)
	if book.Title == "" && chaptersPath == "" {
		return Book{}, nil, 0, ErrParse
	}
	if chaptersPath == "" {
		return book, nil, 1, nil
	}
	listURL := chaptersPath
	if strings.HasPrefix(listURL, "/") {
		listURL = "https://www.itingshu.net" + listURL
	}
	if strings.Contains(listURL, "?") {
		listURL += fmt.Sprintf("&page=%d&sort=asc", page)
	} else {
		listURL += fmt.Sprintf("?page=%d&sort=asc", page)
	}
	listBody, err := c.get(ctx, listURL, false, detailURL)
	if err != nil {
		return Book{}, nil, 0, err
	}
	if herr := HintError(string(listBody)); herr != nil {
		return Book{}, nil, 0, herr
	}
	chapters, totalPages := ParseChaptersPage(string(listBody), page)
	if len(chapters) == 0 {
		if page == 1 {
			return book, nil, 1, nil
		}
		return Book{}, nil, 0, ErrParse
	}
	return book, chapters, totalPages, nil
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

// NormalizePlayURL 只接受 /play/ 相对路径或 www/m.itingshu.net 的播放页，
// 返回站内路径与移动站地址；参数校验同时防 SSRF / 路径穿越。
func NormalizePlayURL(raw string) (path string, mobileURL string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	path = raw
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", false
		}
		host := strings.ToLower(u.Hostname())
		if host != "www.itingshu.net" && host != "m.itingshu.net" && host != "itingshu.net" {
			return "", "", false
		}
		path = u.Path
		if u.RawQuery != "" {
			path += "?" + u.RawQuery
		}
	}
	if !strings.HasPrefix(path, "/play/") || !rePlayHref.MatchString(path) {
		return "", "", false
	}
	bookid, seq, cid, ok := ParsePlayPath(path)
	if !ok {
		return "", "", false
	}
	return path, MobilePlayURL(bookid, seq, cid), true
}

// FetchCover 取封面图片（带 www 页 Referer）。
func (c *Client) FetchCover(ctx context.Context, raw string) ([]byte, string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
		return nil, "", newError("BADARG", "封面地址必须是绝对 URL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, "", newError("BADARG", "封面地址无效")
	}
	if !isCoverURL(raw) {
		return nil, "", newError("BADARG", "不支持的封面地址")
	}
	var lastErr error
	for attempt := 0; attempt <= 1; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, time.Second); err != nil {
				return nil, "", err
			}
		}
		if err := c.wait(ctx); err != nil {
			return nil, "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return nil, "", newError("BADARG", "封面地址无效")
		}
		setCommonHeaders(req, desktopUA)
		req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
		req.Header.Set("Referer", "https://www.itingshu.net/")
		resp, err := c.web.Do(req)
		if err != nil {
			lastErr = &Error{Code: "NET", Message: "封面下载失败: " + err.Error(), Err: err}
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
		resp.Body.Close()
		if readErr != nil {
			lastErr = &Error{Code: "NET", Message: "封面读取失败: " + readErr.Error(), Err: readErr}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = &Error{Code: "NET", Message: "封面返回异常状态: " + fmt.Sprint(resp.StatusCode), Status: resp.StatusCode}
			continue
		}
		if len(data) > maxCoverBytes {
			return nil, "", newError("PARSE", "封面超过大小上限")
		}
		ct := resp.Header.Get("Content-Type")
		if ct == "" {
			ct = "image/jpeg"
		}
		return data, ct, nil
	}
	if lastErr == nil {
		lastErr = newError("NET", "封面下载失败")
	}
	return nil, "", lastErr
}

// DownloadAudio 下载音频字节到 w，progress 可为 nil。
// 音频 CDN 要求带 m.itingshu.net 的 Referer；签名会过期，所以取址后必须立刻下载。
func (c *Client) DownloadAudio(ctx context.Context, audioURL string, w io.Writer, progress func(received, total int64)) (int64, error) {
	if !strings.HasPrefix(audioURL, "https://") && !strings.HasPrefix(audioURL, "http://") {
		return 0, newError("BADARG", "音频地址无效")
	}
	if err := c.wait(ctx); err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, audioURL, nil)
	if err != nil {
		return 0, newError("BADARG", "音频地址无效")
	}
	setCommonHeaders(req, mobileUA)
	req.Header.Set("Accept", "audio/webm,audio/ogg,audio/wav,audio/*;q=0.9,*/*;q=0.8")
	req.Header.Set("Referer", "https://m.itingshu.net/")
	resp, err := c.audio.Do(req)
	if err != nil {
		return 0, &Error{Code: "NET", Message: "音频下载失败: " + err.Error(), Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		code := "NET"
		if resp.StatusCode == http.StatusForbidden {
			code = "WAF"
		}
		return 0, &Error{Code: code, Message: "音频下载失败（HTTP " + fmt.Sprint(resp.StatusCode) + "）", Status: resp.StatusCode}
	}
	total := resp.ContentLength
	buf := make([]byte, 64*1024)
	var written int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return written, &Error{Code: "DISK", Message: "写入缓存失败: " + werr.Error(), Err: werr}
			}
			written += int64(n)
			if progress != nil {
				progress(written, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return written, &Error{Code: "NET", Message: "音频下载中断: " + rerr.Error(), Err: rerr}
		}
	}
	if total > 0 && written != total {
		return written, newError("NET", "音频下载不完整")
	}
	return written, nil
}
