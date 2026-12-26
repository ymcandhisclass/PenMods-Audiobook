package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// settings 对应契约里 /api/settings 的 settings 对象。
type settings struct {
	Node              int `json:"node"`
	CacheLimitMB      int `json:"cacheLimitMB"`
	RequestIntervalMs int `json:"requestIntervalMs"`
	// PreferCache 为 true 时，未缓存章节默认「先缓存到本地再播放」（跳过流式）；
	// false（默认）则流式优先、失败再回退缓存。
	PreferCache bool   `json:"preferCache"`
	Version     string `json:"version"`
	SiteStatus  string `json:"siteStatus"`
}

// settingsStore 负责 <data>/data/settings.json 的读写。
type settingsStore struct {
	path string
	mu   sync.Mutex
	cur  settings
}

func defaultSettings() settings {
	return settings{
		Node:              1,
		CacheLimitMB:      1024,
		RequestIntervalMs: 1200,
		PreferCache:       false,
		Version:           version,
		SiteStatus:        "ok",
	}
}

// openSettings 载入设置；文件缺失或损坏时用默认值（损坏的会留 .bad 备份）。
func openSettings(dataDir string) *settingsStore {
	s := &settingsStore{
		path: filepath.Join(dataDir, "data", "settings.json"),
		cur:  defaultSettings(),
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	data, err := os.ReadFile(s.path)
	if err != nil {
		return s
	}
	var loaded settings
	if err := json.Unmarshal(data, &loaded); err != nil {
		_ = os.WriteFile(s.path+".bad", data, 0o644)
		return s
	}
	if err := loaded.validate(); err == nil {
		s.cur = loaded
	}
	s.cur.Version = version
	return s
}

// get 返回当前设置的副本，version/siteStatus 用运行时的值覆盖。
func (s *settingsStore) get() settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.cur
	out.Version = version
	return out
}

// apply 应用一次部分更新并持久化。
func (s *settingsStore) apply(patch settingsPatch) (settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cur
	if patch.Node != nil {
		next.Node = *patch.Node
	}
	if patch.CacheLimitMB != nil {
		next.CacheLimitMB = *patch.CacheLimitMB
	}
	if patch.RequestIntervalMs != nil {
		next.RequestIntervalMs = *patch.RequestIntervalMs
	}
	if patch.PreferCache != nil {
		next.PreferCache = *patch.PreferCache
	}
	if err := next.validate(); err != nil {
		return s.cur, err
	}
	next.Version = version
	if err := writeJSONAtomic(s.path, next); err != nil {
		return s.cur, fmt.Errorf("保存设置失败: %w", err)
	}
	s.cur = next
	return next, nil
}

// validate 校验取值范围（契约：node 1..4 / cacheLimitMB 256..8192 / interval 500..5000）。
func (st settings) validate() error {
	if st.Node < 1 || st.Node > 4 {
		return errors.New("node 必须在 1..4 之间")
	}
	if st.CacheLimitMB < 256 || st.CacheLimitMB > 8192 {
		return errors.New("cacheLimitMB 必须在 256..8192 之间")
	}
	if st.RequestIntervalMs < 500 || st.RequestIntervalMs > 5000 {
		return errors.New("requestIntervalMs 必须在 500..5000 之间")
	}
	return nil
}

// settingsPatch 是 POST /api/settings 的请求体，字段可缺省。
type settingsPatch struct {
	Node              *int  `json:"node"`
	CacheLimitMB      *int  `json:"cacheLimitMB"`
	RequestIntervalMs *int  `json:"requestIntervalMs"`
	PreferCache       *bool `json:"preferCache"`
}

// writeJSONAtomic 先写 .tmp 再 rename，避免掉电留下半个文件。
func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
