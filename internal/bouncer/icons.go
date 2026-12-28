package bouncer

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/icons"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

type IconSource interface {
	Fetch(ctx context.Context, site string) (icons.Icon, error)
}

const (
	iconKept       = 30 * 24 * time.Hour
	iconRetryFirst = 30 * time.Minute
	iconRetryLast  = 24 * time.Hour
	iconPass       = time.Hour
)

func (b *Bouncer) siteOf(config domain.NetworkConfig) string {
	if site, ok := publicweb.Site(config.Website); ok {
		return site
	}
	return b.guessSite(config)
}

func (b *Bouncer) guessSite(config domain.NetworkConfig) string {
	server := config.Upstream
	if _, _, soju := sojuBinding(config); server == "" && !soju {
		server = config.Address
	}
	if server != "" && b.options.Websites != nil {
		server = b.options.Websites(config.Name, server)
	}
	site, _ := publicweb.Site(server)
	return site
}

func sojuBinding(config domain.NetworkConfig) (username, network string, ok bool) {
	bound, _, _ := strings.Cut(config.Account, "@")
	username, network, ok = strings.Cut(bound, "/")
	return username, network, ok && config.Secrets.AccountPassword != ""
}

func iconRetry(failures int) time.Duration {
	wait := iconRetryFirst
	for range max(failures-1, 0) {
		if wait >= iconRetryLast {
			break
		}
		wait *= 2
	}
	return min(wait, iconRetryLast)
}

func (b *Bouncer) loadSiteIcons(ctx context.Context) error {
	known, err := b.store.SiteIcons(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, icon := range known {
		b.sites[icon.Site] = icon
	}
	return nil
}

func (b *Bouncer) dressLocked(running *network) bool {
	site := b.siteOf(running.config)
	known := b.sites[site]
	if site == "" {
		known = domain.SiteIcon{}
	}
	changed := running.site != site || running.status.Icon != known.Hash || running.status.IconTone != known.Tone ||
		!slices.Equal(running.status.Ignored, running.config.Ignored)
	running.site, running.status.Icon, running.status.IconTone = site, known.Hash, known.Tone
	running.status.Ignored = slices.Clone(running.config.Ignored)
	return changed
}

func (b *Bouncer) wakeIcons() {
	select {
	case b.iconWake <- struct{}{}:
	default:
	}
}

func (b *Bouncer) NetworkIcon(ctx context.Context, id domain.NetworkID) ([]byte, string, error) {
	running, err := b.running(id)
	if err != nil {
		return nil, "", err
	}
	b.mu.RLock()
	site := running.site
	b.mu.RUnlock()
	if site == "" {
		return nil, "", fmt.Errorf("%w: network %d has no website", history.ErrNotFound, id)
	}
	return b.reader.SiteIconImage(ctx, site)
}

func (b *Bouncer) fetchIcons(ctx context.Context, source IconSource) {
	pass := time.NewTicker(iconPass)
	defer pass.Stop()
	for {
		for {
			site, due := b.dueSite(time.Now())
			if !due {
				break
			}
			icon, fetchErr := source.Fetch(ctx, site)
			if ctx.Err() != nil {
				return
			}
			if _, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
				return struct{}{}, b.placeIcon(ctx, site, icon, fetchErr)
			}); err != nil {
				b.log.Warn().Err(err).Str("site", site).Msg("the website icon could not be saved")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-b.iconWake:
		case <-pass.C:
		}
	}
}

func (b *Bouncer) dueSite(now time.Time) (string, bool) {
	if !b.preferences().NetworkIcons {
		return "", false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	wanted := make(map[string]bool, len(b.networks))
	for _, running := range b.networks {
		if running.site != "" {
			wanted[running.site] = true
		}
	}
	for _, site := range slices.Sorted(maps.Keys(wanted)) {
		known, seen := b.sites[site]
		if !seen {
			return site, true
		}
		if now.UnixMilli() < int64(known.RetryAt) {
			continue
		}
		if known.Hash == "" || now.Sub(time.UnixMilli(int64(known.FetchedAt))) >= iconKept {
			return site, true
		}
	}
	return "", false
}

func (b *Bouncer) placeIcon(ctx context.Context, site string, icon icons.Icon, fetchErr error) error {
	now := time.Now()
	b.mu.RLock()
	known := b.sites[site]
	b.mu.RUnlock()
	known.Site = site
	var saveErr error
	if fetchErr == nil {
		fetched := domain.SiteIcon{Site: site, Hash: icon.Hash, Tone: string(icon.Tone), FetchedAt: domain.UnixMilli(now.UnixMilli())}
		if saveErr = b.store.SaveSiteIcon(ctx, fetched, icon.PNG); saveErr == nil {
			known = fetched
			b.log.Info().Str("site", site).Str("icon", icon.Hash).Msg("website icon fetched")
		}
	}
	if fetchErr != nil || saveErr != nil {
		known.Failures++
		known.RetryAt = domain.UnixMilli(now.Add(iconRetry(known.Failures)).UnixMilli())
		b.log.Info().Err(cmp.Or(fetchErr, saveErr)).Str("site", site).Int("failures", known.Failures).Msg("no website icon yet")
		if fetchErr != nil {
			saveErr = b.store.SaveSiteIconFailure(ctx, site, known.Failures, known.RetryAt)
		}
	}
	b.mu.Lock()
	b.sites[site] = known
	var changed []domain.Event
	for _, running := range b.networks {
		if running.site == site && b.dressLocked(running) {
			running.status.Revision++
			changed = append(changed, domain.NetworkChanged{Status: running.status})
		}
	}
	b.mu.Unlock()
	b.hub.Publish(changed...)
	return saveErr
}

func missingUpstream(config domain.NetworkConfig) (SojuLogin, string, bool) {
	username, name, soju := sojuBinding(config)
	if config.Upstream != "" || !soju {
		return SojuLogin{}, "", false
	}
	login := SojuLogin{pins: strings.Join(config.Pins, " "), allowOutdated: true, Address: config.Address, TLS: config.TLS, Username: username, Password: config.Secrets.AccountPassword}
	return login, strings.ToLower(name), true
}

func (b *Bouncer) findUpstreams(ctx context.Context) {
	lookups := map[SojuLogin]map[domain.NetworkID]string{}
	b.mu.RLock()
	for id, running := range b.networks {
		login, name, missing := missingUpstream(running.config)
		if !missing {
			continue
		}
		if lookups[login] == nil {
			lookups[login] = make(map[domain.NetworkID]string)
		}
		lookups[login][id] = name
	}
	b.mu.RUnlock()
	for login, missing := range lookups {
		found, err := listSoju(ctx, login, "")
		if err != nil {
			b.log.Info().Err(err).Str("address", login.Address).Msg("soju did not say which servers its networks use")
			continue
		}
		hosts := make(map[string]string, len(found))
		for _, upstream := range found {
			hosts[strings.ToLower(upstream.Name)] = upstream.Host
		}
		if _, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
			for id, name := range missing {
				running, err := b.running(id)
				if err != nil || hosts[name] == "" {
					continue
				}
				config := b.configOf(running)
				if current, network, ok := missingUpstream(config); !ok || current != login || network != name {
					continue
				}
				config.Upstream = hosts[name]
				if err := b.save(ctx, running, config); err != nil {
					return struct{}{}, err
				}
			}
			return struct{}{}, nil
		}); err != nil && ctx.Err() == nil {
			b.log.Warn().Err(err).Msg("the servers behind soju could not be saved")
		}
	}
}
