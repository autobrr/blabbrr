package main

import (
	"errors"

	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/presets"
)

func compressionOptions(mode string) (*history.CompactOptions, error) {
	switch mode {
	case "off":
		return nil, nil
	case "", "announce", "all":
		return &history.CompactOptions{Days: history.DefaultCompressionDays, Recent: history.DefaultRecentMessages, All: mode != "announce", AnnounceSource: presets.AnnounceSource}, nil
	default:
		return nil, errors.New("--history-compression must be off, announce or all")
	}
}
