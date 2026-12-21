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

var imageModes = []domain.ImageMode{domain.ImageOptimized, domain.ImageResolution}
var imageFormats = []domain.ImageFormat{domain.ImageWebP, domain.ImageJPEG, domain.ImagePNG}
var imageQualities = []int{70, 85, 95}
var imageEdges = []int{1024, 2048, 4096}

var statusModes = []domain.StatusMode{domain.StatusGrouped, domain.StatusEach, domain.StatusHidden}

var networkClicks = []domain.NetworkClick{domain.NetworkClickMessages, domain.NetworkClickFold}
var unreadBadges = []domain.UnreadBadges{domain.BadgesAll, domain.BadgesMentions}
var gifPlayback = []domain.GIFPlayback{domain.GIFAutomatic, domain.GIFHoverOrTap}

const maxHiddenSites = 500

func Default() domain.Preferences {
	return domain.Preferences{
		ImageMode: domain.ImageOptimized, ImageFormat: domain.ImageWebP, ImageQuality: 85, ImageEdge: 2048,
		StatusMessages: domain.StatusGrouped, NetworkClick: domain.NetworkClickMessages, NetworkIcons: true, GatherMuted: true, Emoticons: true,
		UnreadBadges: domain.BadgesAll, GIFPlayback: domain.GIFAutomatic,
	}
}

func Decode(document []byte) domain.Preferences {
	decoded := Default()
	var loose struct {
		ImageMode    domain.ImageMode   `json:"imageMode"`
		ImageFormat  domain.ImageFormat `json:"imageFormat"`
		ImageQuality int                `json:"imageQuality"`
		ImageEdge    int                `json:"imageEdge"`

		DoNotDisturbUntil domain.UnixMilli `json:"doNotDisturbUntil"`
		Revision          int64            `json:"revision"`
		StatusMessages    string           `json:"statusMessages"`
		NetworkClick      string           `json:"networkClick"`
		NetworkIcons      *bool            `json:"networkIcons"`
		UnreadBadges      any              `json:"unreadBadges"`
		GatherMuted       *bool            `json:"gatherMuted"`
		Emoticons         *bool            `json:"emoticons"`
		EmojiTone         int              `json:"emojiTone"`
		LinkPreviews      bool             `json:"linkPreviews"`
		GIFPlayback       any              `json:"gifPlayback"`
		NeverPreview      []string         `json:"neverPreview"`
	}
	if len(document) == 0 || json.Unmarshal(document, &loose) != nil {
		return decoded
	}
	if slices.Contains(imageModes, loose.ImageMode) {
		decoded.ImageMode = loose.ImageMode
	}
	if slices.Contains(imageFormats, loose.ImageFormat) {
		decoded.ImageFormat = loose.ImageFormat
	}
	if slices.Contains(imageQualities, loose.ImageQuality) {
		decoded.ImageQuality = loose.ImageQuality
	}
	if slices.Contains(imageEdges, loose.ImageEdge) {
		decoded.ImageEdge = loose.ImageEdge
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
	badges, _ := loose.UnreadBadges.(string)
	if mode := domain.UnreadBadges(badges); slices.Contains(unreadBadges, mode) {
		decoded.UnreadBadges = mode
	}
	if loose.GatherMuted != nil {
		decoded.GatherMuted = *loose.GatherMuted
	}
	if loose.Emoticons != nil {
		decoded.Emoticons = *loose.Emoticons
	}
	if loose.EmojiTone >= 0 && loose.EmojiTone <= 5 {
		decoded.EmojiTone = loose.EmojiTone
	}
	decoded.LinkPreviews = loose.LinkPreviews
	playback, _ := loose.GIFPlayback.(string)
	if mode := domain.GIFPlayback(playback); slices.Contains(gifPlayback, mode) {
		decoded.GIFPlayback = mode
	}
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
	if value := change.ImageMode; value != nil {
		if !slices.Contains(imageModes, *value) {
			return current, errors.New("choose Optimized or Original resolution")
		}
		next.ImageMode = *value
	}
	if value := change.ImageFormat; value != nil {
		if !slices.Contains(imageFormats, *value) {
			return current, errors.New("choose WebP, JPEG or PNG")
		}
		next.ImageFormat = *value
	}
	if value := change.ImageQuality; value != nil {
		if !slices.Contains(imageQualities, *value) {
			return current, errors.New("choose image quality 70, 85 or 95")
		}
		next.ImageQuality = *value
	}
	if value := change.ImageEdge; value != nil {
		if !slices.Contains(imageEdges, *value) {
			return current, errors.New("choose a longest edge of 1024, 2048 or 4096 px")
		}
		next.ImageEdge = *value
	}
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
	if value := change.UnreadBadges; value != nil {
		if !slices.Contains(unreadBadges, *value) {
			return current, errors.New("choose all unread messages or mentions only")
		}
		next.UnreadBadges = *value
	}
	if change.GatherMuted != nil {
		next.GatherMuted = *change.GatherMuted
	}
	if change.Emoticons != nil {
		next.Emoticons = *change.Emoticons
	}
	if tone := change.EmojiTone; tone != nil {
		if *tone < 0 || *tone > 5 {
			return current, errors.New("choose a skin tone from 0 to 5")
		}
		next.EmojiTone = *tone
	}
	if change.LinkPreviews != nil {
		next.LinkPreviews = *change.LinkPreviews
	}
	if value := change.GIFPlayback; value != nil {
		if !slices.Contains(gifPlayback, *value) {
			return current, errors.New("choose automatic GIF playback or play on hover or tap")
		}
		next.GIFPlayback = *value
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
