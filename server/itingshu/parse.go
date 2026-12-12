package itingshu

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Book 对应契约里的 Book。
type Book struct {
	BookID   string `json:"bookid"`
	Title    string `json:"title"`
	Author   string `json:"author"`
	Cover    string `json:"cover"`
	Category string `json:"category"`
	Episodes string `json:"episodes"`
	Intro    string `json:"intro"`
	URL      string `json:"url"`
}

// Chapter 对应契约里的 Chapter（cached/size/duration 由缓存层填充）。
type Chapter struct {
	Seq        int    `json:"seq"`
	CID        string `json:"cid"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Cached     bool   `json:"cached"`
	SizeBytes  int64  `json:"sizeBytes"`
	DurationMs int64  `json:"durationMs"`
}

// PlayMeta 是移动站播放页里的混淆参数（一次一换，不能跨页复用）。
type PlayMeta struct {
	NovelID   string
	ChapterID string
	Salt      string
	BookName  string
	Title     string
	NextURL   string
}

// Audio 是取音频地址的结果，字段与契约 /api/audio 的响应一致。
type Audio struct {
	AudioURL string `json:"audioUrl"`
	Name     string `json:"name"`
	Next     Next   `json:"next"`
}

// Next 是下一章的定位信息。
type Next struct {
	URL string `json:"url"`
	CID string `json:"cid"`
}

// ErrParse 表示页面结构与预期不符（站点改版 / WAF 壳页 / 空响应）。
var ErrParse = errors.New("页面解析失败：未找到预期结构")

var (
	reAnyBookID    = regexp.MustCompile(`/youshengxiaoshuo/(\d+)`)
	rePlayHref     = regexp.MustCompile(`/play/(\d+)_(\d+)_(\d+)\.html`)
	reChaptersHref = regexp.MustCompile(`^(?:https?://(?:www|m)\.itingshu\.net)?/itingshus/[A-Za-z0-9]+/[A-Za-z0-9]+\.html`)
	rePageQuery    = regexp.MustCompile(`[?&](?:amp;)?page=(\d+)`)
	reEpisodes     = regexp.MustCompile(`(?:连载至|完结至|更新至|全书共|共|全)\s*第?\s*(\d+)\s*(?:集|章|话|节)`)
	reEpisodesText = regexp.MustCompile(`(?:连载至|完结至|更新至)\s*第\s*\d+\s*(?:集|章|话|节)`)
	reAuthorLabel  = regexp.MustCompile(`(?:演播|播音|主播|朗读)\s*[：:]\s*([^\s,，。|/<>\[\]()（）]{1,40})`)
	reCategory     = regexp.MustCompile(`(?:分类|类型|类别)\s*[：:]\s*([^\s,，。|/<>\[\]()（）]{1,24})`)
	// <span>类型：</span><a href="…">儿童故事</a> —— 结构取分类，避免误命中
	reCategoryHTML = regexp.MustCompile(`(?s)(?:分类|类型|类别)\s*[：:]\s*</span>\s*<a[^>]*>(.*?)</a>`)
	reLatestEpNo   = regexp.MustCompile(`第\s*(\d+)\s*(?:集|章|话|节)`)
)

// absURL 把 //host/path 或 /path 补成绝对 URL。
func absURL(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "//") {
		return "https:" + ref
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return ref
	}
	if strings.HasPrefix(ref, "/") {
		return base + ref
	}
	return ref
}

func coverFromTag(t tag) string {
	return t.attr("data-original", "data-src", "data-lazy-src", "src", "data-url")
}

// isCoverURL 判断图片地址像不像封面（图床 / 封面目录）。
func isCoverURL(u string) bool {
	if u == "" || strings.HasPrefix(u, "data:") || strings.HasSuffix(u, ".svg") {
		return false
	}
	l := strings.ToLower(u)
	return strings.Contains(l, "image.itingshu.net") ||
		strings.Contains(l, "image.ting13.cc") ||
		strings.Contains(l, "/cover/") ||
		strings.Contains(l, "yousheng")
}

