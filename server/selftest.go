package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"itingshu-server/cache"
	"itingshu-server/itingshu"
)

// selftestReport 是 `server -selftest -kw 蛇小钰` 打印的 JSON 报告。
type selftestReport struct {
	OK        bool              `json:"ok"`
	Version   string            `json:"version"`
	Keyword   string            `json:"keyword"`
	ElapsedMs int64             `json:"elapsedMs"`
	Search    *selftestSearch   `json:"search,omitempty"`
	Book      *selftestBook     `json:"book,omitempty"`
	Chapters  *selftestChapters `json:"chapters,omitempty"`
	Audio     *selftestAudio    `json:"audio,omitempty"`
	Error     string            `json:"error,omitempty"`
	FailedAt  string            `json:"failedAt,omitempty"`
	// 取址失败时的现场证据：播放页原文落盘路径 + 解析出的 meta / 所有 _c 变体。
	PlayPageDump string            `json:"playPageDump,omitempty"`
	PlayPageMeta *selftestPlayMeta `json:"playPageMeta,omitempty"`
}

// selftestPlayMeta 是取址失败时记录的播放页 meta 现场。
type selftestPlayMeta struct {
	NovelID      string   `json:"novelid"`
	ChapterID    string   `json:"chapterid"`
	Salt         string   `json:"salt"`
	SaltVariants []string `json:"saltVariants"`
	Bytes        int      `json:"bytes"`
}

type selftestSearch struct {
	Results     int    `json:"results"`
	FirstBookID string `json:"firstBookId"`
	FirstTitle  string `json:"firstTitle"`
}

type selftestBook struct {
	BookID   string `json:"bookid"`
	Title    string `json:"title"`
	Author   string `json:"author"`
	Category string `json:"category"`
	Episodes string `json:"episodes"`
	IntroLen int    `json:"introLen"`
}

type selftestChapters struct {
	Page       int    `json:"page"`
	Count      int    `json:"count"`
	TotalPages int    `json:"totalPages"`
	FirstCID   string `json:"firstCid"`
	FirstTitle string `json:"firstTitle"`
	FirstURL   string `json:"firstUrl"`
}

type selftestAudio struct {
	Host       string `json:"host"`
	Name       string `json:"name"`
	NextURL    string `json:"nextUrl"`
	Bytes      int64  `json:"bytes"`
	DurationMs int64  `json:"durationMs"`
}

