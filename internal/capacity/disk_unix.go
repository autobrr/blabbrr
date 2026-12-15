//go:build linux || darwin

package capacity

import (
	"fmt"
	"syscall"
)

func Free(dir string) (*int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return nil, fmt.Errorf("read free space: %w", err)
	}
	available := int64(stat.Bavail * uint64(stat.Bsize))
	return &available, nil
}
