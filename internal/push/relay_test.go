package push_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/cryptotest"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/push"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type relayRun struct {
	*memory
	events    chan domain.Event
	notifier  *push.Notifier
	signedOut atomic.Bool
	unsure    atomic.Bool
	unlisted  atomic.Bool
	ended     atomic.Pointer[string]
	listings  atomic.Int64
	failing   atomic.Int64

	unlistedAfterSave bool
	unsaved           bool
	quiet             atomic.Bool
	buffers           rooms
	mentions          atomic.Int64
	seen              atomic.Bool
	waitRelay         <-chan struct{}
	requests          []delivery
	times             []time.Time
	results           []int
	confirmed         []confirmation
	answers           []int
	always            int
	hold              <-chan struct{}
	stop              context.CancelFunc
}

type confirmation struct {
	delivery
	at time.Time
}

const relayAddress = "https://push.blabbrr.app/v1/push/test"

func relay(t *testing.T, answers ...int) *relayRun {
	t.Helper()
	r := &relayRun{results: answers}
	r.start(t, nil)
	return r
}

func (r *relayRun) start(t *testing.T, turns chan struct{}, devices ...domain.PushDevice) {
	t.Helper()
	r.memory, r.events = &memory{devices: devices}, make(chan domain.Event, 8)
	ctx, cancel := context.WithCancel(t.Context())
	r.stop = cancel
	r.buffers = rooms{1: {ID: 1, Name: "#lounge", Kind: domain.BufferChannel}}
	n, err := push.New(ctx, r, r, zerolog.Nop(), push.Options{
		DoNotDisturb: r.quiet.Load,
		CheckSession: func(_ context.Context, session string) (bool, error) {
			if r.unsure.Load() {
				return false, errors.New("the sign-ins cannot be read")
			}
			ended := r.ended.Load()
			return session != "" && (ended == nil || session != *ended) && !r.signedOut.Load(), nil
		},
		Client:     &http.Client{Transport: transportFunc(r.reply)},
		Confirming: turns,
		Version:    "0.3.1-nightly.20261218153000+8d548ba",
	})
	if err != nil {
		t.Fatal(err)
	}
	r.notifier = n
	go func() {
		if err := n.Run(ctx, func(context.Context) (push.Feed, error) { return feed{events: r.events}, nil }); err != nil {
			t.Error(err)
		}
	}()
	synctest.Wait()
}

func (r *relayRun) PushDevices(ctx context.Context) ([]domain.PushDevice, error) {
	if r.failing.Add(-1) == 0 || r.unlisted.Load() {
		return nil, errors.New("the devices cannot be read")
	}
	r.listings.Add(1)
	return r.memory.PushDevices(ctx)
}

func (r *relayRun) RenewPushSession(ctx context.Context, previous, current string) error {
	r.ended.Store(&previous)
	return r.memory.RenewPushSession(ctx, previous, current)
}

func (r *relayRun) SavePushDevice(ctx context.Context, device domain.PushDevice, now domain.UnixMilli, limit int) error {
	r.unlisted.Store(r.unlistedAfterSave)
	if r.unsaved {
		return errors.New("the device cannot be saved")
	}
	return r.memory.SavePushDevice(ctx, device, now, limit)
}

func (r *relayRun) UnreadMentions(context.Context) (int, error) { return int(r.mentions.Load()), nil }

func (r *relayRun) BufferMeta(ctx context.Context, id domain.BufferID) (domain.Buffer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buffers.BufferMeta(ctx, id)
}

func (r *relayRun) MentionRead(context.Context, domain.MessageID) (bool, error) {
	return r.seen.Load(), nil
}

