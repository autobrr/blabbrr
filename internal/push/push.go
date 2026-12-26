package push

import (
	"cmp"
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

const (
	defaultHold    = 3 * time.Second
	defaultTimeout = 10 * time.Second
	defaultContact = "https://github.com/s0up4200/blabbrr"
	deviceLimit    = 16
	queueSize      = 16
	bodyRunes      = 180
	ttlSeconds     = 12 * 60 * 60
	authBytes      = 16
	reasonBytes    = 512
)

var (
	ErrInvalid = errors.New("push: invalid device")
	// ErrSession reports a device registration from a session that ended.
	ErrSession = errors.New("push: the session ended")
)

type Store interface {
	KeepPushKeys(ctx context.Context, candidate domain.PushKeys) (domain.PushKeys, error)
	PushDevices(ctx context.Context) ([]domain.PushDevice, error)
	// SavePushDevice saves device and, with keep above zero, drops the
	// oldest devices beyond keep.
	SavePushDevice(ctx context.Context, device domain.PushDevice, added domain.UnixMilli, keep int) error
	TrimPushDevices(ctx context.Context, keep int) error
	DropPushDevice(ctx context.Context, endpoint, sessionID string) error
	DropSessionPushDevices(ctx context.Context, sessionID string) error
	RenewPushSession(ctx context.Context, previous, current string) error
}

type Buffers interface {
	UnreadMentions(ctx context.Context) (int, error)
	BufferMeta(ctx context.Context, id domain.BufferID) (domain.Buffer, error)
	MentionRead(ctx context.Context, id domain.MessageID) (bool, error)
}

type Feed interface {
	Events() <-chan domain.Event
	Lagged() <-chan struct{}
	Close()
}

type Options struct {
	CheckSession func(context.Context, string) (bool, error)
	DoNotDisturb func() bool
	Contact      string
	Version      string
	Hold         time.Duration
	Timeout      time.Duration
	Client       *http.Client
	Confirming   chan struct{}
}

type Note struct {
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Buffer   domain.BufferID   `json:"buffer"`
	Kind     domain.BufferKind `json:"kind,omitzero"`
	Message  domain.MessageID  `json:"message"`
	Mentions int               `json:"mentions,omitzero"`
}

type Notifier struct {
	registrations guard.Mutex
	listeners     sync.Map
	store         Store
	buffers       Buffers
	log           zerolog.Logger
	keys          domain.PushKeys
	options       Options
	queue         chan domain.Message
	alerts        chan domain.Message
	confirmations confirmations
}

type held struct {
	message domain.Message
	due     time.Time
	alerted bool
}

func New(ctx context.Context, store Store, buffers Buffers, log zerolog.Logger, options Options) (*Notifier, error) {
	if options.CheckSession == nil {
		return nil, errors.New("push: missing session check")
	}
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return nil, fmt.Errorf("make the push keys: %w", err)
	}
	keys, err := store.KeepPushKeys(ctx, domain.PushKeys{Private: private, Public: public})
	if errors.Is(err, domain.ErrSecretUnreadable) {
		log.Error().Err(err).Msg("web push is off until the encryption key that protects the push signing key is back in the key file")
		keys, err = domain.PushKeys{Public: keys.Public}, nil
	}
	if err != nil {
		return nil, err
	}
	if options.Contact == "" {
		options.Contact = defaultContact
	}
	if options.Hold <= 0 {
		options.Hold = defaultHold
	}
	if options.Timeout <= 0 {
		options.Timeout = defaultTimeout
	}
	if options.Confirming == nil {
		options.Confirming = make(chan struct{}, 1)
	}
	client := *cmp.Or(options.Client, &http.Client{})
	version, _, _ := strings.Cut(options.Version, "+")
	client.Transport = pushTransport{
		transport: cmp.Or(client.Transport, http.DefaultTransport),
		agent:     "blabbrr/" + version + " (" + runtime.GOOS + " " + runtime.GOARCH + ")",
	}
	options.Client = &client
	return &Notifier{
		store:   store,
		buffers: buffers,
		log:     log,
		keys:    keys,
		options: options,
		queue:   make(chan domain.Message, queueSize),
		alerts:  make(chan domain.Message, queueSize),
		confirmations: confirmations{
			pending: make(map[string]*confirmation),
			added:   make(chan struct{}, 1),
		},
	}, nil
}

