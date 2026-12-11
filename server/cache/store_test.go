package cache

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeM4A 造一个结构合法的 m4a：ftyp + free(填充) + moov>mvhd。
func makeM4A(t *testing.T, durationMs uint32, totalSize int) []byte {
	t.Helper()
	ftypBody := append([]byte("M4A \x00\x00\x00\x00mp42isommp42"), make([]byte, 8)...)
	ftyp := box("ftyp", ftypBody)
	mvhd := box("mvhd", func() []byte {
		body := make([]byte, 20)
		binary.BigEndian.PutUint32(body[12:16], 1000) // timescale
		binary.BigEndian.PutUint32(body[16:20], durationMs)
		return body
	}())
	moov := box("moov", mvhd)
	padding := totalSize - len(ftyp) - len(moov)
	if padding < 8 {
		padding = 8
	}
	padBody := make([]byte, padding-8)
	out := append(append(ftyp, box("free", padBody)...), moov...)
	return out
}

func box(typ string, body []byte) []byte {
	out := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(body)))
	copy(out[4:8], typ)
	copy(out[8:], body)
	return out
}

type fakeFetcher struct {
	data []byte
	err  error
}

func (f fakeFetcher) DownloadAudio(_ context.Context, _ string, w io.Writer, progress func(int64, int64)) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	n, err := w.Write(f.data)
	if progress != nil {
		progress(int64(n), int64(len(f.data)))
	}
	return int64(n), err
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cache")
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	return s
}

func TestDownloadWritesFileAndIndex(t *testing.T) {
	s := newTestStore(t)
	audio := makeM4A(t, 275858, 20<<10)
	item, err := s.Download(context.Background(), fakeFetcher{data: audio}, DownloadRequest{
		BookID: "31402", BookTitle: "蛇小钰之天青破晓", CID: "204803",
		Title: "第1集", Seq: 1, AudioURL: "https://mp3hs.audio3.top/x.m4a",
	}, nil)
	if err != nil {
		t.Fatalf("Download 失败: %v", err)
	}
	if item.SizeBytes != int64(len(audio)) {
		t.Fatalf("sizeBytes = %d, want %d", item.SizeBytes, len(audio))
	}
	if item.DurationMs != 275858 {
		t.Fatalf("durationMs = %d, want 275858", item.DurationMs)
	}
	if _, err := os.Stat(item.Path); err != nil {
		t.Fatalf("缓存文件不存在: %v", err)
	}
	if _, err := os.Stat(item.Path + ".part"); err == nil {
		t.Fatal(".part 应该已被 rename 掉")
	}
	// index.json 内容正确且没有残留 tmp
	raw, err := os.ReadFile(filepath.Join(s.Dir(), indexName))
	if err != nil {
		t.Fatalf("读 index.json 失败: %v", err)
	}
	var idx indexFile
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatalf("index.json 非法: %v", err)
	}
	if len(idx.Items) != 1 || idx.Items[0].CID != "204803" {
		t.Fatalf("index 内容错误: %+v", idx.Items)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), indexTemp)); err == nil {
		t.Fatal("index.json.tmp 不应残留")
	}
	// 重开 store 能恢复索引
	s2, err := Open(s.Dir())
	if err != nil {
		t.Fatalf("重开失败: %v", err)
	}
	if _, ok := s2.Get("31402", "204803"); !ok {
		t.Fatal("重开后索引里没有条目")
	}
	if got := s2.TotalBytes(); got != int64(len(audio)) {
		t.Fatalf("TotalBytes = %d", got)
	}
}

func TestDownloadRejectsTooSmall(t *testing.T) {
	s := newTestStore(t)
	_, err := s.Download(context.Background(), fakeFetcher{data: make([]byte, 4096)}, DownloadRequest{
		BookID: "1", CID: "2", AudioURL: "https://x/y.m4a",
	}, nil)
	if !errors.Is(err, ErrTooSmall) {
		t.Fatalf("err = %v, want ErrTooSmall", err)
	}
	assertNoPart(t, s)
}

