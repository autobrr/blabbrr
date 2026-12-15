//go:build linux || darwin

package capacity

import (
	"fmt"
	"os"
	"syscall"
)

func diskSpace(dir string) (*int64, int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return nil, 0, fmt.Errorf("read free space: %w", err)
	}
	block := uint64(stat.Bsize)
	return new(int64(stat.Bavail * block)), int64(block), nil
}

func allocated(file *os.File) int64 {
	info, err := file.Stat()
	if err != nil {
		return 0
	}
	return info.Sys().(*syscall.Stat_t).Blocks * 512
}
