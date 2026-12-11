package itingshu

import (
	"encoding/binary"
	"errors"
	"io"
)

// ErrNoMVHD 表示 mp4 里找不到 moov/mvhd（不是可播放的 m4a）。
var ErrNoMVHD = errors.New("mp4: 未找到 mvhd box")

// MP4DurationMs 解析 mp4/m4a 的时长（毫秒）。
// 只读 container box 头，遍历 top-level box 找 moov，再遍历 moov 的子 box 找 mvhd；
// 支持 version 0（32 位）与 version 1（64 位）。
func MP4DurationMs(r io.ReaderAt, size int64) (int64, error) {
	moovOff, moovSize, ok := findBox(r, size, 0, size, "moov")
	if !ok {
		return 0, ErrNoMVHD
	}
	mvhdOff, mvhdSize, ok := findBox(r, size, moovOff+8, moovOff+moovSize, "mvhd")
	if !ok || mvhdSize < 24 {
		return 0, ErrNoMVHD
	}
	// mvhd: size(4) type(4) version(1) flags(3) ...
	head := make([]byte, 32)
	bodyOff := mvhdOff + 8
	var ver [1]byte
	if _, err := r.ReadAt(ver[:], bodyOff); err != nil {
		return 0, ErrNoMVHD
	}
	if ver[0] == 1 {
		// creation(8) modification(8) timescale(4) duration(8)
		if bodyOff+32 > size {
			return 0, ErrNoMVHD
		}
		if _, err := r.ReadAt(head[:32], bodyOff); err != nil {
			return 0, ErrNoMVHD
		}
		timescale := binary.BigEndian.Uint32(head[20:24])
		duration := binary.BigEndian.Uint64(head[24:32])
		return durationToMs(timescale, duration), nil
	}
	// version 0: creation(4) modification(4) timescale(4) duration(4)
	if bodyOff+20 > size {
		return 0, ErrNoMVHD
	}
	if _, err := r.ReadAt(head[:20], bodyOff); err != nil {
		return 0, ErrNoMVHD
	}
	timescale := binary.BigEndian.Uint32(head[12:16])
	duration := uint64(binary.BigEndian.Uint32(head[16:20]))
	return durationToMs(timescale, duration), nil
}

func durationToMs(timescale uint32, duration uint64) int64 {
	if timescale == 0 {
		return 0
	}
	return int64(duration * 1000 / uint64(timescale))
}

// findBox 在 [start,end) 范围内顺序扫描 box，返回目标 box 的偏移与总长度。
func findBox(r io.ReaderAt, fileSize, start, end int64, name string) (int64, int64, bool) {
	if start < 0 || end > fileSize || end <= start {
		return 0, 0, false
	}
	var hdr [16]byte
	off := start
	for off+8 <= end {
		if _, err := r.ReadAt(hdr[:8], off); err != nil {
			return 0, 0, false
		}
		boxSize := int64(binary.BigEndian.Uint32(hdr[0:4]))
		typ := string(hdr[4:8])
		hdrLen := int64(8)
		if boxSize == 1 {
			// 64 位 largesize
			if _, err := r.ReadAt(hdr[8:16], off+8); err != nil {
				return 0, 0, false
			}
			boxSize = int64(binary.BigEndian.Uint64(hdr[8:16]))
			hdrLen = 16
		} else if boxSize == 0 {
			boxSize = end - off
		}
		if boxSize < hdrLen || off+boxSize > end {
			return 0, 0, false
		}
		if typ == name {
			return off, boxSize, true
		}
		off += boxSize
	}
	return 0, 0, false
}