func (r *relayRun) reply(request *http.Request) (*http.Response, error) {
	if request.Method == http.MethodPatch {
		return r.confirm(request)
	}
	defer request.Body.Close()
	if request.URL.Host == "push.blabbrr.app" && r.waitRelay != nil {
		select {
		case <-r.waitRelay:
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	r.requests = append(r.requests, delivery{path: request.URL.Path, header: request.Header.Clone(), body: body})
	r.times = append(r.times, time.Now())
	if len(r.results) == 0 {
		return nil, errors.New("no response")
	}
	answer := r.results[0]
	r.results = r.results[1:]
	if answer == 0 {
		return nil, errors.New("no response")
	}
	return &http.Response{StatusCode: answer, Body: http.NoBody}, nil
}

func (r *relayRun) confirm(request *http.Request) (*http.Response, error) {
	r.mu.Lock()
	body := []byte(nil)
	if request.Body != nil {
		body, _ = io.ReadAll(request.Body)
	}
	r.confirmed = append(r.confirmed, confirmation{delivery{path: request.URL.String(), header: request.Header.Clone(), body: body}, time.Now()})
	answer, hold := cmp.Or(r.always, http.StatusNoContent), r.hold
	if len(r.answers) > 0 {
		answer, r.answers = r.answers[0], r.answers[1:]
	}
	r.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
	}
	if answer == 0 {
		return nil, errors.New("no response")
	}
	return &http.Response{StatusCode: answer, Body: http.NoBody}, nil
}

func (r *relayRun) confirmations() []confirmation {
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := r.confirmed
	r.confirmed = nil
	return seen
}

func (r *relayRun) send(t *testing.T, owner phone, nick, text string) {
	t.Helper()
	if err := r.notifier.Register(t.Context(), owner.device(relayAddress)); err != nil {
		t.Fatal(err)
	}
	r.mention(t, 1, nick, text)
}

func (r *relayRun) mention(t *testing.T, id domain.MessageID, nick, text string) {
	t.Helper()
	r.say(t, mention(id, 1, nick, text))
}

func (r *relayRun) say(t *testing.T, event domain.Event) {
	t.Helper()
	select {
	case r.events <- event:
	case <-t.Context().Done():
		t.Fatal("could not queue an event")
	}
	advance(t, 3*time.Second)
}

func advance(t *testing.T, duration time.Duration) {
	t.Helper()
	select {
	case <-time.After(duration):
		synctest.Wait()
	case <-t.Context().Done():
		t.Fatal("time did not advance")
	}
}

func TestPushRetryChecksTheDeviceAndSessionAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   int
		change string
		want   int
	}{
		{"no answer", 0, "", 2}, {"provider down", 502, "", 2}, {"relay restarting", 503, "", 2},
		{"accepted", 201, "", 1}, {"denied", 403, "", 1}, {"missing", 404, "", 1}, {"gone", 410, "", 1},
		{"oversize", 413, "", 1}, {"limit", 429, "", 1}, {"other error", 500, "", 1},
		{"signed out", 503, "session", 1}, {"unregistered", 502, "drop", 1}, {"new device", 0, "rotate", 1},
		{"newer mention", 502, "replace", 2},
		{"read", 502, "read", 1}, {"mention read", 502, "seen", 1}, {"muted", 502, "mute", 1}, {"left out of Mentions", 502, "exclude", 1}, {"do not disturb", 502, "dnd", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := relay(t, tc.code, 503)
				defer r.stop()
				owner := newPhone(t)
				r.send(t, owner, "zeph", "first")
				r.mu.Lock()
				first := len(r.requests)
				r.mu.Unlock()
				if first != 1 {
					t.Fatalf("got %d first attempts", first)
				}
				switch tc.change {
				case "session":
					r.signedOut.Store(true)
				case "seen":
					r.seen.Store(true)
				case "drop", "rotate":
					if err := r.notifier.Forget(t.Context(), relayAddress, "signed in"); err != nil {
						t.Fatal(err)
					}
					if tc.change == "rotate" {
						if err := r.notifier.Register(t.Context(), newPhone(t).device(relayAddress)); err != nil {
							t.Fatal(err)
						}
					}
				case "read", "mute", "exclude":
					r.mu.Lock()
					buffer := r.buffers[1]
					switch tc.change {
					case "read":
						buffer.ReadUpTo = 1
					case "mute":
						buffer.Muted = true
					case "exclude":
						buffer.MentionsExcluded = true
					}
					r.buffers[1] = buffer
					r.mu.Unlock()
				case "dnd":
					r.quiet.Store(true)
				case "replace":
					r.mu.Lock()
					r.results = []int{201}
					r.mu.Unlock()
					r.mention(t, 2, "zeph", "newer")
				}
				advance(t, 30*time.Second)
				if len(r.requests) != tc.want {
					t.Fatalf("got %d attempts, want %d", len(r.requests), tc.want)
				}
				if tc.want == 2 && tc.change == "" && r.times[1].Sub(r.times[0]) != 5*time.Second {
					t.Fatalf("wrong retry time %v", r.times)
				}
				if tc.change == "replace" && owner.read(t, r.requests[1].body).Body != "newer" {
					t.Fatal("the older mention replaced the newer one")
				}
				if (tc.code == 404 || tc.code == 410) && len(r.devices) != 0 {
					t.Error("dead address kept")
				}
			})
		})
	}
}

func TestAnOldPushFailureCannotRemoveAReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := relay(t, http.StatusGone)
		defer r.stop()
		gate := make(chan struct{})
		r.waitRelay = gate
		r.send(t, newPhone(t), "zeph", "first")
		if err := r.notifier.Forget(t.Context(), relayAddress, "signed in"); err != nil {
			t.Fatal(err)
		}
		replacement := newPhone(t).device(relayAddress)
		if err := r.notifier.Register(t.Context(), replacement); err != nil {
			t.Fatal(err)
		}
		close(gate)
		synctest.Wait()
		if len(r.requests) != 1 || !slices.Equal(r.devices, []domain.PushDevice{replacement}) {
			t.Fatal("a late 410 must only retire the device that received it")
		}
	})
}

func TestAnUnresponsiveRelayLeavesNewBrowserAndDesktopAlertsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := relay(t, 201, 201)
		defer r.stop()
		r.waitRelay = make(chan struct{})
		desktop, closeDesktop := r.notifier.Listen()
		defer closeDesktop()
		browser := newPhone(t)
		if err := r.notifier.Register(t.Context(), browser.device("https://browser.invalid/send")); err != nil {
			t.Fatal(err)
		}
		r.send(t, newPhone(t), "zeph", "first")
		r.mention(t, 2, "zeph", "second")
		if len(r.requests) != 2 || len(desktop) != 2 {
			t.Fatal("the phone relay held up another client")
		}
		for i, request := range r.requests {
			expected := domain.MessageID(i + 1)
			if request.path != "/send" || browser.read(t, request.body).Message != expected || (<-desktop).Message != expected {
				t.Fatal("the browser and desktop should both receive each message in order")
			}
		}
	})
}

func TestABurstLargerThanTheRelayTakesLosesNoneAndStillHonorsReading(t *testing.T) {
	const phones, conversations, atOnce = 15, 18, 256
	for name, test := range map[string]struct {
		read bool
		want int
	}{
		"unread": {false, conversations * phones},
		"read":   {true, atOnce},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := relay(t, slices.Repeat([]int{201}, conversations*(phones+1))...)
				defer r.stop()
				relayOpens := make(chan struct{})
				r.waitRelay = relayOpens
				owner := newPhone(t)
				addresses := []string{"https://browser.invalid/send"}
				for i := range phones {
					addresses = append(addresses, fmt.Sprintf("%s-%d", relayAddress, i))
				}
				for _, address := range addresses {
					if err := r.notifier.Register(t.Context(), owner.device(address)); err != nil {
						t.Fatal(err)
					}
				}
				for id := 1; id <= conversations; id++ {
					buffer := domain.BufferID(id)
					r.mu.Lock()
					r.buffers[buffer] = domain.Buffer{ID: buffer, Name: "#busy", Kind: domain.BufferChannel}
					r.mu.Unlock()
					select {
					case r.events <- mention(domain.MessageID(id), buffer, "zeph", "hello"):
						synctest.Wait()
					case <-t.Context().Done():
						t.Fatal("could not queue an event")
					}
				}
				advance(t, 5*time.Second)
				if len(r.requests) != conversations {
					t.Fatalf("the browser received %d alerts while the relay was busy, want %d", len(r.requests), conversations)
				}
				r.seen.Store(test.read)
				close(relayOpens)
				advance(t, time.Minute)
				if got := len(r.requests) - conversations; got != test.want {
					t.Fatalf("the relay received %d alerts, want %d", got, test.want)
				}
			})
		})
	}
}