func (n *Notifier) Listen() (<-chan Note, func()) {
	stream := make(chan Note, queueSize)
	n.listeners.Store(stream, struct{}{})
	return stream, func() { n.listeners.Delete(stream) }
}

func (n *Notifier) announce(note Note) {
	n.listeners.Range(func(key, _ any) bool {
		select {
		case key.(chan Note) <- note:
		default:
			n.log.Warn().Msg("a desktop connection fell behind and missed a notification")
		}
		return true
	})
}

func (n *Notifier) listening() bool {
	found := false
	n.listeners.Range(func(any, any) bool {
		found = true
		return false
	})
	return found
}

func (n *Notifier) PublicKey() string {
	return n.keys.Public
}

func (n *Notifier) Register(ctx context.Context, device domain.PushDevice) error {
	if n.keys.Private == "" {
		return fmt.Errorf("%w: notifications are off on this server until its encryption key is restored", ErrInvalid)
	}
	if device.SessionID == "" {
		return ErrInvalid
	}
	if err := check(device); err != nil {
		return err
	}
	if eligible, err := n.options.CheckSession(ctx, device.SessionID); err != nil || !eligible {
		return cmp.Or(err, ErrSession)
	}
	devices, err := n.store.PushDevices(ctx)
	if err != nil {
		return err
	}
	if len(devices) >= deviceLimit && !slices.ContainsFunc(devices, func(d domain.PushDevice) bool { return d.Endpoint == device.Endpoint }) {
		for _, previous := range devices {
			if previous.SessionID == "" {
				break
			}
			eligible, err := n.options.CheckSession(ctx, previous.SessionID)
			if err != nil {
				return err
			}
			if !eligible {
				if err := n.Forget(ctx, previous.Endpoint, previous.SessionID); err != nil {
					return err
				}
				break
			}
		}
	}
	n.registrations.Lock()
	defer n.registrations.Unlock()
	if onRelay(device) && n.confirmations.full() {
		stored, err := n.store.PushDevices(ctx)
		if err != nil {
			return err
		}
		n.confirmations.keep(stored)
	}
	if err := n.store.SavePushDevice(ctx, device, domain.UnixMilli(time.Now().UnixMilli()), 0); err != nil {
		return err
	}
	// The session can end between the first check and the save, after its
	// cleanup ran. Check again before the save may push out another device.
	if eligible, err := n.options.CheckSession(ctx, device.SessionID); err != nil || !eligible {
		return errors.Join(cmp.Or(err, ErrSession), n.Forget(ctx, device.Endpoint, device.SessionID))
	}
	if err := n.store.TrimPushDevices(ctx, deviceLimit); err != nil {
		return err
	}
	n.confirmations.add(device)
	return nil
}

func (n *Notifier) Forget(ctx context.Context, endpoint, sessionID string) error {
	return n.store.DropPushDevice(ctx, endpoint, sessionID)
}

func (n *Notifier) forgetGone(ctx context.Context, previous domain.PushDevice) error {
	n.registrations.Lock()
	defer n.registrations.Unlock()
	devices, err := n.store.PushDevices(ctx)
	if err != nil || !slices.Contains(devices, previous) {
		return err
	}
	return n.Forget(ctx, previous.Endpoint, previous.SessionID)
}

// ForgetSession drops the devices bound to a session that ended.
func (n *Notifier) ForgetSession(ctx context.Context, sessionID string) error {
	return n.store.DropSessionPushDevices(ctx, sessionID)
}

