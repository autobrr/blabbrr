package main

import (
	"testing"
)

func TestHistoryCompressionIsOptional(t *testing.T) {
	for _, off := range []string{"", "off"} {
		if options, err := compressionOptions(off); err != nil || options != nil {
			t.Fatalf("enabled by %q", off)
		}
	}
	for _, mode := range []string{"announce", "all"} {
		options, err := compressionOptions(mode)
		if err != nil || options == nil || options.All != (mode == "all") || options.Days != 7 || options.Recent != 2048 || options.AnnounceSource == nil {
			t.Fatalf("%s: %+v %v", mode, options, err)
		}
	}
	if _, err := compressionOptions("maybe"); err == nil {
		t.Fatal("accepted invalid mode")
	}
	if result, err := runBlabbrr(t, "", "serve", "--data-dir", t.TempDir(), "--history-compression", "unknown"); err == nil || err.Error() != "--history-compression must be off, announce or all" {
		t.Fatalf("unexpected result %q: %v", result, err)
	}
}
