package bouncer

import (
	"context"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
)

type UploadDestinations struct {
	saved   *history.UploadDestinations
	changes *hub.Hub
}

func NewUploadDestinations(store *history.Store, accounts *auth.Accounts, policy history.UploadPolicy) *UploadDestinations {
	return &UploadDestinations{saved: store.UploadDestinations(accounts.AllowsSession, policy), changes: hub.New()}
}

func (d *UploadDestinations) Connect(ctx context.Context, session string) ([]history.UploadDestination, *hub.Subscription, error) {
	sub := d.changes.Subscribe(subscriberQueue)
	list, err := d.saved.List(ctx, session)
	if err != nil {
		sub.Close()
		return nil, nil, err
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
