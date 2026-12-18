package push

import (
	"cmp"
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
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
	BufferMeta(ctx context.Context, id domain.BufferID) (domain.Buffer, error)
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
	Hold         time.Duration
	Timeout      time.Duration
	Client       *http.Client
}

type Note struct {
	Title   string           `json:"title"`
	Body    string           `json:"body"`
	Buffer  domain.BufferID  `json:"buffer"`
	Message domain.MessageID `json:"message"`
}

type Notifier struct {
	listeners sync.Map
	store     Store
	buffers   Buffers
	log       zerolog.Logger
	keys      domain.PushKeys
	options   Options
	queue     chan domain.Message
}

type held struct {
	message domain.Message
	due     time.Time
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
	if options.Client == nil {
		options.Client = &http.Client{}
	}
	return &Notifier{
		store:   store,
		buffers: buffers,
		log:     log,
		keys:    keys,
		options: options,
		queue:   make(chan domain.Message, queueSize),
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
	if err := n.store.SavePushDevice(ctx, device, domain.UnixMilli(time.Now().UnixMilli()), 0); err != nil {
		return err
	}
	// The session can end between the first check and the save, after its
	// cleanup ran. Check again before the save may push out another device.
	if eligible, err := n.options.CheckSession(ctx, device.SessionID); err != nil || !eligible {
		return errors.Join(cmp.Or(err, ErrSession), n.Forget(ctx, device.Endpoint, device.SessionID))
	}
	return n.store.TrimPushDevices(ctx, deviceLimit)
}

func (n *Notifier) Forget(ctx context.Context, endpoint, sessionID string) error {
	return n.store.DropPushDevice(ctx, endpoint, sessionID)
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
	}
}

func (n *Notifier) Run(ctx context.Context, watch func(context.Context) (Feed, error)) error {
	delivered := make(chan struct{})
	go func() {
		defer close(delivered)
		n.deliverQueued(ctx)
	}()
	defer func() { <-delivered }()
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
				due := time.Now().Add(n.options.Hold)
				if earlier, known := waiting[event.Message.Buffer]; known {
					due = earlier.due
				}
				waiting[event.Message.Buffer] = held{message: event.Message, due: due}
			case domain.PreferencesChanged:
				if event.Preferences.Quiet(domain.UnixMilli(time.Now().UnixMilli())) {
					clear(waiting)
				}
			case domain.BufferChanged:
				if event.Buffer.Muted || event.Buffer.Closed {
					delete(waiting, event.Buffer.ID)
				}
			case domain.ReadChanged:
				if entry, known := waiting[event.State.Buffer]; known && event.State.ReadUpTo >= entry.message.ID {
					delete(waiting, event.State.Buffer)
				}
			}
		case now := <-timer.C:
			var ready []domain.Message
			for buffer, entry := range waiting {
				if !entry.due.After(now) {
					ready = append(ready, entry.message)
					delete(waiting, buffer)
				}
			}
			slices.SortFunc(ready, func(a, b domain.Message) int { return cmp.Compare(a.ID, b.ID) })
			for _, message := range ready {
				n.enqueue(message)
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

func (n *Notifier) enqueue(message domain.Message) {
	select {
	case n.queue <- message:
	default:
		n.log.Warn().Int64("message", int64(message.ID)).Msg("too many notifications are waiting, so this one is dropped")
	}
}

func (n *Notifier) deliverQueued(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case message := <-n.queue:
			n.deliver(ctx, message)
		}
	}
}

func (n *Notifier) deliver(ctx context.Context, message domain.Message) {
	ctx, cancel := context.WithTimeout(ctx, n.options.Timeout)
	defer cancel()
	buffer, err := n.buffers.BufferMeta(ctx, message.Buffer)
	if err != nil {
		n.log.Error().Err(err).Msg("could not load the buffer of a notification")
		return
	}
	if n.quiet() || buffer.Muted || buffer.Closed || buffer.ReadUpTo >= message.ID {
		return
	}
	note := describe(message, buffer)
	n.announce(note)
	if n.keys.Private == "" {
		return
	}
	devices, err := n.store.PushDevices(ctx)
	if err != nil {
		n.log.Error().Err(err).Msg("could not load the devices to notify")
		return
	}
	var sending sync.WaitGroup
	for _, device := range devices {
		if device.SessionID != "" {
			sending.Go(func() { n.send(ctx, device, note) })
		}
	}
	sending.Wait()
}

func SessionTag(id string) string {
	digest := sha256.Sum256([]byte("push:" + id))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func (n *Notifier) send(ctx context.Context, device domain.PushDevice, note Note) {
	payload, err := json.Marshal(struct {
		Note
		Session string `json:"session"`
	}{note, SessionTag(device.SessionID)})
	if err != nil {
		n.log.Error().Err(err).Msg("could not encode a notification")
		return
	}
	if eligible, err := n.options.CheckSession(ctx, device.SessionID); err != nil || !eligible {
		if err != nil {
			n.log.Error().Err(err).Msg("could not check a notification session")
		}
		return
	}
	response, err := webpush.SendNotificationWithContext(ctx, payload,
		&webpush.Subscription{Endpoint: device.Endpoint, Keys: webpush.Keys{P256dh: device.P256dh, Auth: device.Auth}},
		&webpush.Options{
			HTTPClient:      n.options.Client,
			Subscriber:      n.options.Contact,
			Topic:           topicOf(note.Buffer),
			TTL:             ttlSeconds,
			Urgency:         webpush.UrgencyHigh,
			VAPIDPublicKey:  n.keys.Public,
			VAPIDPrivateKey: n.keys.Private,
		})
	if err != nil {
		n.log.Warn().Err(err).Str("host", hostOf(device.Endpoint)).Msg("a notification could not be sent")
		return
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, reasonBytes))
	switch {
	case response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone:
		if err := n.store.DropPushDevice(ctx, device.Endpoint, device.SessionID); err != nil {
			n.log.Error().Err(err).Msg("could not forget a device that is gone")
		}
	case response.StatusCode >= http.StatusMultipleChoices:
		n.log.Warn().Int("status", response.StatusCode).Str("host", hostOf(device.Endpoint)).
			Str("reason", strings.ToValidUTF8(strings.TrimSpace(string(answer)), "")).
			Msg("the push service refused a notification")
	default:
		n.log.Info().Int("status", response.StatusCode).Str("host", hostOf(device.Endpoint)).Msg("a notification went to the push service")
	}
}

func topicOf(buffer domain.BufferID) string {
	return base64.URLEncoding.EncodeToString(binary.BigEndian.AppendUint64([]byte{'b'}, uint64(buffer)))
}

func describe(message domain.Message, buffer domain.Buffer) Note {
	title := message.Nick + " in " + buffer.Name
	if buffer.Kind == domain.BufferQuery {
		title = message.Nick
	}
	body := message.Text
	if message.Kind == domain.KindAction {
		body = message.Nick + " " + message.Text
	}
	if runes := []rune(body); len(runes) > bodyRunes {
		body = string(runes[:bodyRunes]) + "…"
	}
	return Note{Title: title, Body: body, Buffer: message.Buffer, Message: message.ID}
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