func TestPushBoundsTheRecordEvenForEscapedText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := relay(t, 201)
		defer r.stop()
		owner := newPhone(t)
		r.send(t, owner, strings.Repeat("🎉", 300), strings.Repeat("\u0001", 181))
		if len(r.requests) != 1 || len(r.requests[0].body) != 2048 {
			t.Fatal("missing 2048-byte alert")
		}
		note := owner.read(t, r.requests[0].body)
		if !strings.HasSuffix(note.Title, "…") || note.Body != strings.Repeat("\u0001", 180)+"…" {
			t.Fatalf("wrong truncation: %+v", note)
		}
	})
}

func TestRelaySendsCurrentMentionsOnRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := relay(t, 503, 201)
		defer r.stop()
		owner := newPhone(t)
		r.mentions.Store(5)
		r.send(t, owner, "zeph", "first")
		r.mentions.Store(2)
		advance(t, 6*time.Second)
		if len(r.requests) != 2 {
			t.Fatalf("got %d sends, want a send and a retry", len(r.requests))
		}
		for i, want := range []int{5, 2} {
			if got := owner.read(t, r.requests[i].body).Mentions; got != want {
				t.Errorf("attempt %d sent %d mentions, want %d", i+1, got, want)
			}
		}
	})
}

func TestRelayRecord(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 215)
	synctest.Test(t, func(t *testing.T) {
		r := relay(t, 201)
		defer r.stop()
		raw := make([]byte, 32)
		for i := range raw {
			raw[i] = byte(i + 1)
		}
		private, err := ecdh.P256().NewPrivateKey(raw)
		if err != nil {
			t.Fatal(err)
		}
		owner := phone{private: private, auth: slices.Clone(raw[:16])}
		r.mentions.Store(3)
		if err := r.SavePushDevice(t.Context(), owner.device(relayAddress), 0, 0); err != nil {
			t.Fatal(err)
		}
		r.mention(t, 1, "zeph", "fox: blåbær 🍇")
		if len(r.requests) != 1 {
			t.Fatal("missing sample")
		}
		request := r.requests[0]
		if len(request.body) != 2048 || binary.BigEndian.Uint32(request.body[16:20]) != 2048 || request.header.Get("User-Agent") != "blabbrr/0.3.1-nightly.20261218153000 ("+runtime.GOOS+" "+runtime.GOARCH+")" {
			t.Fatal("wrong record size or user agent")
		}
		request.header.Set("User-Agent", "blabbrr/dev (linux amd64)")
		sample, err := json.Marshal(struct {
			Time      int64       `json:"time"`
			Headers   http.Header `json:"headers"`
			Body      string      `json:"body"`
			PublicKey string      `json:"publicKey"`
			Session   string      `json:"session"`
			Note      push.Note   `json:"note"`
		}{time.Now().Unix(), request.header, base64.RawURLEncoding.EncodeToString(request.body), r.notifier.PublicKey(), push.SessionTag("signed in"), owner.read(t, request.body)}, json.Deterministic(true))
		if err != nil {
			t.Fatal(err)
		}
		const path = "testdata/relay.json"
		if os.Getenv("BLABBRR__RECORD_RELAY") == "1" {
			if err := os.WriteFile(path, append(sample, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		kept, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(bytes.TrimSpace(kept), sample) {
			t.Fatal("relay sample has changed, verify the protocol and run BLABBRR__RECORD_RELAY=1 go test -run '^TestRelayRecord$' ./internal/push")
		}
	})
}
