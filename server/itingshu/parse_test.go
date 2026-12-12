package itingshu

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", name))
	if err != nil {
		t.Fatalf("读固件 %s 失败: %v", name, err)
	}
	return string(data)
}

// golden 来自 testdata/readplay.json 的真实 encodedData（脱敏前的请求体）。
func TestEncodePlayBodyGolden(t *testing.T) {
	const want = "JTdCJTIybm92ZWxpZCUyMiUzQSUyMnVkTG9BYyUyMiUyQyUyMmNoYXB0ZXJpZCUyMiUzQSUyMlVDdWFPc0FkJTIyJTJDJTIydHlwZSUyMiUzQTIlMkMlMjJzYWx0JTIyJTNBJTIyYTY0NWNfMzA4MTFfOTk0ZTdfMzkxYjdfMWM1ZDQwJTIyJTdE"
	got := EncodePlayBody("udLoAc", "UCuaOsAd", "a645c_30811_994e7_391b7_1c5d40")
	if got != want {
		t.Fatalf("encodedData 不匹配\n got: %s\nwant: %s", got, want)
	}
}

func TestEncodeURIComponentSemantics(t *testing.T) {
	cases := map[string]string{
		"abcXYZ019-_.!~*'()": "abcXYZ019-_.!~*'()",
		`{"a":1}`:            "%7B%22a%22%3A1%7D",
		"a b":                "a%20b",
		"中":                  "%E4%B8%AD",
		"a+b&c=d":            "a%2Bb%26c%3Dd",
	}
	for in, want := range cases {
		if got := encodeURIComponent(in); got != want {
			t.Fatalf("encodeURIComponent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParsePlayMeta(t *testing.T) {
	html := readFixture(t, "play_mobile.html")
	pm, err := ParsePlayMeta(html)
	if err != nil {
		t.Fatalf("ParsePlayMeta 失败: %v", err)
	}
	if pm.NovelID != "udLoAc" {
		t.Fatalf("_b = %q", pm.NovelID)
	}
	if pm.ChapterID != "UCuaOsAd" {
		t.Fatalf("_p = %q", pm.ChapterID)
	}
	if !strings.HasPrefix(pm.Salt, "a645c_") {
		t.Fatalf("_c = %q", pm.Salt)
	}
}

// meta 标签 name= 与 content= 之间没有空格，这是真实页面的坑。
func TestParsePlayMetaNoSpace(t *testing.T) {
	html := `<html><head><meta name="_b"content="udLoAc"/><meta name="_p"content="UCuaOsAd">` +
		`<meta name="_c"content="a645c_x"/></head></html>`
	pm, err := ParsePlayMeta(html)
	if err != nil {
		t.Fatalf("ParsePlayMeta 失败: %v", err)
	}
	if pm.NovelID != "udLoAc" || pm.ChapterID != "UCuaOsAd" || pm.Salt != "a645c_x" {
		t.Fatalf("解析结果错误: %+v", pm)
	}
}

func TestParsePlayMetaRejectsShellPage(t *testing.T) {
	if _, err := ParsePlayMeta(`<html><title>Loading...</title></html>`); err == nil {
		t.Fatal("WAF 壳页应该报 ErrParse")
	}
}

func TestParseSearchResults(t *testing.T) {
	books := ParseSearchResults(readFixture(t, "search.html"))
	if len(books) != 2 {
		t.Fatalf("搜索结果数 = %d, want 2", len(books))
	}
	b := books[0]
	if b.BookID != "31402" {
		t.Errorf("bookid = %q", b.BookID)
	}
	if b.Title != "蛇小钰之天青破晓" {
		t.Errorf("title = %q", b.Title)
	}
	if b.Author != "奇喵君故事" {
		t.Errorf("author = %q", b.Author)
	}
	if b.Episodes != "连载至第920集" {
		t.Errorf("episodes = %q", b.Episodes)
	}
	if !strings.Contains(b.Cover, "image.itingshu.net") {
		t.Errorf("cover = %q", b.Cover)
	}
	if b.URL != "/youshengxiaoshuo/31402/" {
		t.Errorf("url = %q", b.URL)
	}
	if !strings.Contains(b.Intro, "沧玄大陆") {
		t.Errorf("intro 未解析到: %q", b.Intro)
	}
	if books[1].BookID != "33897" || books[1].Episodes != "完结至第85集" {
		t.Errorf("第二本解析错误: %+v", books[1])
	}
}

func TestParseBookDetail(t *testing.T) {
	book, chaptersPath := ParseBookDetail(readFixture(t, "book.html"), "31402")
	if book.Title != "蛇小钰之天青破晓" {
		t.Errorf("title = %q", book.Title)
	}
	if book.Author != "奇喵君故事" {
		t.Errorf("author = %q", book.Author)
	}
	if book.Category != "儿童故事" {
		t.Errorf("category = %q", book.Category)
	}
	if book.Episodes != "连载至第920集" {
		t.Errorf("episodes = %q", book.Episodes)
	}
	if !strings.Contains(book.Intro, "沧玄大陆") {
		t.Errorf("intro 未解析到: %q", book.Intro)
	}
	if !strings.Contains(book.Cover, "image.itingshu.net") {
		t.Errorf("cover = %q", book.Cover)
	}
	if chaptersPath != "/itingshus/uiQlBg/WBwhVJvhUAuaOlEb.html" {
		t.Errorf("章节列表路径 = %q", chaptersPath)
	}
}

func TestParseChaptersPage(t *testing.T) {
	chapters, total := ParseChaptersPage(readFixture(t, "chapters.html"), 1)
	if len(chapters) != 50 {
		t.Fatalf("第 1 页章节数 = %d, want 50", len(chapters))
	}
	if total != 19 {
		t.Errorf("totalPages = %d, want 19", total)
	}
	first := chapters[0]
	if first.Seq != 1 {
		t.Errorf("首章 seq = %d, want 1", first.Seq)
	}
	if first.CID != "204803" {
		t.Errorf("首章 cid = %q", first.CID)
	}
	if first.URL != "/play/31402_1_204803.html" {
		t.Errorf("首章 url = %q", first.URL)
	}
	last := chapters[49]
	if last.Seq != 50 {
		t.Errorf("末章 seq = %d, want 50", last.Seq)
	}
}

// 第 2 页的 seq 必须接着 51 起，而不是从 URL 中间位（恒为 1）读。
func TestParseChaptersPage2(t *testing.T) {
	chapters, _ := ParseChaptersPage(readFixture(t, "chapters_p2.html"), 2)
	if len(chapters) != 50 {
		t.Fatalf("第 2 页章节数 = %d", len(chapters))
	}
	if chapters[0].Seq != 51 {
		t.Errorf("第 2 页首章 seq = %d, want 51", chapters[0].Seq)
	}
	if chapters[0].CID != "205115" {
		t.Errorf("第 2 页首章 cid = %q", chapters[0].CID)
	}
}

func TestParseHomeBooks(t *testing.T) {
	books := ParseHomeBooks(readFixture(t, "home.html"), 20)
	if len(books) == 0 {
		t.Fatal("首页没有解析出书籍")
	}
	if len(books) > 20 {
		t.Fatalf("首页书籍数 = %d, 超过 20", len(books))
	}
	for i, b := range books {
		if b.BookID == "" || b.Title == "" {
			t.Fatalf("第 %d 本缺字段: %+v", i, b)
		}
		if b.Cover == "" {
			t.Fatalf("第 %d 本没有封面: %+v", i, b)
		}
		if !strings.HasPrefix(b.URL, "/youshengxiaoshuo/") {
			t.Fatalf("第 %d 本 url 错误: %q", i, b.URL)
		}
	}
	seen := map[string]bool{}
	for _, b := range books {
		if seen[b.BookID] {
			t.Fatalf("首页有重复书籍 %s", b.BookID)
		}
		seen[b.BookID] = true
	}
}

// 页面里出现多个同名 meta 时必须取第一个（站点会在页面里注入第二份 _c 变体）。
func TestParsePlayMetaTakesFirstDuplicate(t *testing.T) {
	html := `<html><head>` +
		`<meta name="_b"content="udLoAc"/>` +
		`<meta name="_p"content="UCuaOsAd"/>` +
		`<meta name="_c"content="07900_e0a12_938a7_834a7_181c12"/>` +
		`<meta name="_c"content="b66dd4501c049df972519a7b163975"/>` +
		`</head></html>`
	pm, err := ParsePlayMeta(html)
	if err != nil {
		t.Fatalf("ParsePlayMeta 失败: %v", err)
	}
	if pm.Salt != "07900_e0a12_938a7_834a7_181c12" {
		t.Fatalf("salt = %q，应该取第一个", pm.Salt)
	}
	variants := SaltVariants(html)
	if len(variants) != 2 || variants[0] != pm.Salt {
		t.Fatalf("SaltVariants = %v", variants)
	}
}

func TestMetaDebugHasMetaRegion(t *testing.T) {
	html := `<html><head><meta name="_b"content="udLoAc"/><meta name="_c"content="x"/></head></html>`
	got := MetaDebug(html, 200)
	if !strings.Contains(got, `_b`) || !strings.Contains(got, `_c`) {
		t.Fatalf("MetaDebug = %q", got)
	}
}

func TestNormalizePlayURL(t *testing.T) {
	good := []string{
		"/play/31402_1_204803.html",
		"https://www.itingshu.net/play/31402_1_204803.html",
		"https://m.itingshu.net/play/31402_1_204803.html",
	}
	for _, in := range good {
		path, mobile, ok := NormalizePlayURL(in)
		if !ok {
			t.Fatalf("%q 应该被接受", in)
		}
		if path != "/play/31402_1_204803.html" {
			t.Fatalf("%q → path %q", in, path)
		}
		if mobile != "https://m.itingshu.net/play/31402_1_204803.html" {
			t.Fatalf("%q → mobile %q", in, mobile)
		}
	}
	bad := []string{
		"",
		"/play/../../etc/passwd",
		"https://evil.example.com/play/31402_1_204803.html",
		"/api/mapi/play",
		"file:///etc/passwd",
		"/play/31402_x_1.html",
	}
	for _, in := range bad {
		if _, _, ok := NormalizePlayURL(in); ok {
			t.Fatalf("%q 应该被拒绝", in)
		}
	}
}

// readplay.json 里的真实响应 → Audio 结构（下一章的 cid 从 nextinfo.url 里取）。
func TestParseReadPlayResponse(t *testing.T) {
	var doc struct {
		Response json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal([]byte(readFixture(t, "readplay.json")), &doc); err != nil {
		t.Fatalf("readplay.json 解析失败: %v", err)
	}
	audio, err := ParseReadPlayResponse(doc.Response)
	if err != nil {
		t.Fatalf("ParseReadPlayResponse 失败: %v", err)
	}
	if !strings.HasPrefix(audio.AudioURL, "https://mp3hs.audio3.top/") {
		t.Errorf("audioUrl = %q", audio.AudioURL)
	}
	if audio.Next.URL != "/play/31402_1_204804.html" {
		t.Errorf("next.url = %q", audio.Next.URL)
	}
	if audio.Next.CID != "204804" {
		t.Errorf("next.cid = %q", audio.Next.CID)
	}
}

// readplay 在 salt 不匹配时会返回“回显请求体”的 JSON 数组（实测），必须当成解析失败，
// 交给上层换一份播放页重试，而不是当成成功响应。
func TestParseReadPlayResponseRejectsEchoArray(t *testing.T) {
	body := []byte(`[{"novelid":"udLoAc","chapterid":"UCuaOsAd","type":2,"salt":"a28c3630ab09"}]`)
	if _, err := ParseReadPlayResponse(body); err == nil {
		t.Fatal("回显数组不应被当成有效 readplay 响应")
	}
}

// readplay 响应带 UTF-8 BOM 时也要能解析。
func TestParseReadPlayResponseStripsBOM(t *testing.T) {
	body := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"status":200,"audioUrl":"https://mp3hs.audio3.top/a.m4a","name":"x","info":{"nextinfo":{"id":"UCuaOsAe","url":"/play/31402_1_204804.html"}}}`)...)
	audio, err := ParseReadPlayResponse(body)
	if err != nil {
		t.Fatalf("BOM 响应解析失败: %v", err)
	}
	if audio.Next.CID != "204804" {
		t.Fatalf("next.cid = %q", audio.Next.CID)
	}
}

// 搜索无结果时站点返回“友情提示信息”页：必须是空列表 + nil，而不是 PARSE 错误。
func TestParseSearchResponseHintNone(t *testing.T) {
	books, err := ParseSearchResponse(readFixture(t, "search_hint_none.html"))
	if err != nil {
		t.Fatalf("无结果提示页不应报错: %v", err)
	}
	if len(books) != 0 {
		t.Fatalf("无结果提示页应返回空列表，实际 %d 条", len(books))
	}
}

// 构造「搜索过于频繁」提示页：必须映射成 RATE，error 里带页面提示文字。
func TestParseSearchResponseRateHint(t *testing.T) {
	html := `<html><head><title>爱听书 友情提示信息</title></head><body>` +
		`<div class = "ts_div"><h2>爱听书失败提示</h2>` +
		`<p class = "error">搜索过于频繁，请稍后再试！</p></div></body></html>`
	_, err := ParseSearchResponse(html)
	if err == nil {
		t.Fatal("频繁提示页应返回错误")
	}
	var ie *Error
	if !errors.As(err, &ie) {
		t.Fatalf("错误类型 = %T", err)
	}
	if ie.Code != "RATE" {
		t.Fatalf("code = %q, want RATE", ie.Code)
	}
	if !strings.Contains(ie.Message, "频繁") {
		t.Fatalf("message = %q，应包含页面提示文字", ie.Message)
	}
}

// “访问受限”这类提示页映射成 WAF。
func TestParseSearchResponseWAFHint(t *testing.T) {
	html := `<html><head><title>爱听书 友情提示信息</title></head><body>` +
		`<div class = "ts_div"><p class = "error">访问受限，请稍后再试</p></div></body></html>`
	_, err := ParseSearchResponse(html)
	if err == nil {
		t.Fatal("受限提示页应返回错误")
	}
	var ie *Error
	if !errors.As(err, &ie) || ie.Code != "WAF" {
		t.Fatalf("err = %v, want code WAF", err)
	}
}

// 正常结果页仍返回书籍（回归保护）。
func TestParseSearchResponseNormal(t *testing.T) {
	books, err := ParseSearchResponse(readFixture(t, "search.html"))
	if err != nil {
		t.Fatalf("正常结果页报错: %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("books = %d, want 2", len(books))
	}
}

// 没有 list-works、也没有提示页的普通页面按“无结果”处理，不再是 PARSE。
func TestParseSearchResponseEmptyUnknownPage(t *testing.T) {
	books, err := ParseSearchResponse(`<html><head><title>搜索结果</title></head><body><p>没有内容</p></body></html>`)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if len(books) != 0 {
		t.Fatalf("books = %d", len(books))
	}
}

func TestParseHintPageNotHint(t *testing.T) {
	if _, ok := ParseHintPage(`<html><head><title>正常页面</title></head></html>`); ok {
		t.Fatal("普通页面不应被识别成提示页")
	}
}

// HintError 给详情/章节列表复用：提示页→契约错误，普通页→nil，“无结果”页→nil。
func TestHintError(t *testing.T) {
	if err := HintError(`<html><head><title>正常页面</title></head><body>内容</body></html>`); err != nil {
		t.Fatalf("普通页面 HintError = %v", err)
	}
	if err := HintError(readFixture(t, "search_hint_none.html")); err != nil {
		t.Fatalf("“无相关内容”提示页 HintError = %v", err)
	}
	ratePage := `<html><head><title>爱听书 友情提示信息</title></head>` +
		`<body><p class = "error">搜索过于频繁，请稍后再试</p></body></html>`
	var ie *Error
	if err := HintError(ratePage); !errors.As(err, &ie) || ie.Code != "RATE" {
		t.Fatalf("频繁提示页 HintError = %v, want RATE", err)
	}
}

// 带 Referer 请求时，0 结果返回的是“正常结果页”（list-works 里只有广告 <ins>），
// 必须返回空列表 + nil，不能判 PARSE（真机 huyisi 报 INTERNAL 的根因）。
func TestParseSearchResponseEmptyResultPage(t *testing.T) {
	books, err := ParseSearchResponse(readFixture(t, "search_empty.html"))
	if err != nil {
		t.Fatalf("0 结果结果页不应报错: %v", err)
	}
	if len(books) != 0 {
		t.Fatalf("0 结果结果页应返回空列表，实际 %d 条（侧栏推荐不能算结果）", len(books))
	}
}

// 搜索结果只认 ul.list-works 内部；侧栏「热门推荐」的链接不能算结果。
func TestParseSearchResultsOnlyListWorks(t *testing.T) {
	html := readFixture(t, "search_empty.html")
	if got := ParseSearchResults(html); len(got) != 0 {
		t.Fatalf("0 结果页的侧栏链接被当成结果了: %+v", got)
	}
	// 反过来：有真实结果时也只取 list-works 里的 2 本（search.html 的侧栏同样有推荐）。
	if got := ParseSearchResults(readFixture(t, "search.html")); len(got) != 2 {
		t.Fatalf("search.html 结果数 = %d, want 2", len(got))
	}
}

func TestMP4DurationMs(t *testing.T) {
	// 构造 moov > mvhd（version 0，timescale=1000，duration=275858ms）。
	body := make([]byte, 20)
	binary.BigEndian.PutUint32(body[0:4], 0) // version + flags
	binary.BigEndian.PutUint32(body[4:8], 0)
	binary.BigEndian.PutUint32(body[8:12], 0)
	binary.BigEndian.PutUint32(body[12:16], 1000)
	binary.BigEndian.PutUint32(body[16:20], 275858)
	mvhd := box("mvhd", body)
	moov := box("moov", mvhd)
	got, err := MP4DurationMs(bytesReaderAt(moov), int64(len(moov)))
	if err != nil {
		t.Fatalf("MP4DurationMs 失败: %v", err)
	}
	if got != 275858 {
		t.Fatalf("durationMs = %d, want 275858", got)
	}

	// version 1（64 位 duration）
	body1 := make([]byte, 32)
	binary.BigEndian.PutUint32(body1[0:4], 1<<24) // version=1
	binary.BigEndian.PutUint32(body1[20:24], 48000)
	binary.BigEndian.PutUint64(body1[24:32], 48000*3)
	moov1 := box("moov", box("mvhd", body1))
	got1, err := MP4DurationMs(bytesReaderAt(moov1), int64(len(moov1)))
	if err != nil {
		t.Fatalf("version1 解析失败: %v", err)
	}
	if got1 != 3000 {
		t.Fatalf("version1 durationMs = %d, want 3000", got1)
	}

	// 没有 moov/mvhd
	if _, err := MP4DurationMs(bytesReaderAt([]byte("not an mp4")), 10); err == nil {
		t.Fatal("非 mp4 应该报错")
	}
}

func box(typ string, body []byte) []byte {
	out := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(body)))
	copy(out[4:8], typ)
	copy(out[8:], body)
	return out
}

// bytesReaderAt 让 []byte 满足 io.ReaderAt。
type sliceReaderAt struct{ b []byte }

func (s sliceReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(s.b)) {
		return 0, os.ErrClosed
	}
	n := copy(p, s.b[off:])
	if n < len(p) {
		return n, os.ErrClosed
	}
	return n, nil
}

func bytesReaderAt(b []byte) sliceReaderAt { return sliceReaderAt{b: b} }
