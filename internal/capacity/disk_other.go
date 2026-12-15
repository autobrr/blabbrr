//go:build !linux && !darwin

package capacity

import "os"

func diskSpace(string) (*int64, int64, error) { return nil, 0, nil }

func allocated(*os.File) int64 { return 0 }
