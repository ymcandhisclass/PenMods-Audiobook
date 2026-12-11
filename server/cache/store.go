// Package cache 管理本地音频缓存：<data>/cache/<bookid>/<cid>.m4a + index.json。
// 索引用 tmp+rename 原子写；下载先落 .part，校验 ftyp / 大小 / mvhd 时长后再改名。
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"itingshu-server/itingshu"
)

const (
	// MinFreeBytes 是写入前要求的最小剩余空间（契约要求 <200MB 返回 DISK）。
	MinFreeBytes = 200 << 20
	// MinAudioBytes 是合法音频的最小体积（<10KB 视为错误页/空文件）。
	MinAudioBytes = 10 << 10
	// MaxAudioBytes 是单章音频的硬上限，防止异常响应写爆分区。
	MaxAudioBytes = 256 << 20

	indexName = "index.json"
	indexTemp = "index.json.tmp"
)

// 缓存相关错误（API 层映射成契约错误码）。
var (
	ErrDisk     = errors.New("磁盘空间不足")
	ErrCorrupt  = errors.New("下载内容不是有效音频")
	ErrTooSmall = errors.New("下载内容过小，疑似错误页")
	ErrLimit    = errors.New("缓存已达上限")
)

// Item 对应契约里的 CacheItem。
type Item struct {
	BookID     string `json:"bookid"`
	BookTitle  string `json:"bookTitle"`
	CID        string `json:"cid"`
	Title      string `json:"title"`
	Seq        int    `json:"seq"`
	SizeBytes  int64  `json:"sizeBytes"`
	DurationMs int64  `json:"durationMs"`
	MtimeMs    int64  `json:"mtimeMs"`
	Path       string `json:"path"`
}

// indexFile 是 index.json 的磁盘结构。
type indexFile struct {
	Version int    `json:"version"`
	Items   []Item `json:"items"`
}

// AudioFetcher 是下载音频所需的最小依赖（由 itingshu.Client 实现）。
type AudioFetcher interface {
	DownloadAudio(ctx context.Context, audioURL string, w io.Writer, progress func(received, total int64)) (int64, error)
}

// DownloadRequest 是一次缓存下载请求。
type DownloadRequest struct {
	BookID     string
	BookTitle  string
	CID        string
	Title      string
	Seq        int
	AudioURL   string
	LimitBytes int64 // >0 时校验缓存上限
}

// Store 是缓存仓库。
type Store struct {
	dir string

	mu    sync.Mutex
	items map[string]Item // key: bookid + "/" + cid

	sem chan struct{} // 下载并发 ≤2
}

// Open 打开（或创建）缓存目录并载入索引。
func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("缓存目录不能为空")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建缓存目录失败: %w", err)
	}
	s := &Store{
		dir:   dir,
		items: make(map[string]Item),
		sem:   make(chan struct{}, 2),
	}
	data, err := os.ReadFile(filepath.Join(dir, indexName))
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, fmt.Errorf("读取缓存索引失败: %w", err)
	}
	var idx indexFile
	if err := json.Unmarshal(data, &idx); err != nil {
		// 索引损坏不影响播放已缓存文件：保留一份 .bad 备份后重建。
		_ = os.WriteFile(filepath.Join(dir, indexName+".bad"), data, 0o644)
		return s, nil
	}
	for _, it := range idx.Items {
		if it.BookID == "" || it.CID == "" {
			continue
		}
		// 只收索引里有、磁盘上也还在的条目。
		if _, err := os.Stat(it.Path); err != nil {
			continue
		}
		s.items[key(it.BookID, it.CID)] = it
	}
	return s, nil
}

// Dir 返回缓存根目录。
func (s *Store) Dir() string { return s.dir }

func key(bookid, cid string) string { return bookid + "/" + cid }

// Path 返回某章缓存文件的绝对路径。
func (s *Store) Path(bookid, cid string) string {
	return filepath.Join(s.dir, bookid, cid+".m4a")
}

// List 返回按书名/集数排序的缓存条目。
func (s *Store) List() []Item {
	s.mu.Lock()
	out := make([]Item, 0, len(s.items))
	for _, it := range s.items {
		out = append(out, it)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].BookTitle != out[j].BookTitle {
			return out[i].BookTitle < out[j].BookTitle
		}
		if out[i].Seq != out[j].Seq {
			return out[i].Seq < out[j].Seq
		}
		return out[i].CID < out[j].CID
	})
	return out
}

// Get 查某章是否已缓存。
func (s *Store) Get(bookid, cid string) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[key(bookid, cid)]
	return it, ok
}

// TotalBytes 返回缓存总占用。
func (s *Store) TotalBytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var total int64
	for _, it := range s.items {
		total += it.SizeBytes
	}
	return total
}

// FreeBytes 返回数据分区剩余字节。
func (s *Store) FreeBytes() int64 {
	free, err := freeDiskBytes(s.dir)
	if err != nil {
		return 0
	}
	return free
}

// Acquire 占一个下载槽（并发 ≤2）。
func (s *Store) Acquire() { s.sem <- struct{}{} }

// Release 释放下载槽。
func (s *Store) Release() { <-s.sem }

