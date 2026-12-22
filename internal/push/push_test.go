package push_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/push"
)

const waitLimit = 5 * time.Second

type memory struct {
	mu      guard.Mutex
	keys    domain.PushKeys
	devices []domain.PushDevice
	dropped chan string
	listed  chan struct{}
}

func (m *memory) KeepPushKeys(_ context.Context, candidate domain.PushKeys) (domain.PushKeys, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.keys == (domain.PushKeys{}) {
		m.keys = candidate
	}
	return m.keys, nil
}

func (m *memory) PushDevices(context.Context) ([]domain.PushDevice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case m.listed <- struct{}{}:
	default:
	}
	return slices.Clone(m.devices), nil
}

func (m *memory) SavePushDevice(_ context.Context, device domain.PushDevice, _ domain.UnixMilli, _ int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.devices = append(m.devices, device)
	return nil
}

func (m *memory) TrimPushDevices(_ context.Context, keep int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if keep > 0 && len(m.devices) > keep {
		m.devices = slices.Clone(m.devices[len(m.devices)-keep:])
	}
	return nil
}

func (m *memory) RenewPushSession(_ context.Context, previous, current string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, device := range m.devices {
		if device.SessionID == previous {
			m.devices[i].SessionID = current
		}
	}
	return nil
}

func (m *memory) DropSessionPushDevices(_ context.Context, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.devices = slices.DeleteFunc(m.devices, func(device domain.PushDevice) bool { return device.SessionID == sessionID })
	return nil
}

func (m *memory) DropPushDevice(_ context.Context, endpoint, sessionID string) error {
	m.mu.Lock()
	m.devices = slices.DeleteFunc(m.devices, func(device domain.PushDevice) bool {
		return device.Endpoint == endpoint && device.SessionID == sessionID
	})
	m.mu.Unlock()
	select {
	case m.dropped <- endpoint:
	default:
	}
	return nil
}

type rooms map[domain.BufferID]domain.Buffer

func (rooms) UnreadMentions(context.Context) (int, error) { return 0, nil }

func (r rooms) BufferMeta(_ context.Context, id domain.BufferID) (domain.Buffer, error) {
	buffer, known := r[id]
	if !known {
		return domain.Buffer{}, errors.New("no such buffer")
	}
	return buffer, nil
}

func (rooms) MentionRead(context.Context, domain.MessageID) (bool, error) { return false, nil }

type feed struct {
	events chan domain.Event
	lagged chan struct{}
}

func (f feed) Events() <-chan domain.Event { return f.events }
func (f feed) Lagged() <-chan struct{}     { return f.lagged }
func (feed) Close()                        {}

type phone struct {
	private *ecdh.PrivateKey
	auth    []byte
}

func newPhone(t *testing.T) phone {
	t.Helper()
	private, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return phone{private: private, auth: auth}
}

func (p phone) device(endpoint string) domain.PushDevice {
	return domain.PushDevice{
		SessionID: "signed in", Endpoint: endpoint,
		P256dh: base64.RawURLEncoding.EncodeToString(p.private.PublicKey().Bytes()),
		Auth:   base64.RawURLEncoding.EncodeToString(p.auth),
	}
}

