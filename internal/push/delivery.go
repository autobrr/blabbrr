package push

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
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
)

type delivery struct {
	device domain.PushDevice
	note   Note
	lines  lines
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

func newDeliveries() *deliveries {
	return &deliveries{slots: make(chan struct{}, queueSize*deviceLimit)}
}

func (n *Notifier) dispatch(ctx context.Context, jobs *deliveries, first *sync.WaitGroup, job *delivery) {
	key := deliveryKey{job.device.Endpoint, job.note.Buffer}
	jobs.latest.Store(key, job)
	finish := func() { jobs.latest.CompareAndDelete(key, job) }
	current := func() bool {
		active, ok := jobs.latest.Load(key)
		return ok && active == job
	}
	refresh := func() bool {
		if !current() {
			return false
		}
		note, ok := n.prepare(ctx, job.lines)
		job.note = note
		return ok && current()
	}
	background := func(work func()) {
		release := func() { <-jobs.slots }
		select {
		case jobs.slots <- struct{}{}:
			jobs.running.Go(func() {
				defer release()
				work()
			})
		default:
			jobs.running.Go(func() {
				select {
				case jobs.slots <- struct{}{}:
					defer release()
				case <-ctx.Done():
					finish()
					return
				}
				if refresh() {
					work()
				} else {
					finish()
				}
			})
		}
	}
	phone := onRelay(job.device)
	retry := func() {
		defer finish()
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
		if refresh() {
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

type pushTransport struct {
	transport http.RoundTripper
	agent     string
}

func (c pushTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	request := r.Clone(r.Context())
	request.Header.Set("User-Agent", c.agent)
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
	if onRelay(device) {
		note.Kind = ""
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
