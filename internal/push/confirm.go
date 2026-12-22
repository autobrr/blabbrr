package push

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

const storedPhones = ""

var confirmDelays = [...]time.Duration{time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour}

type confirmation struct {
	address string
	due     time.Time
	failed  int
}

type confirmations struct {
	mu      guard.Mutex
	pending map[string]*confirmation
	added   chan struct{}
}

func (c *confirmations) add(device domain.PushDevice) {
	if !onRelay(device) {
		return
	}
	c.mu.Lock()
	c.pending[device.Endpoint] = &confirmation{address: device.Endpoint, due: time.Now()}
	c.mu.Unlock()
	c.wake()
}

func (c *confirmations) addMissing(stored []domain.PushDevice) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, device := range stored {
		if onRelay(device) && c.pending[device.Endpoint] == nil {
			c.pending[device.Endpoint] = &confirmation{address: device.Endpoint, due: time.Now()}
		}
	}
}

func (c *confirmations) addStored() {
	c.mu.Lock()
	c.pending[storedPhones] = &confirmation{address: storedPhones}
	c.mu.Unlock()
	c.wake()
}

func (c *confirmations) full() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending) >= deviceLimit
}

func (c *confirmations) keep(stored []domain.PushDevice) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.pending, func(address string, _ *confirmation) bool {
		return address != storedPhones &&
			!slices.ContainsFunc(stored, func(device domain.PushDevice) bool { return device.Endpoint == address })
	})
}

func (c *confirmations) wake() {
	select {
	case c.added <- struct{}{}:
	default:
	}
}

func (c *confirmations) next() *confirmation {
	c.mu.Lock()
	defer c.mu.Unlock()
	var first *confirmation
	for _, job := range c.pending {
		if first == nil || job.due.Before(first.due) {
			first = job
		}
	}
	return first
}

func (c *confirmations) settle(job *confirmation, done bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[job.address] != job {
		return
	}
	if done {
		delete(c.pending, job.address)
		return
	}
	job.due = time.Now().Add(confirmDelays[min(job.failed, len(confirmDelays)-1)])
	job.failed++
}

func onRelay(device domain.PushDevice) bool {
	return strings.EqualFold(hostOf(device.Endpoint), relayHost)
}

func (n *Notifier) confirmQueued(ctx context.Context) {
	if n.keys.Private == "" {
		return
	}
	n.confirmations.addStored()
	for {
		job := n.confirmations.next()
		var due <-chan time.Time
		if job != nil {
			due = time.After(time.Until(job.due))
		}
		select {
		case <-ctx.Done():
			return
		case <-n.confirmations.added:
		case <-due:
			n.confirmNext(ctx)
		}
	}
}

func (n *Notifier) confirmNext(ctx context.Context) {
	select {
	case n.options.Confirming <- struct{}{}:
		defer func() { <-n.options.Confirming }()
	case <-ctx.Done():
		return
	}
	job := n.confirmations.next()
	if job == nil || time.Now().Before(job.due) {
		return
	}
	if job.address == storedPhones {
		n.confirmations.settle(job, n.queueStored(ctx))
		return
	}
	n.confirmations.settle(job, n.confirm(ctx, job.address))
}

func (n *Notifier) queueStored(parent context.Context) (done bool) {
	ctx, cancel := context.WithTimeout(parent, n.options.Timeout)
	defer cancel()
	devices, err := n.store.PushDevices(ctx)
	if err != nil {
		n.log.Error().Err(err).Msg("could not load the phones to confirm with the push relay")
		return false
	}
	n.confirmations.addMissing(devices)
	return true
}

type confirmClient struct {
	*http.Client
}

func (c confirmClient) Do(signed *http.Request) (*http.Response, error) {
	signed.Method = http.MethodPatch
	signed.Header = http.Header{"Authorization": signed.Header["Authorization"]}
	signed.Body, signed.GetBody, signed.ContentLength = http.NoBody, nil, 0
	return c.Client.Do(signed) //nolint:gosec // G704: confirmations.add takes only addresses at relayHost
}

func (n *Notifier) signedIn(ctx context.Context, address string) (*domain.PushDevice, error) {
	devices, err := n.store.PushDevices(ctx)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(devices, func(device domain.PushDevice) bool { return device.Endpoint == address })
	if at < 0 {
		return nil, nil
	}
	if eligible, err := n.options.CheckSession(ctx, devices[at].SessionID); err != nil || !eligible {
		return nil, err
	}
	return &devices[at], nil
}

func (n *Notifier) confirm(parent context.Context, address string) (done bool) {
	ctx, cancel := context.WithTimeout(parent, n.options.Timeout)
	defer cancel()
	device, err := n.signedIn(ctx, address)
	if err != nil {
		n.log.Error().Err(err).Msg("could not check a phone to confirm with the push relay")
		return false
	}
	if device == nil {
		return true
	}
	target := &webpush.Subscription{Endpoint: address, Keys: webpush.Keys{P256dh: device.P256dh, Auth: device.Auth}}
	response, err := webpush.SendNotificationWithContext(ctx, nil, target, &webpush.Options{
		HTTPClient:      confirmClient{n.options.Client},
		Subscriber:      defaultContact,
		VAPIDPublicKey:  n.keys.Public,
		VAPIDPrivateKey: n.keys.Private,
	})
	if err != nil {
		if parent.Err() == nil {
			n.log.Warn().Msg("the push relay did not answer, so a phone waits to be confirmed")
		}
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		n.log.Warn().Int("status", response.StatusCode).Msg("the push relay did not confirm a phone, which stays registered")
		return false
	}
	return true
}