func (p phone) open(t *testing.T, body []byte) []byte {
	t.Helper()
	if len(body) < 21 {
		t.Fatalf("the push body has %d bytes, too few for a header", len(body))
	}
	salt, keyLength := body[:16], int(body[20])
	senderKey, sealed := body[21:21+keyLength], body[21+keyLength:]
	sender, err := ecdh.P256().NewPublicKey(senderKey)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := p.private.ECDH(sender)
	if err != nil {
		t.Fatal(err)
	}
	info := slices.Concat([]byte("WebPush: info\x00"), p.private.PublicKey().Bytes(), senderKey)
	input, err := hkdf.Key(sha256.New, shared, p.auth, string(info), 32)
	if err != nil {
		t.Fatal(err)
	}
	key, err := hkdf.Key(sha256.New, input, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := hkdf.Key(sha256.New, input, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		t.Fatalf("the phone cannot decrypt the notification: %v", err)
	}
	plain = bytes.TrimRight(plain, "\x00")
	return plain[:len(plain)-1]
}

func (p phone) read(t *testing.T, body []byte) push.Note {
	t.Helper()
	var note struct {
		push.Note
		Session string `json:"session"`
	}
	if err := json.Unmarshal(p.open(t, body), &note); err != nil {
		t.Fatal(err)
	}
	if note.Session != push.SessionTag("signed in") {
		t.Fatal("the notification did not match the receiving session")
	}
	return note.Note
}

type delivery struct {
	path   string
	header http.Header
	body   []byte
}

type rig struct {
	store    *memory
	feed     feed
	service  *httptest.Server
	arrived  chan delivery
	notifier *push.Notifier
	watched  chan struct{}
}

func start(t *testing.T, options push.Options, answer func(path string, w http.ResponseWriter, r *http.Request)) rig {
	t.Helper()
	started := rig{
		store:   &memory{dropped: make(chan string, 8), listed: make(chan struct{}, 8)},
		feed:    feed{events: make(chan domain.Event, 8), lagged: make(chan struct{})},
		arrived: make(chan delivery, 8),
		watched: make(chan struct{}, 8),
	}
	started.service = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		select {
		case started.arrived <- delivery{path: r.URL.Path, header: r.Header.Clone(), body: body}:
		case <-r.Context().Done():
			return
		}
		if answer != nil {
			answer(r.URL.Path, w, r)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(started.service.Close)
	options.Client = started.service.Client()
	options.CheckSession = func(context.Context, string) (bool, error) { return true, nil }
	if options.Hold == 0 {
		options.Hold = 20 * time.Millisecond
	}
	known := rooms{
		1:  {ID: 1, Name: "#lounge", Kind: domain.BufferChannel},
		2:  {ID: 2, Name: "zeph", Kind: domain.BufferQuery},
		3:  {ID: 3, Name: "#quiet", Kind: domain.BufferChannel, Muted: true},
		10: {ID: 10, Name: "#ten", Kind: domain.BufferChannel},
	}
	notifier, err := push.New(t.Context(), started.store, known, zerolog.Nop(), options)
	if err != nil {
		t.Fatal(err)
	}
	started.notifier = notifier
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() {
		err := notifier.Run(ctx, func(context.Context) (push.Feed, error) {
			select {
			case started.watched <- struct{}{}:
			default:
			}
			return started.feed, nil
		})
		select {
		case stopped <- err:
		default:
		}
	}()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-stopped:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(waitLimit):
			t.Error("the notifier did not stop")
		}
	})
	select {
	case <-started.store.listed:
	case <-time.After(waitLimit):
		t.Fatal("the notifier did not start")
	}
	return started
}

func (r rig) say(t *testing.T, event domain.Event) {
	t.Helper()
	select {
	case r.feed.events <- event:
	case <-time.After(waitLimit):
		t.Fatal("the notifier stopped taking events")
	}
}

func (r rig) next(t *testing.T) delivery {
	t.Helper()
	select {
	case arrived := <-r.arrived:
		return arrived
	case <-time.After(waitLimit):
		t.Fatal("no notification reached the push service")
		return delivery{}
	}
}

func (r rig) quiet(t *testing.T) {
	t.Helper()
	select {
	case extra := <-r.arrived:
		t.Fatalf("a notification that nobody asked for reached %s", extra.path)
	default:
	}
}

func mention(id domain.MessageID, buffer domain.BufferID, nick, text string) domain.MessageAppended {
	return domain.MessageAppended{Message: domain.Message{ID: id, Buffer: buffer, Kind: domain.KindMessage, Nick: nick, Text: text, Highlight: true}}
}

func TestAMentionReachesThePhoneSignedAndReadableOnlyByIt(t *testing.T) {
	started := start(t, push.Options{}, nil)
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(41, 1, "zeph", "silt: the upload is done"))
	arrived := started.next(t)
	if arrived.path != "/phone" {
		t.Fatalf("the notification went to %s, want /phone", arrived.path)
	}
	if got := arrived.header.Get("Authorization"); !strings.HasPrefix(got, "vapid t=") || !strings.HasSuffix(got, "k="+started.notifier.PublicKey()) {
		t.Fatalf("the notification is not signed with the server key: %q", got)
	}
	if got := arrived.header.Get("Content-Encoding"); got != "aes128gcm" {
		t.Fatalf("the notification is encoded as %q, want aes128gcm", got)
	}
	if strings.Contains(string(arrived.body), "upload") {
		t.Fatal("the push service can read the line")
	}
	want := push.Note{Title: "zeph in #lounge", Body: "silt: the upload is done", Buffer: 1, Kind: domain.BufferChannel, Message: 41}
	if got := owner.read(t, arrived.body); got != want {
		t.Fatalf("the phone read %+v, want %+v", got, want)
	}
}

