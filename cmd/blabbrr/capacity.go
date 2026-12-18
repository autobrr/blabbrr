package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/capacity"
)

func (s settings) spaceLimits() (capacity.Limits, error) {
	var limits capacity.Limits
	for _, option := range []struct {
		key, value string
		target     *int64
	}{
		{"storage-budget", s.StorageBudget, &limits.Storage},
		{"storage-reserve", s.StorageReserve, &limits.Reserve},
		{"upload-budget", s.UploadBudget, &limits.Uploads},
	} {
		if option.value == "" {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(option.value), 10, 32)
		if err != nil {
			return capacity.Limits{}, fmt.Errorf("--%s must be a nonnegative whole number of MiB", option.key)
		}
		*option.target = int64(n) * megabyte
	}
	return limits, nil
}