// Download 下载并落盘一章：.part → 校验 → rename → 更新索引。
// 调用方负责先把 .part 的进度回调接到任务表上。
func (s *Store) Download(ctx context.Context, f AudioFetcher, req DownloadRequest, progress func(received, total int64)) (Item, error) {
	if req.AudioURL == "" {
		return Item{}, errors.New("音频地址为空")
	}
	s.Acquire()
	defer s.Release()

	if free, err := freeDiskBytes(s.dir); err == nil && free < MinFreeBytes {
		return Item{}, ErrDisk
	}
	bookDir := filepath.Join(s.dir, req.BookID)
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		return Item{}, fmt.Errorf("创建分集目录失败: %w", err)
	}
	finalPath := s.Path(req.BookID, req.CID)
	partPath := finalPath + ".part"

	// 同名旧文件先删，避免 rename 失败或残留。
	_ = os.Remove(partPath)

	file, err := os.Create(partPath)
	if err != nil {
		return Item{}, fmt.Errorf("创建临时文件失败: %w", err)
	}
	written, dlErr := f.DownloadAudio(ctx, req.AudioURL, file, progress)
	closeErr := file.Close()
	if dlErr != nil {
		_ = os.Remove(partPath)
		return Item{}, dlErr
	}
	if closeErr != nil {
		_ = os.Remove(partPath)
		return Item{}, fmt.Errorf("写入缓存失败: %w", closeErr)
	}
	if written < MinAudioBytes {
		_ = os.Remove(partPath)
		return Item{}, ErrTooSmall
	}
	if written > MaxAudioBytes {
		_ = os.Remove(partPath)
		return Item{}, ErrCorrupt
	}
	durationMs, err := validateAudioFile(partPath)
	if err != nil {
		_ = os.Remove(partPath)
		return Item{}, err
	}
	if req.LimitBytes > 0 {
		s.mu.Lock()
		var other int64
		for k, it := range s.items {
			if k != key(req.BookID, req.CID) {
				other += it.SizeBytes
			}
		}
		s.mu.Unlock()
		if other+written > req.LimitBytes {
			_ = os.Remove(partPath)
			return Item{}, ErrLimit
		}
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return Item{}, fmt.Errorf("落盘失败: %w", err)
	}
	info, err := os.Stat(finalPath)
	if err != nil {
		return Item{}, err
	}
	item := Item{
		BookID:     req.BookID,
		BookTitle:  req.BookTitle,
		CID:        req.CID,
		Title:      req.Title,
		Seq:        req.Seq,
		SizeBytes:  info.Size(),
		DurationMs: durationMs,
		MtimeMs:    info.ModTime().UnixMilli(),
		Path:       finalPath,
	}
	if err := s.Add(item); err != nil {
		return Item{}, err
	}
	return item, nil
}

// validateAudioFile 校验 ftyp 头 + mvhd 时长。
func validateAudioFile(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	head := make([]byte, 12)
	if _, err := io.ReadFull(f, head); err != nil {
		return 0, ErrCorrupt
	}
	if string(head[4:8]) != "ftyp" {
		return 0, ErrCorrupt
	}
	durationMs, err := itingshu.MP4DurationMs(f, info.Size())
	if err != nil || durationMs <= 0 {
		return 0, ErrCorrupt
	}
	return durationMs, nil
}

// Add 把条目写入内存索引并原子落盘。
func (s *Store) Add(item Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[key(item.BookID, item.CID)] = item
	return s.saveLocked()
}

// saveLocked 原子写 index.json（tmp + rename）。调用方必须持有 s.mu。
func (s *Store) saveLocked() error {
	items := make([]Item, 0, len(s.items))
	for _, it := range s.items {
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].BookID != items[j].BookID {
			return items[i].BookID < items[j].BookID
		}
		return items[i].Seq < items[j].Seq
	})
	data, err := json.Marshal(indexFile{Version: 1, Items: items})
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, indexTemp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, indexName))
}

// Delete 删单章，返回删除数量（0 或 1）。
func (s *Store) Delete(bookid, cid string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(bookid, cid)
	it, ok := s.items[k]
	if !ok {
		return 0, nil
	}
	if err := os.Remove(it.Path); err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	delete(s.items, k)
	s.removeEmptyBookDirLocked(bookid)
	if err := s.saveLocked(); err != nil {
		return 0, err
	}
	return 1, nil
}

// DeleteBook 删整册，返回删除数量。
func (s *Store) DeleteBook(bookid string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, it := range s.items {
		if it.BookID != bookid {
			continue
		}
		if err := os.Remove(it.Path); err != nil && !os.IsNotExist(err) {
			return n, err
		}
		delete(s.items, k)
		n++
	}
	s.removeEmptyBookDirLocked(bookid)
	if n > 0 {
		if err := s.saveLocked(); err != nil {
			return n, err
		}
	}
	return n, nil
}

// DeleteAll 清空缓存，返回删除数量。
func (s *Store) DeleteAll() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, it := range s.items {
		if err := os.Remove(it.Path); err != nil && !os.IsNotExist(err) {
			return n, err
		}
		delete(s.items, k)
		n++
	}
	// 顺便清掉空目录与残留 .part。
	entries, err := os.ReadDir(s.dir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				_ = os.RemoveAll(filepath.Join(s.dir, e.Name()))
			} else if strings.HasSuffix(e.Name(), ".part") {
				_ = os.Remove(filepath.Join(s.dir, e.Name()))
			}
		}
	}
	if err := s.saveLocked(); err != nil {
		return n, err
	}
	return n, nil
}

// removeEmptyBookDirLocked 删除空的分集目录。调用方必须持有 s.mu。
func (s *Store) removeEmptyBookDirLocked(bookid string) {
	dir := filepath.Join(s.dir, bookid)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) > 0 {
		return
	}
	_ = os.Remove(dir)
}

// TouchIndex 触发一次原子索引写（自测 / 修复用）。
func (s *Store) TouchIndex() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

// Age 返回条目建索引的时间（供调试/排序用）。
func (it Item) Age() time.Duration {
	return time.Since(time.UnixMilli(it.MtimeMs))
}