func TestEachChannelHasATopicThatApplesPushServiceTakes(t *testing.T) {
	started := start(t, push.Options{}, nil)
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	topics := map[domain.MessageID]string{}
	for _, line := range []domain.MessageAppended{mention(50, 1, "zeph", "silt: one"), mention(51, 10, "zeph", "silt: ten"), mention(52, 10, "zeph", "silt: ten again")} {
		started.say(t, line)
		arrived := started.next(t)
		topic := arrived.header.Get("Topic")
		if _, err := base64.URLEncoding.DecodeString(topic); err != nil || len(topic) > 32 {
			t.Fatalf("the topic %q is not base64url of at most 32 characters, and Apple refuses it as BadWebPushTopic", topic)
		}
		topics[owner.read(t, arrived.body).Message] = topic
	}
	if topics[50] == topics[51] || topics[51] != topics[52] {
		t.Fatalf("the topics are %v; want one per channel, so a newer notification replaces only the older one of its channel", topics)
	}
}

func TestAPrivateMessageIsTitledWithTheNickAndALongLineIsCut(t *testing.T) {
	started := start(t, push.Options{}, nil)
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(7, 2, "zeph", strings.Repeat("é", 400)))
	note := owner.read(t, started.next(t).body)
	if note.Title != "zeph" {
		t.Fatalf("the title is %q, want the nick alone", note.Title)
	}
	if got := len([]rune(note.Body)); got != 181 || !strings.HasSuffix(note.Body, "…") {
		t.Fatalf("the body has %d characters and ends %q, want 180 and an ellipsis", got, note.Body[len(note.Body)-3:])
	}
}

func TestDoNotDisturbPausesDesktopAndWebPushTogether(t *testing.T) {
	var paused atomic.Bool
	paused.Store(true)
	checked := make(chan struct{}, 1)
	started := start(t, push.Options{DoNotDisturb: func() bool {
		quiet := paused.Load()
		if quiet {
			select {
			case checked <- struct{}{}:
			default:
			}
		}
		return quiet
	}}, nil)
	alerts, stop := started.notifier.Listen()
	defer stop()
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(45, 1, "elm", "quiet"))
	select {
	case <-checked:
	case <-time.After(waitLimit):
		t.Fatal("no Do Not Disturb check")
	}
	started.quiet(t)
	paused.Store(false)
	started.say(t, mention(46, 2, "birch", "awake"))
	if note := owner.read(t, started.next(t).body); note.Message != 46 {
		t.Fatalf("unexpected push: %+v", note)
	}
	select {
	case note := <-alerts:
		if note.Message != 46 {
			t.Fatalf("unexpected desktop alert: %+v", note)
		}
	case <-time.After(waitLimit):
		t.Fatal("no desktop alert after Do Not Disturb")
	}
}

func TestOnlyALineForMeInAChannelThatIsNotMutedNotifies(t *testing.T) {
	started := start(t, push.Options{}, nil)
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(2, 3, "zeph", "silt: in the muted channel"))
	started.say(t, mention(3, 1, "zeph", "silt: this one is for you"))
	started.say(t, domain.MessageAppended{Message: domain.Message{ID: 4, Buffer: 1, Kind: domain.KindMessage, Nick: "zeph", Text: "talking to somebody else"}})
	if note := owner.read(t, started.next(t).body); note.Message != 3 {
		t.Fatalf("message %d notified first, want only message 3", note.Message)
	}
	started.quiet(t)
}

func TestAChannelThatKeepsNamingMeStillNotifies(t *testing.T) {
	const hold = 100 * time.Millisecond
	started := start(t, push.Options{Hold: hold}, nil)
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	again := time.Tick(hold / 4)
	limit := time.After(waitLimit)
	for id := domain.MessageID(30); ; id++ {
		started.say(t, mention(id, 1, "zeph", "silt: are you there?"))
		select {
		case arrived := <-started.arrived:
			if note := owner.read(t, arrived.body); note.Message < 30 || note.Message > id {
				t.Fatalf("message %d notified, want one of 30 to %d", note.Message, id)
			}
			return
		case <-again:
		case <-limit:
			t.Fatal("a channel that keeps naming me never notified")
		}
	}
}

