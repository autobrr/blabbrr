package push

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	RecordSize = 2048
	sealBytes  = 103
	retryDelay = 5 * time.Second
	relayHost  = "push.blabbrr.app"
	userAgent  = "blabbrr/dev (" + runtime.GOOS + " " + runtime.GOARCH + ")"
)

type delivery struct {
	device domain.PushDevice
	note   Note
}

type deliveryKey struct {
	address string
	buffer  domain.BufferID
}

type deliveries struct {
	latest  sync.Map
	slots   chan struct{}
	running sync.WaitGroup
}

func (n *Notifier) dispatch(ctx context.Context, jobs *deliveries, first *sync.WaitGroup, job *delivery) {
	key := deliveryKey{job.device.Endpoint, job.note.Buffer}
	jobs.latest.Store(key, job)
	finish := func() { jobs.latest.CompareAndDelete(key, job) }
	current := func() bool {
		active, ok := jobs.latest.Load(key)
		return ok && active == job
	}
	background := func(work func()) {
		select {
		case jobs.slots <- struct{}{}:
			jobs.running.Go(func() {
				defer func() { <-jobs.slots }()
				work()
			})
		default:
			finish()
			n.log.Warn().Msg("too many notifications are waiting for a push service")
		}
	}
	phone := strings.EqualFold(hostOf(job.device.Endpoint), relayHost)
	retry := func() {
		defer finish()
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
		if !current() || n.quiet() {
			return
		}
		check, cancel := context.WithTimeout(ctx, n.options.Timeout)
		defer cancel()
		buffer, err := n.buffers.BufferMeta(check, job.note.Buffer)
		if err == nil && !buffer.Closed && !buffer.Muted && max(buffer.ReadUpTo, buffer.MentionsUpTo) < job.note.Message && current() {
			n.send(ctx, job)
		}
	}
	attempt := func() {
		if !current() || !n.send(ctx, job) {
			finish()
			return
		}
		if phone {
			retry()
		} else {
			background(retry)
		}
	}
	if phone {
		background(attempt)
	} else {
		first.Go(attempt)
	}
}

type pushTransport struct{ transport http.RoundTripper }

func (c pushTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	request := r.Clone(r.Context())
	request.Header.Set("User-Agent", userAgent)
	return c.transport.RoundTrip(request)
}

func encode(note Note, session string) ([]byte, error) {
	alert := struct {
		Note
		Session string `json:"session"`
	}{note, SessionTag(session)}
	for {
		payload, err := json.Marshal(alert)
		if err != nil || len(payload) <= RecordSize-sealBytes {
			return payload, err
		}
		title := []rune(alert.Title)
		if len(title) <= 1 {
			return nil, webpush.ErrMaxPadExceeded
		}
		alert.Title = string(title[:(len(title)-1)/2]) + "…"
	}
}

func (n *Notifier) send(ctx context.Context, job *delivery) bool {
	ctx, cancel := context.WithTimeout(ctx, n.options.Timeout)
	defer cancel()
	device := job.device
	note := job.note
	if strings.EqualFold(hostOf(device.Endpoint), relayHost) {
		if count, err := n.buffers.UnreadMentions(ctx); err == nil {
			note.Mentions = count
		} else {
			n.log.Warn().Err(err).Msg("could not count unread mentions for a notification")
		}
	}
	payload, err := encode(note, device.SessionID)
	if err != nil {
		n.log.Error().Err(err).Msg("could not encode a notification")
		return false
	}
	registered, err := n.store.PushDevices(ctx)
	if err != nil || !slices.Contains(registered, device) {
		if err != nil {
			n.log.Error().Err(err).Msg("could not check a notification device")
		}
		return false
	}
	if eligible, err := n.options.CheckSession(ctx, device.SessionID); err != nil || !eligible {
		if err != nil {
			n.log.Error().Err(err).Msg("could not check a notification session")
		}
		return false
	}
	response, err := webpush.SendNotificationWithContext(ctx, payload,
		&webpush.Subscription{Endpoint: device.Endpoint, Keys: webpush.Keys{P256dh: device.P256dh, Auth: device.Auth}},
		&webpush.Options{
			HTTPClient:      n.options.Client,
			RecordSize:      RecordSize,
			Subscriber:      n.options.Contact,
			Topic:           topicOf(job.note.Buffer),
			TTL:             ttlSeconds,
			Urgency:         webpush.UrgencyHigh,
			VAPIDPublicKey:  n.keys.Public,
			VAPIDPrivateKey: n.keys.Private,
		})
	host := hostOf(device.Endpoint)
	if err != nil {
		n.log.Warn().Str("host", host).Msg("a notification could not be sent")
		_, transportError := errors.AsType[*url.Error](err)
		return transportError && response == nil
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, reasonBytes))
	switch response.StatusCode {
	case http.StatusNotFound, http.StatusGone:
		if err := n.forgetGone(ctx, device); err != nil {
			n.log.Error().Err(err).Msg("could not forget a device that is gone")
		}
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		n.log.Warn().Int("status", response.StatusCode).Str("host", host).Msg("the push service is unavailable")
		return true
	default:
		if response.StatusCode >= http.StatusMultipleChoices {
			n.log.Warn().Int("status", response.StatusCode).Str("host", host).
				Str("reason", strings.ToValidUTF8(strings.TrimSpace(string(answer)), "")).
				Msg("the push service refused a notification")
		}
	}
	return false
}
