package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/replies"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestDemoHistoryIsStandaloneAndRequiresANewDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "seed")
	const address = "127.0.0.1:16710"
	if err := createDemoHistory(t.Context(), dir, address, "silt", 51, false); err != nil {
		t.Fatal(err)
	}
	if err := createDemoHistory(t.Context(), dir, address, "other", 1, false); !errors.Is(err, os.ErrExist) {
		t.Fatalf("reused an existing directory: %v", err)
	}

	// Each simulator gets a private copy of the closed database and its demo key.
	copyDir := t.TempDir()
	root, err := os.OpenRoot(copyDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, file := range []string{databaseName, history.KeyFileName} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(t.Context(), filepath.Join(copyDir, databaseName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	networks, err := store.Networks(t.Context())
	if err != nil || len(networks) != 1 || networks[0].Config.Address != address || networks[0].Config.Nick != "silt" {
		t.Fatalf("unexpected simulator network in copy: %v", err)
	}
	secrets := networks[0].Config.Secrets
	if secrets.AccountPassword != demoAccountPass || secrets.InviteSecrets["irc_key"] != demoInviteKey {
		t.Fatal("the copied simulator cannot read its own login and invite key")
	}
	if head, err := store.Reader().Head(t.Context()); err != nil || head != 51 {
		t.Fatalf("got head %d, want all 51 messages: %v", head, err)
	}
}

func TestDemoHistoryStoresAnnouncementsWithTheirColors(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), databaseName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	if err := seedDemo(t.Context(), store, simnet.NewCorpus(demoSeed), "127.0.0.1:16710", "silt", 200, false); err != nil {
		t.Fatal(err)
	}
	messages, _, err := store.Reader().Since(t.Context(), 0, 200)
	if err != nil || len(messages) != 200 {
		t.Fatalf("got %d messages, want 200: %v", len(messages), err)
	}
	bold := func(span domain.Span) bool { return span.Bold && span.Fg != "" && span.Text == "New release:" }
	filled := func(span domain.Span) bool { return span.Bg != "" && span.Fg != "" }
	releases, calls := 0, 0
	for _, message := range messages {
		if strings.ContainsFunc(message.Text, unicode.IsControl) {
			t.Fatalf("%s shows raw formatting codes in %q", message.Nick, message.Text)
		}
		if message.Nick != simnet.AnnounceBot {
			if message.Style != nil {
				t.Fatalf("%s has a style on the plain line %q", message.Nick, message.Text)
			}
			continue
		}
		switch {
		case slices.ContainsFunc(message.Style, bold):
			releases++
		case slices.ContainsFunc(message.Style, filled):
			calls++
		default:
			t.Fatalf("the announcement %q lost its colors", message.Text)
		}
	}
	if releases == 0 || calls == 0 {
		t.Fatalf("got %d releases and %d calls for help, want both kinds", releases, calls)
	}
}

func TestFreshDemoReadsLikeOneChat(t *testing.T) {
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), databaseName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	const total = 5000
	started := time.Now()
	if err := seedDemo(t.Context(), store, simnet.NewCorpus(demoSeed), "127.0.0.1:16710", "silt", total, false); err != nil {
		t.Fatal(err)
	}
	messages, _, err := store.Reader().Since(t.Context(), 0, total)
	if err != nil || len(messages) != total {
		t.Fatalf("got %d messages, want %d: %v", len(messages), total, err)
	}
	previous, speakers := make(map[domain.BufferID]domain.Message), make(map[string]string)
	var before domain.UnixMilli
	quotes := 0
	for _, message := range messages {
		if message.Time < before || message.Time > domain.UnixMilli(started.Add(time.Minute).UnixMilli()) {
			t.Fatalf("%q comes at %d, after a message at %d", message.Text, message.Time, before)
		}
		before = message.Time
		if message.Nick == simnet.AnnounceBot {
			continue
		}
		quoted := previous[message.Buffer]
		previous[message.Buffer] = message
		if nick, repeated := speakers[message.Text]; repeated {
			t.Fatalf("%s says %q, which %s said before", message.Nick, message.Text, nick)
		}
		speakers[message.Text] = message.Nick
		body := message.Text
		if message.Nick == simnet.BridgeBot {
			_, body, _ = strings.Cut(body, "] ")
		}
		reference, found := replies.Detect(body)
		if !found || reference.QuotePrefix == "" {
			continue
		}
		quotes++
		if message.Reply != nil && message.Reply.To != quoted.ID {
			t.Fatalf("%q links to message %d, want %q", message.Text, message.Reply.To, quoted.Text)
		}
		nick, text := quoted.Nick, quoted.Text
		if nick == simnet.BridgeBot {
			nick, text, _ = strings.Cut(strings.TrimPrefix(text, "["), "] ")
		}
		if nick != reference.Nick || !strings.HasPrefix(text, reference.QuotePrefix) {
			t.Fatalf("%q quotes %s, but the history shows %q from %s", message.Text, reference.Nick, text, nick)
		}
	}
	if quotes == 0 {
		t.Fatal("nobody quotes a line")
	}
}
