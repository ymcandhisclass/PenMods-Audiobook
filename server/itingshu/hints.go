package itingshu

import (
	"regexp"
	"strings"
)

// 站点“友情提示信息”页（约 2.8KB）的分类。搜索无结果时返回的就是这种页面，
// 既没有 ul.list-works 也没有 /youshengxiaoshuo/ 链接，不能当解析失败。
const (
	HintNone = "none" // “抱歉，无相关内容！” → 空列表
	HintRate = "rate" // “搜索过于频繁/请稍后再试” → RATE
	HintWAF  = "waf"  // “访问受限/已被拦截”等 → WAF
)

// HintPage 是提示页的解析结果。
type HintPage struct {
	Kind    string
	Message string // 页面里的提示文字，供前端原样展示
}

var (
	reTitle       = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reHintMessage = regexp.MustCompile(`(?is)<p[^>]*class\s*=\s*["'][^"']*(?:error|success)[^"']*["'][^>]*>(.*?)</p>`)
	reHeading     = regexp.MustCompile(`(?is)<h2[^>]*>(.*?)</h2>`)
)

var (
	noneWords  = []string{"无相关内容", "没有找到", "未找到", "无结果", "暂无", "不存在", "无数据"}
	rateStrong = []string{"频繁", "太快", "过快", "休息", "明天"}
	rateSoft   = []string{"稍后", "稍候"}
	wafWords   = []string{"受限", "拦截", "禁止", "安全", "异常", "拒绝", "验证", "访问"}
)

// PageTitle 取页面 <title> 文本。
func PageTitle(html string) string {
	if m := reTitle.FindStringSubmatch(html); m != nil {
		return cleanText(m[1])
	}
	return ""
}

// ParseHintPage 识别站点“友情提示信息”页。ok=false 表示这不是提示页。
func ParseHintPage(html string) (HintPage, bool) {
	title := PageTitle(html)
	isHint := strings.Contains(title, "友情提示") ||
		strings.Contains(html, "爱听书失败提示") ||
		(strings.Contains(html, `class = "ts_div"`) || strings.Contains(html, `class="ts_div"`))
	if !isHint {
		return HintPage{}, false
	}
	msg := ""
	if m := reHintMessage.FindStringSubmatch(html); m != nil {
		msg = cleanText(m[1])
	}
	if msg == "" {
		msg = elementTextByClass(html, "error", "success")
	}
	if msg == "" {
		// 兜底：取“失败提示”标题之后的正文。
		if _, after, ok := strings.Cut(html, "失败提示"); ok {
			msg = cleanText(after)
		}
	}
	if msg == "" {
		if m := reHeading.FindStringSubmatch(html); m != nil {
			msg = cleanText(m[1])
		}
	}
	msg = truncateRunes(msg, 120)
	if msg == "" {
		msg = strings.TrimSpace(title)
	}

	// 优先级：明确“频繁” → RATE；明确“受限/拦截” → WAF（“访问受限，请稍后再试”
	// 里的“稍后”不能把 WAF 抢成 RATE）；“无相关内容” → 空列表；弱提示 → RATE。
	kind := HintWAF // 未知的提示页按站点限制处理，至少把提示文字带给前端
	switch {
	case containsAny(msg, rateStrong):
		kind = HintRate
	case containsAny(msg, wafWords):
		kind = HintWAF
	case containsAny(msg, noneWords):
		kind = HintNone
	case containsAny(msg, rateSoft):
		kind = HintRate
	}
	return HintPage{Kind: kind, Message: msg}, true
}

// LooksBlockedPage 判断响应是不是 Cloudflare/WAF 挑战页（HTTP 200 但没有真实内容）。
func LooksBlockedPage(html string) bool {
	l := strings.ToLower(html)
	if strings.Contains(l, "your request was blocked") || strings.Contains(l, "access denied") {
		return true
	}
	title := strings.ToLower(PageTitle(html))
	if strings.Contains(title, "loading") || strings.Contains(title, "just a moment") ||
		strings.Contains(title, "attention required") {
		return true
	}
	return false
}

// looksLikeSearchResultPage 判断页面是否“搜索结果页”（可能是 0 结果）。
// 真实 0 结果页：title 含「搜索结果」，`ul.list-works` 里只有广告 <ins>，
// 侧栏另有 15 个 /youshengxiaoshuo/ 推荐链接（不能当结果）。
func looksLikeSearchResultPage(html string) bool {
	title := PageTitle(html)
	if strings.Contains(title, "搜索结果") {
		return true
	}
	if len(listContainers(html, "list-works")) > 0 {
		return true
	}
	return strings.Contains(html, "相关搜索结果")
}

// ParseSearchResponse 把搜索结果页解析成书籍列表：
//   - 提示页“无相关内容” → 空列表 + nil（前端显示空态）
//   - 提示页“频繁/受限”   → RATE / WAF 错误（error 用页面提示文字）
//   - 结果页但没有书籍    → 空列表 + nil（站点正常的“没搜到”）
//   - 既不是提示页也不像结果页 → PARSE
func ParseSearchResponse(html string) ([]Book, error) {
	if hint, ok := ParseHintPage(html); ok {
		switch hint.Kind {
		case HintNone:
			return []Book{}, nil
		case HintRate:
			return nil, &Error{Code: "RATE", Message: hint.Message}
		default:
			return nil, &Error{Code: "WAF", Message: hint.Message}
		}
	}
	if LooksBlockedPage(html) {
		return nil, newError("WAF", "站点返回校验页，请稍后重试")
	}
	books := ParseSearchResults(html)
	if len(books) > 0 {
		return books, nil
	}
	// 0 本 + 像结果页 = 站点正常的“没搜到”（例如 huyisi 的 0 结果页）。
	// 注意：不能因为 list-works 存在就判 PARSE —— 站点在 0 结果时仍会留这个容器（里面只有广告）。
	if looksLikeSearchResultPage(html) {
		return []Book{}, nil
	}
	return nil, ErrParse
}

// HintError 把提示页/校验页映射成契约错误，供详情、章节列表等接口复用；
// 不是提示页时返回 nil（“无相关内容”只对搜索有意义，这里也返回 nil）。
func HintError(html string) error {
	if hint, ok := ParseHintPage(html); ok {
		switch hint.Kind {
		case HintRate:
			return &Error{Code: "RATE", Message: hint.Message}
		case HintNone:
			return nil
		default:
			return &Error{Code: "WAF", Message: hint.Message}
		}
	}
	if LooksBlockedPage(html) {
		return newError("WAF", "站点返回校验页，请稍后重试")
	}
	return nil
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}
