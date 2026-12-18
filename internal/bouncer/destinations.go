package bouncer

import (
	"context"
	"maps"
	"slices"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

type UploadDestinations struct {
	services []string
	saved    *history.UploadDestinations
	changes  *hub.Hub
}

// NewUploadDestinations serves the upload destinations of one user's store to
// the sessions that checkSession admits.
func NewUploadDestinations(store *history.Store, checkSession func(context.Context, string) (bool, error), policy history.UploadPolicy) *UploadDestinations {
	return &UploadDestinations{services: slices.Sorted(maps.Keys(policy)), saved: store.UploadDestinations(checkSession, policy), changes: hub.New()}
}

func (d *UploadDestinations) Services() []string { return slices.Clone(d.services) }

func (d *UploadDestinations) List(ctx context.Context, session string) (history.UploadCollection, error) {
	return d.saved.List(ctx, session)
}

func (d *UploadDestinations) Connect(ctx context.Context, session string) (history.UploadCollection, *hub.Subscription, error) {
	sub := d.changes.Subscribe(subscriberQueue)
	list, err := d.saved.List(ctx, session)
	if err != nil {
		sub.Close()
		return history.UploadCollection{}, nil, err
	}
	return list, sub, nil
}

func (d *UploadDestinations) Add(ctx context.Context, session, name string, endpoint history.UploadEndpoint, apiKey string) (history.UploadDestination, error) {
	saved, err := d.saved.Add(ctx, session, name, endpoint, apiKey)
	if err == nil {
		d.changes.Publish(domain.UploadDestinationsChanged{})
	}
	return saved, err
}

func (d *UploadDestinations) Edit(ctx context.Context, session string, v history.UploadVersion, edit history.UploadEdit) (history.UploadDestination, error) {
	saved, changed, err := d.saved.Edit(ctx, session, v, edit)
	if changed {
		d.changes.Publish(domain.UploadDestinationsChanged{})
	}
	return saved, err
}

func (d *UploadDestinations) Remove(ctx context.Context, session string, v history.UploadVersion) error {
	if err := d.saved.Remove(ctx, session, v); err != nil {
		return err
	}
	d.changes.Publish(domain.UploadDestinationsChanged{})
	return nil
}

func (d *UploadDestinations) Grant(ctx context.Context, session string, v history.UploadVersion, file history.PreparedUpload) (history.UploadGrant, error) {
	return d.saved.Grant(ctx, session, v, file)
}

func (d *UploadDestinations) SaveGuest(ctx context.Context, session string, v history.UploadVersion, token string) error {
	saved, err := d.saved.SaveGuest(ctx, session, v, token)
	if saved {
		d.changes.Publish(domain.UploadDestinationsChanged{})
	}
	return err
}

func (d *UploadDestinations) SetDefault(ctx context.Context, session string, v history.UploadVersion) error {
	if err := d.saved.SetDefault(ctx, session, v); err != nil {
		return err
	}
	d.changes.Publish(domain.UploadDestinationsChanged{})
	return nil
}