// textBetween 取 html[s:e] 的纯文本。
func textBetween(html string, s, e int) string {
	if s < 0 || e > len(html) || e <= s {
		return ""
	}
	return cleanText(html[s:e])
}

func anchorEnd(html string, t tag) int {
	if t.selfClose {
		return t.end
	}
	if i := strings.Index(strings.ToLower(html[t.end:]), "</a>"); i >= 0 {
		return t.end + i
	}
	e := t.end + 400
	if e > len(html) {
		e = len(html)
	}
	return e
}

func findClosing(html string, pos int, name string) int {
	lower := strings.ToLower(html)
	if i := strings.Index(lower[pos:], "</"+name); i >= 0 {
		return pos + i
	}
	return -1
}

// elementTextByClass 取 class 命中任一关键字的第一个元素的内部文本。
func elementTextByClass(html string, classes ...string) string {
	for _, t := range scanTags(html) {
		if t.selfClose || t.name == "img" || t.name == "meta" || t.name == "link" || t.name == "input" {
			continue
		}
		cls := strings.ToLower(t.attr("class"))
		if cls == "" {
			continue
		}
		hit := false
		for _, c := range classes {
			if strings.Contains(cls, c) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if end := findClosing(html, t.end, t.name); end > t.end {
			if txt := textBetween(html, t.end, end); txt != "" {
				return txt
			}
		}
	}
	return ""
}

// listContainers 返回页面上所有 <ul class="marker ..."> 的内部 HTML。
// 卡片的 <li> 里不会再嵌套 <ul>，所以按最近的 </ul> 截断即可。
func listContainers(html, marker string) []string {
	var out []string
	lower := strings.ToLower(html)
	needle := `class="` + strings.ToLower(marker)
	for pos := 0; pos < len(lower); {
		i := strings.Index(lower[pos:], needle)
		if i < 0 {
			break
		}
		i += pos
		// 回退到该 <ul 标签的开头，确认前面的标签名是 ul。
		tagStart := strings.LastIndexByte(lower[:i], '<')
		if tagStart < 0 {
			break
		}
		name := "ul"
		j := tagStart + 1
		for j < len(lower) && isTagNameChar(lower[j]) {
			j++
		}
		name = lower[tagStart+1 : j]
		gt := strings.IndexByte(lower[i:], '>')
		if name != "ul" || gt < 0 {
			pos = i + len(needle)
			continue
		}
		bodyStart := i + gt + 1
		end := strings.Index(lower[bodyStart:], "</ul>")
		if end < 0 {
			break
		}
		out = append(out, html[bodyStart:bodyStart+end])
		pos = bodyStart + end + 5
	}
	return out
}

// listItems 把一个列表容器按 <li> 切开（忽略容器内其它标签）。
func listItems(container string) []string {
	var out []string
	lower := strings.ToLower(container)
	pos := 0
	for {
		i := strings.Index(lower[pos:], "<li")
		if i < 0 {
			break
		}
		start := pos + i
		if start+3 < len(lower) && isTagNameChar(lower[start+3]) {
			pos = start + 3
			continue
		}
		next := strings.Index(lower[start+3:], "<li")
		var end int
		if next < 0 {
			end = len(container)
		} else {
			end = start + 3 + next
		}
		out = append(out, container[start:end])
		pos = end
	}
	return out
}

// stripTitleSuffix 去掉“有声小说”这类模板后缀。
func stripTitleSuffix(s string) string {
	s = strings.TrimSpace(s)
	for _, suf := range []string{"有声小说在线收听", "有声小说", "在线收听"} {
		if strings.HasSuffix(s, suf) && len(s) > len(suf) {
			return strings.TrimSpace(strings.TrimSuffix(s, suf))
		}
	}
	return s
}

// parseCardHTML 解析一个书籍卡片（li）里的字段。真实模板见 testdata/search.html。
func parseCardHTML(base, item string) Book {
	b := Book{}
	tags := scanTags(item)
	// 标题：/youshengxiaoshuo/{id}/ 锚点中文本最长的那个（封面锚点没有文本）。
	for _, t := range tags {
		if t.name != "a" {
			continue
		}
		href := strings.TrimSpace(t.attr("href"))
		m := reAnyBookID.FindStringSubmatch(href)
		if m == nil {
			continue
		}
		txt := stripTitleSuffix(textBetween(item, t.end, anchorEnd(item, t)))
		if b.BookID == "" {
			b.BookID = m[1]
		}
		if len(txt) > len(b.Title) {
			b.Title = txt
		}
	}
	if b.BookID == "" {
		return b
	}
	if b.Title == "" {
		b.Title = stripTitleSuffix(elementTextByClass(item, "book-dt", "book-title", "title"))
	}
	b.URL = "/youshengxiaoshuo/" + b.BookID + "/"

	// 封面
	for _, t := range tags {
		if t.name != "img" {
			continue
		}
		u := coverFromTag(t)
		if isCoverURL(u) {
			b.Cover = absURL(base, u)
			break
		}
	}

	// 连载进度：“连载至第920集 / 完结至第85集”通常是 /play/ 锚点的文本。
	for _, t := range tags {
		if t.name != "a" {
			continue
		}
		if !strings.Contains(t.attr("href"), "/play/") {
			continue
		}
		txt := textBetween(item, t.end, anchorEnd(item, t))
		if m := reEpisodesText.FindString(txt); m != "" {
			b.Episodes = m
			break
		}
	}
	text := cleanText(item)
	if b.Episodes == "" {
		if m := reEpisodes.FindStringSubmatch(text); m != nil {
			b.Episodes = "连载至第" + m[1] + "集"
		}
	}
	if m := reAuthorLabel.FindStringSubmatch(text); m != nil {
		b.Author = strings.TrimSpace(m[1])
	}
	if m := reCategory.FindStringSubmatch(text); m != nil {
		b.Category = cleanCategoryValue(m[1])
	}
	b.Intro = elementTextByClass(item, "list-book-des", "book-dd-des", "book-des", "rm-js", "intro")
	return b
}

// parseBooksFromLists 从若干列表容器里按顺序取书并去重。
func parseBooksFromLists(base string, containers []string, limit int) []Book {
	books := make([]Book, 0, limit)
	seen := make(map[string]bool, limit)
	for _, c := range containers {
		for _, item := range listItems(c) {
			b := parseCardHTML(base, item)
			if b.BookID == "" || seen[b.BookID] {
				continue
			}
			seen[b.BookID] = true
			books = append(books, b)
			if limit > 0 && len(books) >= limit {
				return books
			}
		}
	}
	return books
}

// ParseSearchResults 解析搜索结果页（模板 ul.list-works > li）。
// 只解析 ul.list-works 容器内部：搜索结果页侧栏「热门推荐」里另有十几个
// /youshengxiaoshuo/ 链接，它们不是搜索结果，绝不能算进来。
func ParseSearchResults(html string) []Book {
	base := "https://www.itingshu.net"
	lists := listContainers(html, "list-works")
	books := parseBooksFromLists(base, lists, 0)
	if len(books) > 0 {
		return books
	}
	// 兜底：老模板可能用 ul.works。
	return parseBooksFromLists(base, listContainers(html, "works"), 0)
}

// ParseHomeBooks 解析首页的“最近更新”书籍卡片（各分类 lastupdate 板块）。
// 优先取带封面的 ul.list-works；没有时退回 ul.works。
func ParseHomeBooks(html string, limit int) []Book {
	if limit <= 0 {
		limit = 20
	}
	base := "https://www.itingshu.net"
	if books := parseBooksFromLists(base, listContainers(html, "list-works"), limit); len(books) > 0 {
		return books
	}
	if books := parseBooksFromLists(base, listContainers(html, "works"), limit); len(books) > 0 {
		return books
	}
	return parseHomeUpdateList(html, limit)
}

// parseHomeUpdateList 首页“最近更新”区块（ul.gengxin）。它没有封面，作为最后兜底。
func parseHomeUpdateList(html string, limit int) []Book {
	var out []Book
	for _, container := range listContainers(html, "gengxin") {
		for _, item := range listItems(container) {
			b := Book{}
			tags := scanTags(item)
			// z2 是书名锚点，z1 是分类，z3 是最新章节（带第N集）。
			for _, t := range tags {
				if t.name != "a" {
					continue
				}
				href := strings.TrimSpace(t.attr("href"))
				txt := textBetween(item, t.end, anchorEnd(item, t))
				if m := reAnyBookID.FindStringSubmatch(href); m != nil && b.BookID == "" && strings.Contains(href, "/youshengxiaoshuo/") {
					b.BookID = m[1]
					b.Title = stripTitleSuffix(txt)
					b.URL = "/youshengxiaoshuo/" + m[1] + "/"
					continue
				}
				if m := rePlayHref.FindStringSubmatch(href); m != nil && b.BookID == m[1] {
					if n := reLatestEpNo.FindStringSubmatch(strings.TrimSpace(t.attr("title", "href")) + " " + txt); n != nil {
						b.Episodes = "连载至第" + n[1] + "集"
					}
				}
			}
			if b.BookID == "" {
				continue
			}
			text := cleanText(item)
			if m := reCategory.FindStringSubmatch(text); m != nil {
				b.Category = cleanCategoryValue(m[1])
			}
			if m := reAuthorLabel.FindStringSubmatch(text); m != nil {
				b.Author = strings.TrimSpace(m[1])
			}
			out = append(out, b)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

// ParseBookDetail 解析书籍详情页，第二个返回值是“查看全部章节”的章节列表 URL。
func ParseBookDetail(html, bookid string) (Book, string) {
	b := Book{BookID: bookid, URL: "/youshengxiaoshuo/" + bookid + "/"}
	tags := scanTags(html)

	// 标题：h1.book-title / h1 > og:title > meta _n > <title>
	for _, t := range tags {
		if t.name == "h1" && !t.selfClose {
			if end := findClosing(html, t.end, "h1"); end > t.end {
				if txt := textBetween(html, t.end, end); txt != "" {
					b.Title = stripTitleSuffix(txt)
					break
				}
			}
		}
	}
	var metaTitle, metaDesc string
	for _, t := range tags {
		if t.name != "meta" {
			continue
		}
		switch strings.TrimSpace(t.attr("name", "property")) {
		case "og:title":
			metaTitle = strings.TrimSpace(t.attr("content"))
		case "_n":
			if b.Title == "" {
				b.Title = stripTitleSuffix(t.attr("content"))
			}
		case "description":
			metaDesc = strings.TrimSpace(t.attr("content"))
		}
	}
	if b.Title == "" {
		if metaTitle != "" {
			b.Title = stripTitleSuffix(metaTitle)
		} else if i := strings.Index(strings.ToLower(html), "<title"); i >= 0 {
			if j := strings.Index(html[i:], ">"); j >= 0 {
				if k := strings.Index(html[i+j:], "</title>"); k >= 0 {
					b.Title = trimMetaTitle(textBetween(html, i+j+1, i+j+k))
				}
			}
		}
	}

	body := cleanText(html)
	if m := reAuthorLabel.FindStringSubmatch(body); m != nil {
		b.Author = strings.TrimSpace(m[1])
	}
	// 分类优先从结构取：<span>类型：</span><a …>儿童故事</a>，避免文本里
	// “状态：连载中”之类被误当成分类的值。
	b.Category = parseCategory(html)
	if b.Category == "" {
		if m := reCategory.FindStringSubmatch(body); m != nil {
			b.Category = cleanCategoryValue(m[1])
		}
	}
	episodes := ""
	if m := reEpisodes.FindStringSubmatch(metaDesc); m != nil {
		episodes = m[1]
	} else if m := reEpisodes.FindStringSubmatch(body); m != nil {
		episodes = m[1]
	}
	if episodes != "" {
		b.Episodes = "连载至第" + episodes + "集"
	}
	b.Intro = elementTextByClass(html, "book-des", "intro", "desc", "jianjie")
	if b.Intro == "" {
		b.Intro = metaDesc
	}
	b.Cover = findCover(tags)
	return b, findChaptersURL(tags)
}

func findCover(tags []tag) string {
	var fallback string
	for _, t := range tags {
		if t.name != "img" {
			continue
		}
		u := coverFromTag(t)
		if !isCoverURL(u) {
			continue
		}
		u = absURL("https://www.itingshu.net", u)
		if strings.Contains(strings.ToLower(u), "/cover/") {
			return u
		}
		if fallback == "" {
			fallback = u
		}
	}
	return fallback
}

func findChaptersURL(tags []tag) string {
	for _, t := range tags {
		if t.name != "a" {
			continue
		}
		href := strings.TrimSpace(t.attr("href"))
		if reChaptersHref.MatchString(href) {
			return href
		}
	}
	return ""
}

// parseCategory 从书籍页的结构里取分类：<span>类型：</span><a …>儿童故事</a>。
func parseCategory(html string) string {
	if m := reCategoryHTML.FindStringSubmatch(html); m != nil {
		return cleanCategoryValue(cleanText(m[1]))
	}
	return ""
}

// cleanCategoryValue 过滤掉“状态/连载/完结”这类误命中的值。
func cleanCategoryValue(s string) string {
	v := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "："))
	switch v {
	case "", "状态", "连载", "连载中", "完结", "全本完结", "已完结", "作者", "演播", "更新":
		return ""
	}
	if strings.ContainsRune(v, '：') {
		return ""
	}
	return v
}

// trimMetaTitle 去掉 <title> 里的站点后缀。
func trimMetaTitle(s string) string {
	s = strings.TrimSpace(s)
	for _, sep := range []string{"_", "－", "—", "|"} {
		if i := strings.Index(s, sep); i > 0 {
			right := s[i+len(sep):]
			if strings.Contains(right, "听书") || strings.Contains(right, "有声") || len([]rune(right)) < 12 {
				s = s[:i]
			}
		}
	}
	if i := strings.Index(s, " - "); i > 0 {
		right := s[i+3:]
		if strings.Contains(right, "听书") || strings.Contains(right, "有声") {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

// ParseChaptersPage 解析章节列表页（每页 50 条），返回章节与本页对应的总页数。
// 注意：播放 URL 的中间位是“卷号”，所有章节都是 _1_，所以 seq 必须按列表顺序算。
func ParseChaptersPage(html string, page int) ([]Chapter, int) {
	if page < 1 {
		page = 1
	}
	tags := scanTags(html)
	seen := make(map[string]bool, 64)
	chapters := make([]Chapter, 0, 50)
	maxPage := 0
	for _, t := range tags {
		if t.name == "a" {
			href := strings.TrimSpace(t.attr("href"))
			if m := rePageQuery.FindStringSubmatch(href); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil && n > maxPage && n <= 100000 {
					maxPage = n
				}
			}
			m := rePlayHref.FindStringSubmatch(href)
			if m == nil {
				continue
			}
			cid := m[3]
			if seen[cid] {
				continue
			}
			title := textBetween(html, t.end, anchorEnd(html, t))
			if title == "" {
				title = strings.TrimSpace(t.attr("title"))
			}
			if title == "" {
				continue
			}
			seen[cid] = true
			chapters = append(chapters, Chapter{
				CID:   cid,
				Title: title,
				URL:   "/play/" + m[1] + "_" + m[2] + "_" + m[3] + ".html",
			})
		}
	}
	for i := range chapters {
		chapters[i].Seq = (page-1)*50 + i + 1
	}
	total := maxPage
	if total < page {
		total = page
	}
	if maxPage == 0 {
		if n := parseTotalCount(html); n > 0 {
			total = (n + 49) / 50
		}
	}
	if total < 1 {
		total = 1
	}
	return chapters, total
}

// parseTotalCount 从“共 920 集 / 连载至第 920 集”里取总数。
func parseTotalCount(html string) int {
	txt := cleanText(html)
	if m := reEpisodes.FindStringSubmatch(txt); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	return 0
}

// ParsePlayMeta 解析移动站播放页的 <meta name="_b"content="..."> 等参数。
// 真实页面里 name= 与 content= 之间**没有空格**，属性顺序也不保证，按属性表解析。
// 同一个 meta 名可能出现多次（站点注入/二次请求变体）：**只取第一个**，后面的忽略。
func ParsePlayMeta(html string) (PlayMeta, error) {
	var pm PlayMeta
	for _, t := range scanTags(html) {
		if t.name != "meta" {
			continue
		}
		name := strings.TrimSpace(t.attr("name", "property"))
		content := strings.TrimSpace(t.attr("content"))
		if name == "" || content == "" {
			continue
		}
		switch name {
		case "_b":
			if pm.NovelID == "" {
				pm.NovelID = content
			}
		case "_p":
			if pm.ChapterID == "" {
				pm.ChapterID = content
			}
		case "_c":
			if pm.Salt == "" {
				pm.Salt = content
			}
		case "_n":
			if pm.BookName == "" {
				pm.BookName = content
			}
		case "_t":
			if pm.Title == "" {
				pm.Title = content
			}
		}
	}
	if pm.NovelID == "" || pm.ChapterID == "" || pm.Salt == "" {
		return pm, ErrParse
	}
	for _, t := range scanTags(html) {
		if t.name != "a" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(t.attr("id")), "nexturl") {
			pm.NextURL = strings.TrimSpace(t.attr("href"))
			break
		}
	}
	return pm, nil
}

// MetaDebug 返回页面 meta 区域片段（日志用，方便判断是解析错还是站点变体）。
func MetaDebug(html string, limit int) string {
	if limit <= 0 {
		limit = 500
	}
	start := strings.Index(html, `name="_b"`)
	if start < 0 {
		start = strings.Index(html, `<meta`)
	}
	if start < 0 {
		return ""
	}
	from := start - 80
	if from < 0 {
		from = 0
	}
	to := start + limit
	if to > len(html) {
		to = len(html)
	}
	return strings.ToValidUTF8(strings.Join(strings.Fields(html[from:to]), " "), "?")
}

// SaltVariants 返回页面里所有 _c 的值（诊断“多个 _c”用）。
func SaltVariants(html string) []string {
	var out []string
	for _, t := range scanTags(html) {
		if t.name != "meta" || strings.TrimSpace(t.attr("name")) != "_c" {
			continue
		}
		if v := strings.TrimSpace(t.attr("content")); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ParsePlayPath 从播放页 URL 里取出 bookid/seq/cid，用于拼移动站地址。
func ParsePlayPath(playURL string) (bookid, seq, cid string, ok bool) {
	m := rePlayHref.FindStringSubmatch(playURL)
	if m == nil {
		return "", "", "", false
	}
	return m[1], m[2], m[3], true
}

// MobilePlayURL 由播放页路径拼移动站地址。
func MobilePlayURL(bookid, seq, cid string) string {
	return "https://m.itingshu.net/play/" + bookid + "_" + seq + "_" + cid + ".html"
}

func hostOrEmpty(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Host
}
