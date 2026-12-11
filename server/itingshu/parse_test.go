package itingshu

import (
	"encoding/binary"
	"encoding/json"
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