// runSelftest 真实串联：首页预热 → 搜索 → 书籍 → 章节 → 取址 → 下载一章到临时目录。
// 下载文件用完即删，不写进设备缓存。报告打到 stdout（手动跑，不是常驻服务的管道）。
func runSelftest(dataDir, kw string) int {
	start := time.Now()
	report := selftestReport{Version: version, Keyword: kw}

	finish := func(step string, err error) int {
		report.ElapsedMs = time.Since(start).Milliseconds()
		if err != nil {
			report.OK = false
			report.FailedAt = step
			report.Error = err.Error()
		} else {
			report.OK = true
		}
		out, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(out))
		if err != nil {
			return 1
		}
		return 0
	}

	fmt.Fprintf(os.Stderr, "==> selftest 开始（kw=%s）\n", kw)
	client := itingshu.NewClient(itingshu.Options{
		Interval: 2000 * time.Millisecond,
		Logf: func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "    [site] "+format+"\n", args...)
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	fmt.Fprintln(os.Stderr, "==> 1/5 预热 cookie")
	if err := client.Warmup(ctx); err != nil {
		// 预热只是拿 visitor_id / server_session_*，失败不阻断：后续页面请求会自己建立会话。
		fmt.Fprintf(os.Stderr, "    [warn] 预热失败（继续）: %v\n", err)
	}

	fmt.Fprintf(os.Stderr, "==> 2/5 搜索 %q\n", kw)
	var books []itingshu.Book
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		books, err = client.Search(ctx, kw)
		if err == nil {
			break
		}
		if !itingshu.IsCode(err, "WAF") || attempt == 2 {
			return finish("search", err)
		}
		fmt.Fprintln(os.Stderr, "    [warn] 搜索被 WAF 拦截，冷却后重试")
	}
	if len(books) == 0 {
		return finish("search", fmt.Errorf("搜索 %q 没有结果", kw))
	}
	report.Search = &selftestSearch{Results: len(books), FirstBookID: books[0].BookID, FirstTitle: books[0].Title}
	fmt.Fprintf(os.Stderr, "    搜索结果 %d 条，首本: %s (%s)\n", len(books), books[0].Title, books[0].BookID)

	fmt.Fprintln(os.Stderr, "==> 3/5 书籍详情 + 章节列表")
	var book itingshu.Book
	var chapters []itingshu.Chapter
	var totalPages int
	for attempt := 0; attempt < 3; attempt++ {
		book, chapters, totalPages, err = client.Book(ctx, books[0].BookID, 1)
		if err == nil {
			break
		}
		if !itingshu.IsCode(err, "WAF") || attempt == 2 {
			return finish("book", err)
		}
		fmt.Fprintln(os.Stderr, "    [warn] 书籍页被 WAF 拦截，冷却后重试")
	}
	if len(chapters) == 0 {
		return finish("book", fmt.Errorf("book %s 第 1 页没有章节", books[0].BookID))
	}
	report.Book = &selftestBook{
		BookID: book.BookID, Title: book.Title, Author: book.Author,
		Category: book.Category, Episodes: book.Episodes, IntroLen: len([]rune(book.Intro)),
	}
	report.Chapters = &selftestChapters{
		Page: 1, Count: len(chapters), TotalPages: totalPages,
		FirstCID: chapters[0].CID, FirstTitle: chapters[0].Title, FirstURL: chapters[0].URL,
	}
	fmt.Fprintf(os.Stderr, "    《%s》%s / %d 页，本页 %d 章\n", book.Title, book.Author, totalPages, len(chapters))

	fmt.Fprintln(os.Stderr, "==> 4/5 取音频地址（移动站 readplay）")
	audio, err := client.Audio(ctx, chapters[0].URL)
	if err != nil {
		// 把播放页原文与 meta 现场留下，避免为了诊断再刷一次站点。
		if page := client.LastPlayPage(); len(page) > 0 {
			dump := filepath.Join(dataDir, "selftest-play.html")
			if werr := os.WriteFile(dump, page, 0o644); werr == nil {
				report.PlayPageDump = dump
			}
			if pm, perr := itingshu.ParsePlayMeta(string(page)); perr == nil {
				report.PlayPageMeta = &selftestPlayMeta{
					NovelID:      pm.NovelID,
					ChapterID:    pm.ChapterID,
					Salt:         pm.Salt,
					SaltVariants: itingshu.SaltVariants(string(page)),
					Bytes:        len(page),
				}
			}
		}
		return finish("audio", err)
	}
	host := ""
	if u, perr := url.Parse(audio.AudioURL); perr == nil {
		host = u.Host
	}
	fmt.Fprintf(os.Stderr, "    音频主机: %s\n", host)

	fmt.Fprintln(os.Stderr, "==> 5/5 下载一章（带 ftyp/mvhd 校验，临时目录）")
	// 临时目录放在 data 根下，保证设备上也可写；跑完立刻删掉。
	tmpDir, err := os.MkdirTemp(dataDir, ".selftest-*")
	if err != nil {
		return finish("download", err)
	}
	defer os.RemoveAll(tmpDir)
	store, err := cache.Open(tmpDir)
	if err != nil {
		return finish("download", err)
	}
	item, err := store.Download(ctx, client, cache.DownloadRequest{
		BookID:    book.BookID,
		BookTitle: book.Title,
		CID:       chapters[0].CID,
		Title:     chapters[0].Title,
		Seq:       chapters[0].Seq,
		AudioURL:  audio.AudioURL,
	}, func(received, total int64) {
		if total > 0 && received == total {
			fmt.Fprintf(os.Stderr, "    下载完成 %d 字节\n", received)
		}
	})
	if err != nil {
		return finish("download", err)
	}
	report.Audio = &selftestAudio{
		Host: host, Name: audio.Name, NextURL: audio.Next.URL,
		Bytes: item.SizeBytes, DurationMs: item.DurationMs,
	}
	// 注意：这里的 84103 ms 是 mvhd 里的**音频时长**，不是本次自测耗时；
	// 自测耗时看 stdout JSON 的 elapsedMs。
	fmt.Fprintf(os.Stderr, "==> 全部通过：%d 字节，音频时长 %d ms\n", item.SizeBytes, item.DurationMs)
	return finish("", nil)
}
