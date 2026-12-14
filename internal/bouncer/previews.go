package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/previews"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

type PreviewSource interface {
	Preview(ctx context.Context, link string, allow func(site string) error) (previews.Preview, error)
	Picture(ctx context.Context, token string) (previews.PictureData, error)
}

var errNoPreviews = errors.New("this blabbrr fetches no link previews")

func (b *Bouncer) ChoosePreviews(ctx context.Context, buffer domain.BufferID, choice domain.PreviewChoice) (domain.Buffer, error) {
	if !choice.Valid() {
		return domain.Buffer{}, fmt.Errorf("%w: previews can be %q, %q or the usual, not %q", ErrInvalid, domain.PreviewsOn, domain.PreviewsOff, choice)
	}
	return perform(ctx, b, func(ctx context.Context) (domain.Buffer, error) {
		changed, err := b.store.ChoosePreviews(ctx, buffer, choice)
		if err != nil {
			return domain.Buffer{}, err
		}
		b.hub.Publish(domain.BufferChanged{Buffer: changed})
		return changed, nil
	})
}

func (b *Bouncer) LinkPreview(ctx context.Context, buffer domain.BufferID, link string) (previews.Preview, error) {
	if b.options.Previews == nil {
		return previews.Preview{}, fmt.Errorf("%w: %w", previews.ErrRefused, errNoPreviews)
	}
	if err := b.settled(ctx); err != nil {
		return previews.Preview{}, err
	}
	chat, err := b.reader.BufferMeta(ctx, buffer)
	if err != nil {
		return previews.Preview{}, err
	}
	preferences := b.preferences()
	if !domain.PreviewsShown(preferences, chat) {
		return previews.Preview{}, fmt.Errorf("%w: link previews are off in %s", previews.ErrRefused, chat.Name)
	}
	own := b.networkSites()
	return b.options.Previews.Preview(ctx, link, func(site string) error {
		if slices.Contains(preferences.NeverPreview, site) {
			return fmt.Errorf("you chose never to preview %s", site)
		}
		if slices.Contains(own, site) {
			return fmt.Errorf("%s is the site of one of your networks", site)
		}
		return nil
	})
}

func (b *Bouncer) PreviewPicture(ctx context.Context, token string) (previews.PictureData, error) {
	if b.options.Previews == nil {
		return previews.PictureData{}, previews.ErrNoPicture
	}
	return b.options.Previews.Picture(ctx, token)
}

func (b *Bouncer) networkSites() []string {
	b.mu.RLock()
	configs := make([]domain.NetworkConfig, 0, len(b.networks))
	for _, running := range b.networks {
		configs = append(configs, running.config)
	}
	b.mu.RUnlock()
	var sites []string
	for _, config := range configs {
		for _, server := range []string{b.siteOf(config), config.Address, config.Upstream} {
			if site, ok := publicweb.Site(server); ok && !slices.Contains(sites, site) {
				sites = append(sites, site)
			}
		}
	}
	return sites
}
