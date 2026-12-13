package prefs

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var statusModes = []domain.StatusMode{domain.StatusGrouped, domain.StatusEach, domain.StatusHidden}

var networkClicks = []domain.NetworkClick{domain.NetworkClickMessages, domain.NetworkClickFold}

const maxHiddenSites = 500

func Default() domain.Preferences {
	return domain.Preferences{StatusMessages: domain.StatusGrouped, NetworkClick: domain.NetworkClickMessages, NetworkIcons: true, GatherMuted: true}
}

func Decode(document []byte) domain.Preferences {
	decoded := Default()
	var loose struct {
		DoNotDisturbUntil domain.UnixMilli `json:"doNotDisturbUntil"`
		Revision          int64            `json:"revision"`
		StatusMessages    string           `json:"statusMessages"`
		NetworkClick      string           `json:"networkClick"`
		NetworkIcons      *bool            `json:"networkIcons"`
		GatherMuted       *bool            `json:"gatherMuted"`
		LinkPreviews      bool             `json:"linkPreviews"`
		NeverPreview      []string         `json:"neverPreview"`
	}
	if len(document) == 0 || json.Unmarshal(document, &loose) != nil {
		return decoded
	}
	decoded.Revision = max(loose.Revision, 0)
	if validPause(loose.DoNotDisturbUntil) {
		decoded.DoNotDisturbUntil = loose.DoNotDisturbUntil
	}
	if mode := domain.StatusMode(loose.StatusMessages); validStatus(mode) {
		decoded.StatusMessages = mode
	}
	if click := domain.NetworkClick(loose.NetworkClick); slices.Contains(networkClicks, click) {
		decoded.NetworkClick = click
	}
	if loose.NetworkIcons != nil {
		decoded.NetworkIcons = *loose.NetworkIcons
	}
	if loose.GatherMuted != nil {
		decoded.GatherMuted = *loose.GatherMuted
	}
	decoded.LinkPreviews = loose.LinkPreviews
	for _, site := range loose.NeverPreview {
		decoded.NeverPreview = hide(decoded.NeverPreview, site)
	}
	return decoded
}

func Encode(preferences domain.Preferences) ([]byte, error) {
	return json.Marshal(preferences)
}

func validPause(until domain.UnixMilli) bool {
	return until >= -1 && until <= 253402300799999
}

func Apply(current domain.Preferences, change domain.PreferencesChange) (domain.Preferences, error) {
	next := current
	if change.DoNotDisturbUntil != nil {
		if !validPause(*change.DoNotDisturbUntil) {
			return current, errors.New("choose a valid time to resume alerts")
		}
		next.DoNotDisturbUntil = *change.DoNotDisturbUntil
	}
	if change.StatusMessages != nil {
		if !validStatus(*change.StatusMessages) {
			return current, fmt.Errorf("status messages can be %q, %q or %q, not %q", domain.StatusGrouped, domain.StatusEach, domain.StatusHidden, *change.StatusMessages)
		}
		next.StatusMessages = *change.StatusMessages
	}
	if change.NetworkClick != nil {
		if !slices.Contains(networkClicks, *change.NetworkClick) {
			return current, fmt.Errorf("a click on a network name can open its %q or %q its channels, not %q", domain.NetworkClickMessages, domain.NetworkClickFold, *change.NetworkClick)
		}
		next.NetworkClick = *change.NetworkClick
	}
	if change.NetworkIcons != nil {
		next.NetworkIcons = *change.NetworkIcons
	}
	if change.GatherMuted != nil {
		next.GatherMuted = *change.GatherMuted
	}
	if change.LinkPreviews != nil {
		next.LinkPreviews = *change.LinkPreviews
	}
	if change.NeverPreview != nil {
		if len(*change.NeverPreview) > maxHiddenSites {
			return current, fmt.Errorf("blabbrr keeps at most %d sites without previews, not %d", maxHiddenSites, len(*change.NeverPreview))
		}
		var sites []string
		for _, site := range *change.NeverPreview {
			if !plausibleSite(site) {
				return current, fmt.Errorf("%q is not a site name like example.com", site)
			}
			sites = hide(sites, site)
		}
		next.NeverPreview = sites
	}
	if same(next, current) {
		return current, nil
	}
	next.Revision = current.Revision + 1
	return next, nil
}

func hide(sites []string, site string) []string {
	if !plausibleSite(site) || len(sites) >= maxHiddenSites {
		return sites
	}
	index, found := slices.BinarySearch(sites, site)
	if found {
		return sites
	}
	return slices.Insert(slices.Clone(sites), index, site)
}

func plausibleSite(site string) bool {
	return len(site) <= 253 && strings.Contains(site, ".") && site == strings.ToLower(site) &&
		!strings.ContainsFunc(site, func(r rune) bool { return r <= ' ' || strings.ContainsRune("/:@?#", r) })
}

func same(left, right domain.Preferences) bool {
	leftDocument, leftErr := Encode(left)
	rightDocument, rightErr := Encode(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftDocument, rightDocument)
}

func validStatus(mode domain.StatusMode) bool {
	return slices.Contains(statusModes, mode)
}