func TestADesktopAlertsWithoutWaitingForThePhoneHold(t *testing.T) {
	started := start(t, push.Options{Hold: time.Hour}, nil)
	desktop, stop := started.notifier.Listen()
	defer stop()
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(5, 3, "zeph", "silt: in the muted channel"))
	started.say(t, mention(6, 1, "zeph", "silt: right now"))
	select {
	case note := <-desktop:
		if note.Message != 6 || note.Title != "zeph in #lounge" || note.Body != "silt: right now" {
			t.Fatalf("desktop alert %+v, want message 6 and nothing from the muted channel", note)
		}
	case <-time.After(waitLimit):
		t.Fatal("the desktop waited for the phone hold")
	}
	started.quiet(t)
}

func TestADesktopThatConnectsDuringTheHoldStillAlerts(t *testing.T) {
	started := start(t, push.Options{Hold: 400 * time.Millisecond}, nil)
	started.say(t, mention(7, 1, "zeph", "silt: before the desktop"))
	for id := range domain.MessageID(cap(started.feed.events) + 1) {
		started.say(t, domain.MessageAppended{Message: domain.Message{ID: 100 + id, Buffer: 2, Kind: domain.KindMessage, Nick: "zeph", Text: "not for me"}})
	}
	desktop, stop := started.notifier.Listen()
	defer stop()
	select {
	case note := <-desktop:
		if note.Message != 7 {
			t.Fatalf("desktop alert %+v, want message 7", note)
		}
	case <-time.After(waitLimit):
		t.Fatal("a desktop that connected during the hold never alerted")
	}
	select {
	case note := <-desktop:
		t.Fatalf("desktop alerted twice: %+v", note)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestALineThatIsReadInTimeDoesNotNotify(t *testing.T) {
	started := start(t, push.Options{Hold: 150 * time.Millisecond}, nil)
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(9, 3, "zeph", "silt: read from search"))
	started.say(t, domain.ReadChanged{State: domain.ReadState{Buffer: 3, MentionsUpTo: 9}})
	started.say(t, mention(12, 10, "zeph", "silt: read on screen"))
	started.say(t, domain.ReadChanged{State: domain.ReadState{Buffer: 10, ReadMentions: []domain.MessageID{12}}})
	started.say(t, mention(10, 1, "zeph", "silt: you are reading this already"))
	started.say(t, domain.ReadChanged{State: domain.ReadState{Buffer: 1, ReadUpTo: 10}})
	started.say(t, mention(11, 2, "zeph", "a private message that is not read"))
	if note := owner.read(t, started.next(t).body); note.Message != 11 {
		t.Fatalf("message %d notified, want only the unread message 11", note.Message)
	}
	started.quiet(t)
}

func TestAReadMarkerBeforeTheLineDoesNotStopItsNotification(t *testing.T) {
	started := start(t, push.Options{}, nil)
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(10, 1, "zeph", "silt: not read yet"))
	started.say(t, domain.ReadChanged{State: domain.ReadState{Buffer: 1, ReadUpTo: 9}})
	if note := owner.read(t, started.next(t).body); note.Message != 10 {
		t.Fatalf("message %d notified, want 10", note.Message)
	}
}

func TestSeveralMentionsInOneChannelPushOnceWithTheNewest(t *testing.T) {
	started := start(t, push.Options{Hold: 150 * time.Millisecond}, nil)
	desktop, stop := started.notifier.Listen()
	defer stop()
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(20, 1, "zeph", "silt: one"))
	started.say(t, mention(21, 1, "zeph", "silt: two"))
	started.say(t, mention(22, 1, "zeph", "silt: three"))
	note := owner.read(t, started.next(t).body)
	for want := domain.MessageID(20); want <= 22; want++ {
		select {
		case got := <-desktop:
			if got.Message != want || got.Buffer != note.Buffer || got.Title != note.Title {
				t.Fatalf("desktop alert %+v, want message %d in the room the phone heard about (%+v)", got, want, note)
			}
		case <-time.After(waitLimit):
			t.Fatalf("desktop missed message %d", want)
		}
	}
	if note.Message != 22 {
		t.Fatalf("message %d notified, want the newest, 22", note.Message)
	}
	started.say(t, mention(23, 2, "zeph", "after the burst"))
	if note := owner.read(t, started.next(t).body); note.Message != 23 {
		t.Fatalf("message %d notified after the burst, want 23", note.Message)
	}
	started.quiet(t)
}