// Prune drops the devices whose sessions ended while the server was stopped.
func (n *Notifier) Prune(ctx context.Context) error {
	devices, err := n.store.PushDevices(ctx)
	if err != nil {
		return err
	}
	for _, device := range devices {
		if device.SessionID == "" {
			continue
		}
		eligible, err := n.options.CheckSession(ctx, device.SessionID)
		if err != nil {
			return err
		}
		if !eligible {
			if err := n.store.DropSessionPushDevices(ctx, device.SessionID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (n *Notifier) RenewSession(ctx context.Context, previous, current string) {
	if previous == "" || current == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, n.options.Timeout)
	defer cancel()
	if eligible, err := n.options.CheckSession(ctx, current); err != nil || !eligible {
		n.log.Error().Err(err).Msg("could not confirm the new sign-in for notifications")
		return
	}
	if err := n.store.RenewPushSession(ctx, previous, current); err != nil {
		n.log.Error().Err(err).Msg("could not renew notifications after the password changed")
		return
	}
	n.confirmations.addStored()
}

func (n *Notifier) Run(ctx context.Context, watch func(context.Context) (Feed, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Go(func() { n.deliverQueued(ctx) })
	workers.Go(func() { n.alertQueued(ctx) })
	workers.Go(func() { n.confirmQueued(ctx) })
	defer func() { cancel(); workers.Wait() }()
	for {
		feed, err := watch(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("watch for lines to notify about: %w", err)
		}
		lagged := n.follow(ctx, feed)
		feed.Close()
		if !lagged {
			return nil
		}
		n.log.Warn().Msg("notifications fell behind the event feed and start again")
	}
}

func (n *Notifier) quiet() bool {
	return n.options.DoNotDisturb != nil && n.options.DoNotDisturb()
}

func (n *Notifier) follow(ctx context.Context, feed Feed) (lagged bool) {
	waiting := make(map[domain.BufferID]held)
	timer := time.NewTimer(n.options.Hold)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-feed.Lagged():
			return true
		case event := <-feed.Events():
			switch event := event.(type) {
			case domain.MessageAppended:
				if !event.Message.Highlight || n.quiet() {
					continue
				}
				alerted := n.listening()
				if alerted {
					send(n.alerts, event.Message, n.log)
				}
				due := time.Now().Add(n.options.Hold)
				if earlier, known := waiting[event.Message.Buffer]; known {
					due = earlier.due
				}
				waiting[event.Message.Buffer] = held{message: event.Message, due: due, alerted: alerted}
			case domain.PreferencesChanged:
				if event.Preferences.Quiet(domain.UnixMilli(time.Now().UnixMilli())) {
					clear(waiting)
				}
			case domain.BufferChanged:
				if event.Buffer.Muted || event.Buffer.Closed {
					delete(waiting, event.Buffer.ID)
				}
			case domain.BufferRemoved:
				delete(waiting, event.ID)
			case domain.ReadChanged:
				if entry, known := waiting[event.State.Buffer]; known &&
					(max(event.State.ReadUpTo, event.State.MentionsUpTo) >= entry.message.ID || slices.Contains(event.State.ReadMentions, entry.message.ID)) {
					delete(waiting, event.State.Buffer)
				}
			}
		case now := <-timer.C:
			var ready []held
			for buffer, entry := range waiting {
				if !entry.due.After(now) {
					ready = append(ready, entry)
					delete(waiting, buffer)
				}
			}
			slices.SortFunc(ready, func(a, b held) int { return cmp.Compare(a.message.ID, b.message.ID) })
			listening := n.listening()
			for _, entry := range ready {
				if !entry.alerted && listening {
					send(n.alerts, entry.message, n.log)
				}
				send(n.queue, entry.message, n.log)
			}
		}
		rearm(timer, waiting)
	}
}

func rearm(timer *time.Timer, waiting map[domain.BufferID]held) {
	timer.Stop()
	var next time.Time
	for _, entry := range waiting {
		if next.IsZero() || entry.due.Before(next) {
			next = entry.due
		}
	}
	if !next.IsZero() {
		timer.Reset(max(time.Until(next), 0))
	}
}

func send(queue chan<- domain.Message, message domain.Message, log zerolog.Logger) {
	select {
	case queue <- message:
	default:
		log.Warn().Int64("message", int64(message.ID)).Msg("too many notifications are waiting, so this one is dropped")
	}
}

func (n *Notifier) deliverQueued(ctx context.Context) {
	jobs := &deliveries{slots: make(chan struct{}, queueSize*deviceLimit)}
	defer jobs.running.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case message := <-n.queue:
			n.deliver(ctx, jobs, message)
		}
	}
}

