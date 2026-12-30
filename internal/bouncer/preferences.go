package bouncer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/prefs"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

func (b *Bouncer) DoNotDisturb() bool {
	return b.preferences().Quiet(domain.UnixMilli(time.Now().UnixMilli()))
}

func (b *Bouncer) AlertAtOnce() bool {
	return b.preferences().AlertTiming == domain.AlertAlways
}

func (b *Bouncer) Preferences(ctx context.Context) (domain.Preferences, error) {
	if err := b.settled(ctx); err != nil {
		return domain.Preferences{}, err
	}
	return b.preferences(), nil
}

func (b *Bouncer) preferences() domain.Preferences {
	if stored := b.prefs.Load(); stored != nil {
		return *stored
	}
	return prefs.Default()
}

func (b *Bouncer) ChangePreferences(ctx context.Context, change domain.PreferencesChange) (domain.Preferences, error) {
	return perform(ctx, b, func(runCtx context.Context) (domain.Preferences, error) {
		current := b.preferences()
		if change.NeverPreview != nil {
			sites := make([]string, 0, len(*change.NeverPreview))
			for _, named := range *change.NeverPreview {
				site, ok := publicweb.Site(named)
				if !ok {
					return current, fmt.Errorf("%w: blabbrr cannot tell which site %q is", ErrInvalid, named)
				}
				sites = append(sites, site)
			}
			change.NeverPreview = &sites
		}
		next, err := prefs.Apply(current, change)
		if errors.Is(err, prefs.ErrAppearanceShared) || errors.Is(err, prefs.ErrAppearanceUnshared) {
			return current, fmt.Errorf("%w: %w", ErrConflict, err)
		}
		if err != nil {
			return current, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		if next.Revision == current.Revision {
			return current, nil
		}
		document, err := prefs.Encode(next)
		if err != nil {
			return current, err
		}
		if err := b.store.SavePreferencesDocument(runCtx, document); err != nil {
			return current, err
		}
		b.prefs.Store(&next)
		b.hub.Publish(domain.PreferencesChanged{Preferences: next})
		if next.NetworkIcons && !current.NetworkIcons {
			b.wakeIcons()
		}
		return next, nil
	})
}

func (b *Bouncer) loadPreferences(ctx context.Context) error {
	document, err := b.store.PreferencesDocument(ctx)
	if err != nil {
		return err
	}
	loaded := prefs.Decode(document)
	b.prefs.Store(&loaded)
	return nil
}