func TestADeviceThatIsGoneIsForgottenAndTheOthersStillHear(t *testing.T) {
	started := start(t, push.Options{}, func(path string, w http.ResponseWriter, _ *http.Request) {
		if path == "/gone" {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusCreated)
	})
	old, current := newPhone(t), newPhone(t)
	if err := started.notifier.Register(t.Context(), old.device(started.service.URL+"/gone")); err != nil {
		t.Fatal(err)
	}
	if err := started.notifier.Register(t.Context(), current.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(5, 1, "zeph", "silt: hello"))
	paths := []string{started.next(t).path, started.next(t).path}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"/gone", "/phone"}) {
		t.Fatalf("the notification went to %v, want both devices", paths)
	}
	select {
	case endpoint := <-started.store.dropped:
		if endpoint != started.service.URL+"/gone" {
			t.Fatalf("%s was forgotten, want the device that is gone", endpoint)
		}
	case <-time.After(waitLimit):
		t.Fatal("the device that is gone was not forgotten")
	}
	devices, err := started.store.PushDevices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Endpoint != started.service.URL+"/phone" {
		t.Fatalf("the devices left are %v, want only /phone", devices)
	}
}

func TestAPushServiceThatHangsDoesNotStopTheNextNotification(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	started := start(t, push.Options{Timeout: 200 * time.Millisecond}, func(path string, w http.ResponseWriter, r *http.Request) {
		if path == "/hangs" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		w.WriteHeader(http.StatusCreated)
	})
	stuck, working := newPhone(t), newPhone(t)
	if err := started.notifier.Register(t.Context(), stuck.device(started.service.URL+"/hangs")); err != nil {
		t.Fatal(err)
	}
	if err := started.notifier.Register(t.Context(), working.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(1, 1, "zeph", "silt: first"))
	started.say(t, mention(2, 2, "zeph", "second"))
	heard := map[domain.MessageID]bool{}
	for len(heard) < 2 {
		arrived := started.next(t)
		if arrived.path == "/phone" {
			heard[working.read(t, arrived.body).Message] = true
		}
	}
}

func TestWithNoDeviceNothingIsSentAndNothingFails(t *testing.T) {
	started := start(t, push.Options{}, nil)
	desktop, stop := started.notifier.Listen()
	started.say(t, mention(1, 1, "zeph", "silt: nobody has a phone yet"))
	select {
	case note := <-desktop:
		if note.Message != 1 {
			t.Fatalf("wrong desktop notification: %+v", note)
		}
	case <-time.After(waitLimit):
		t.Fatal("a desktop with no phone registered missed a mention")
	}
	select {
	case <-started.store.listed:
	case <-time.After(waitLimit):
		t.Fatal("the notifier never looked for a device to notify")
	}
	stop()
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	started.say(t, mention(2, 2, "zeph", "now there is a phone"))
	if note := owner.read(t, started.next(t).body); note.Message != 2 {
		t.Fatalf("message %d reached the phone, but only message 2 came after the phone was added", note.Message)
	}
	select {
	case note := <-desktop:
		t.Fatalf("a disconnected desktop received %+v", note)
	default:
	}
	started.quiet(t)
}

func TestAfterFallingBehindTheNotifierWatchesAgain(t *testing.T) {
	started := start(t, push.Options{}, nil)
	owner := newPhone(t)
	if err := started.notifier.Register(t.Context(), owner.device(started.service.URL+"/phone")); err != nil {
		t.Fatal(err)
	}
	<-started.watched
	select {
	case started.feed.lagged <- struct{}{}:
	case <-time.After(waitLimit):
		t.Fatal("the notifier was not listening for a feed that fell behind")
	}
	select {
	case <-started.watched:
	case <-time.After(waitLimit):
		t.Fatal("the notifier did not watch again after it fell behind")
	}
	started.say(t, mention(9, 1, "zeph", "silt: still listening"))
	if note := owner.read(t, started.next(t).body); note.Message != 9 {
		t.Fatalf("message %d notified, want 9", note.Message)
	}
}

