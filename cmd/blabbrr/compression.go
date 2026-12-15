package main

import (
	"errors"

	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/presets"
)

func compressionOptions(mode string) (*history.CompactOptions, error) {
	switch mode {
	case "", "off":
		return nil, nil
	case "announce", "all":
		return &history.CompactOptions{Days: 7, Recent: 2048, All: mode == "all", AnnounceSource: presets.AnnounceSource}, nil
	default:
		return nil, errors.New("--history-compression must be off, announce or all")
	}
}