func (n *Notifier) alertQueued(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case message := <-n.alerts:
			if note, ok := n.prepare(ctx, message); ok {
				n.announce(note)
			}
		}
	}
}

func (n *Notifier) prepare(parent context.Context, message domain.Message) (Note, bool) {
	ctx, cancel := context.WithTimeout(parent, n.options.Timeout)
	defer cancel()
	buffer, err := n.buffers.BufferMeta(ctx, message.Buffer)
	if err != nil {
		n.log.Error().Err(err).Msg("could not load the buffer of a notification")
		return Note{}, false
	}
	if n.quiet() || buffer.Muted || buffer.Closed || n.read(ctx, buffer, message.ID) {
		return Note{}, false
	}
	return describe(message, buffer), true
}

func (n *Notifier) read(ctx context.Context, buffer domain.Buffer, message domain.MessageID) bool {
	if max(buffer.ReadUpTo, buffer.MentionsUpTo) >= message {
		return true
	}
	read, err := n.buffers.MentionRead(ctx, message)
	if err != nil {
		n.log.Warn().Err(err).Msg("could not check whether a mention was read")
	}
	return read
}

func (n *Notifier) deliver(parent context.Context, jobs *deliveries, message domain.Message) {
	if n.keys.Private == "" {
		return
	}
	note, ok := n.prepare(parent, message)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(parent, n.options.Timeout)
	defer cancel()
	devices, err := n.store.PushDevices(ctx)
	if err != nil {
		n.log.Error().Err(err).Msg("could not load the devices to notify")
		return
	}
	var sending sync.WaitGroup
	for _, device := range devices {
		if device.SessionID == "" {
			continue
		}
		n.dispatch(parent, jobs, &sending, &delivery{device, note})
	}
	sending.Wait()
}

func SessionTag(id string) string {
	digest := sha256.Sum256([]byte("push:" + id))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func topicOf(buffer domain.BufferID) string {
	return base64.URLEncoding.EncodeToString(binary.BigEndian.AppendUint64([]byte{'b'}, uint64(buffer)))
}

func describe(message domain.Message, buffer domain.Buffer) Note {
	title := message.Nick + " in " + buffer.Name
	if buffer.Kind == domain.BufferQuery || message.Origin.Command == "INVITE" {
		title = message.Nick
	}
	body := message.Text
	if message.Kind == domain.KindAction {
		body = message.Nick + " " + message.Text
	}
	if runes := []rune(body); len(runes) > bodyRunes {
		body = string(runes[:bodyRunes]) + "…"
	}
	return Note{Title: title, Body: body, Buffer: message.Buffer, Kind: buffer.Kind, Message: message.ID}
}

func check(device domain.PushDevice) error {
	target, err := url.Parse(device.Endpoint)
	if err != nil || target.Scheme != "https" || target.Host == "" {
		return fmt.Errorf("%w: the push address must be an https address", ErrInvalid)
	}
	point, err := decodeKey(device.P256dh)
	if err != nil {
		return fmt.Errorf("%w: the device key is not base64", ErrInvalid)
	}
	if _, err := ecdh.P256().NewPublicKey(point); err != nil {
		return fmt.Errorf("%w: the device key is not a P-256 key", ErrInvalid)
	}
	secret, err := decodeKey(device.Auth)
	if err != nil || len(secret) != authBytes {
		return fmt.Errorf("%w: the device secret must be 16 bytes", ErrInvalid)
	}
	return nil
}

func decodeKey(key string) ([]byte, error) {
	key = strings.TrimRight(key, "=")
	if strings.ContainsAny(key, "+/") {
		return base64.RawStdEncoding.DecodeString(key)
	}
	return base64.RawURLEncoding.DecodeString(key)
}

func hostOf(endpoint string) string {
	target, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return target.Host
}