func TestADeviceNeedsAnHTTPSAddressAndRealKeys(t *testing.T) {
	started := start(t, push.Options{}, nil)
	good := newPhone(t).device("https://push.example.invalid/device")
	cases := map[string]func(domain.PushDevice) domain.PushDevice{
		"a plain http address": func(d domain.PushDevice) domain.PushDevice {
			d.Endpoint = "http://push.example.invalid/device"
			return d
		},
		"no address": func(d domain.PushDevice) domain.PushDevice { d.Endpoint = ""; return d },
		"a key that is no key": func(d domain.PushDevice) domain.PushDevice {
			d.P256dh = base64.RawURLEncoding.EncodeToString(make([]byte, 65))
			return d
		},
		"a short secret": func(d domain.PushDevice) domain.PushDevice {
			d.Auth = base64.RawURLEncoding.EncodeToString(make([]byte, 8))
			return d
		},
		"a secret that is not base64": func(d domain.PushDevice) domain.PushDevice { d.Auth = "***"; return d },
	}
	for name, spoil := range cases {
		if err := started.notifier.Register(t.Context(), spoil(good)); !errors.Is(err, push.ErrInvalid) {
			t.Errorf("%s was answered with %v, want ErrInvalid", name, err)
		}
	}
	if devices, _ := started.store.PushDevices(t.Context()); len(devices) != 0 {
		t.Fatalf("%d bad devices were stored", len(devices))
	}
	if err := started.notifier.Register(t.Context(), good); err != nil {
		t.Fatalf("a good device was refused: %v", err)
	}
}

func TestAnEndedSessionLosesItsDevicesAndCannotRegisterAgain(t *testing.T) {
	ctx := t.Context()
	store := &memory{dropped: make(chan string, 8), listed: make(chan struct{}, 8)}
	var mu guard.Mutex
	live := map[string]bool{"phone": true, "laptop": true}
	check := func(_ context.Context, id string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		return live[id], nil
	}
	notifier, err := push.New(ctx, store, rooms{}, zerolog.Nop(), push.Options{CheckSession: check})
	if err != nil {
		t.Fatal(err)
	}
	owner := newPhone(t)
	for _, session := range []string{"phone", "laptop"} {
		device := owner.device("https://push.test/" + session)
		device.SessionID = session
		if err := notifier.Register(ctx, device); err != nil {
			t.Fatal(err)
		}
	}
	if err := notifier.ForgetSession(ctx, "phone"); err != nil {
		t.Fatal(err)
	}
	if devices, _ := store.PushDevices(ctx); len(devices) != 1 || devices[0].SessionID != "laptop" {
		t.Fatalf("after the phone signed out the devices are %+v, want only the laptop", devices)
	}

	mu.Lock()
	live["laptop"] = false
	mu.Unlock()
	if err := notifier.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if devices, _ := store.PushDevices(ctx); len(devices) != 0 {
		t.Fatalf("pruning kept %+v, whose session ended while the server was stopped", devices)
	}
	device := owner.device("https://push.test/laptop")
	device.SessionID = "laptop"
	if err := notifier.Register(ctx, device); !errors.Is(err, push.ErrSession) {
		t.Fatalf("registering from an ended session gave %v, want ErrSession", err)
	}
}

func TestARegistrationFromASessionThatEndsMeanwhileIsNotKept(t *testing.T) {
	ctx := t.Context()
	store := &memory{dropped: make(chan string, 8), listed: make(chan struct{}, 8)}
	var mu guard.Mutex
	checks := 0
	// The session signs out right after the first check, before the save.
	check := func(_ context.Context, id string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		checks++
		return id == "laptop" || checks == 1, nil
	}
	notifier, err := push.New(ctx, store, rooms{}, zerolog.Nop(), push.Options{CheckSession: check})
	if err != nil {
		t.Fatal(err)
	}
	owner := newPhone(t)
	device := owner.device("https://push.test/phone")
	device.SessionID = "phone"
	if err := notifier.Register(ctx, device); !errors.Is(err, push.ErrSession) {
		t.Fatalf("a registration whose session ended meanwhile gave %v, want ErrSession", err)
	}
	if devices, _ := store.PushDevices(ctx); len(devices) != 0 {
		t.Fatalf("the ended session kept %+v", devices)
	}
	laptop := owner.device("https://push.test/laptop")
	laptop.SessionID = "laptop"
	if err := notifier.Register(ctx, laptop); err != nil {
		t.Fatal(err)
	}
	if devices, _ := store.PushDevices(ctx); len(devices) != 1 || devices[0].SessionID != "laptop" {
		t.Fatalf("the live session's devices are %+v, want the laptop", devices)
	}
}