func TestDownloadRejectsNonFTYP(t *testing.T) {
	s := newTestStore(t)
	_, err := s.Download(context.Background(), fakeFetcher{data: make([]byte, 20<<10)}, DownloadRequest{
		BookID: "1", CID: "2", AudioURL: "https://x/y.m4a",
	}, nil)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt", err)
	}
	assertNoPart(t, s)
}

func TestDownloadEnforcesCacheLimit(t *testing.T) {
	s := newTestStore(t)
	audio := makeM4A(t, 1000, 20<<10)
	_, err := s.Download(context.Background(), fakeFetcher{data: audio}, DownloadRequest{
		BookID: "1", CID: "2", AudioURL: "https://x/y.m4a", LimitBytes: 10 << 10,
	}, nil)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
	assertNoPart(t, s)
}

func TestDownloadPropagatesFetcherError(t *testing.T) {
	s := newTestStore(t)
	boom := errors.New("网络断了")
	_, err := s.Download(context.Background(), fakeFetcher{err: boom}, DownloadRequest{
		BookID: "1", CID: "2", AudioURL: "https://x/y.m4a",
	}, nil)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

func TestDeleteSingleBookAndAll(t *testing.T) {
	s := newTestStore(t)
	audio := makeM4A(t, 3000, 20<<10)
	add := func(book, cid string, seq int) {
		t.Helper()
		if _, err := s.Download(context.Background(), fakeFetcher{data: audio}, DownloadRequest{
			BookID: book, BookTitle: "书" + book, CID: cid, Title: "第" + cid + "集",
			Seq: seq, AudioURL: "https://x/y.m4a",
		}, nil); err != nil {
			t.Fatalf("准备数据失败: %v", err)
		}
	}
	add("1", "11", 1)
	add("1", "12", 2)
	add("2", "21", 1)

	if n, err := s.Delete("1", "11"); err != nil || n != 1 {
		t.Fatalf("Delete = %d, %v", n, err)
	}
	if _, ok := s.Get("1", "11"); ok {
		t.Fatal("删除后仍在索引里")
	}
	if n, err := s.DeleteBook("1"); err != nil || n != 1 {
		t.Fatalf("DeleteBook = %d, %v", n, err)
	}
	if n, err := s.DeleteAll(); err != nil || n != 1 {
		t.Fatalf("DeleteAll = %d, %v", n, err)
	}
	if items := s.List(); len(items) != 0 {
		t.Fatalf("清空后还有 %d 条", len(items))
	}
	// 清空后 index.json 仍在且合法
	raw, err := os.ReadFile(filepath.Join(s.Dir(), indexName))
	if err != nil {
		t.Fatalf("清空后 index.json 丢失: %v", err)
	}
	if !strings.Contains(string(raw), `"items":[]`) {
		t.Fatalf("index.json = %s", raw)
	}
}

func TestOpenRecoversFromCorruptIndex(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, indexName), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("索引损坏时 Open 应该恢复: %v", err)
	}
	if len(s.List()) != 0 {
		t.Fatal("损坏索引不应该有条目")
	}
	if _, err := os.Stat(filepath.Join(dir, indexName+".bad")); err != nil {
		t.Fatal("应该留下 .bad 备份")
	}
}

func TestOpenDropsMissingFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	item := Item{BookID: "1", CID: "2", Path: filepath.Join(dir, "1", "2.m4a"), SizeBytes: 123}
	if err := s.Add(item); err != nil {
		t.Fatal(err)
	}
	// 删掉文件后重开，索引里不该再有它
	if err := os.Remove(item.Path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Get("1", "2"); ok {
		t.Fatal("文件已删除的条目不应被载入")
	}
}

func assertNoPart(t *testing.T, s *Store) {
	t.Helper()
	entries, err := os.ReadDir(s.Dir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".part") {
			t.Fatalf("残留 .part 文件: %s", e.Name())
		}
	}
}
