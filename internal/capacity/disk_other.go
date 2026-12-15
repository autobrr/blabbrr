//go:build !linux && !darwin

package capacity

func Free(string) (*int64, error) { return nil, nil }
