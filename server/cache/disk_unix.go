//go:build !windows

package cache

import "syscall"

// freeDiskBytes 取目标路径所在文件系统的可用字节数（linux/arm64 设备走这里）。
func freeDiskBytes(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	// Bavail 是普通用户可用块数，Bsize 是块大小。
	return int64(st.Bavail) * int64(st.Bsize), nil
}
