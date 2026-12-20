package oembed

import (
	"net/url"
	"slices"
	"strings"
)

type Order uint8

const (
	Prefer Order = iota + 1
	Fallback
)

type Target struct {
	Endpoint *url.URL
	Order    Order
}

type provider struct {
	endpoint string
	params   map[string]string
	order    Order
	match    func(host string, segments []string, query url.Values) bool
}

var providers = []provider{
	{
		endpoint: "https://www.youtube.com/oembed",
		params:   map[string]string{"format": "json"},
		order:    Prefer,
		match:    matchYouTube,
	},
	{
		endpoint: "https://publish.x.com/oembed",
		params:   map[string]string{"omit_script": "1"},
		order:    Prefer,
		match:    matchHostStatus("x.com", "www.x.com", "mobile.x.com"),
	},
	{
		endpoint: "https://publish.twitter.com/oembed",
		params:   map[string]string{"omit_script": "1"},
		order:    Prefer,
		match:    matchHostStatus("twitter.com", "www.twitter.com", "mobile.twitter.com"),
	},
	{
		endpoint: "https://www.reddit.com/oembed",
		order:    Prefer,
		match:    matchReddit,
	},
	{
		endpoint: "https://www.pinterest.com/oembed.json",
		order:    Prefer,
		match:    matchPinterest,
	},
	{
		endpoint: "https://vimeo.com/api/oembed.json",
		params:   map[string]string{"width": "640"},
		order:    Fallback,
		match:    matchVimeo,
	},
	{
		endpoint: "https://open.spotify.com/oembed",
		order:    Fallback,
		match:    matchSpotify,
	},
	{
		endpoint: "https://soundcloud.com/oembed",
		params:   map[string]string{"format": "json"},
		order:    Fallback,
		match:    matchSoundCloud,
	},
	{
		endpoint: "https://music.apple.com/api/oembed",
		order:    Fallback,
		match:    matchAppleMusic,
	},
	{
		endpoint: "https://podcasts.apple.com/api/oembed",
		order:    Fallback,
		match:    matchApplePodcasts,
	},
	{
		endpoint: "https://api.deezer.com/oembed",
		order:    Fallback,
		match:    matchDeezer,
	},
	{
		endpoint: "https://embed.bsky.app/oembed",
		order:    Fallback,
		match:    matchBluesky,
	},
	{
		endpoint: "https://www.dailymotion.com/services/oembed",
		params:   map[string]string{"format": "json"},
		order:    Fallback,
		match:    matchDailymotion,
	},
	{
		endpoint: "https://api.streamable.com/oembed.json",
		order:    Fallback,
		match:    matchStreamable,
	},
	{
		endpoint: "https://www.ted.com/services/v1/oembed.json",
		order:    Fallback,
		match:    matchTED,
	},
	{
		endpoint: "https://www.loom.com/v1/oembed",
		order:    Fallback,
		match:    matchLoom,
	},
	{
		endpoint: "https://www.mixcloud.com/oembed/",
		params:   map[string]string{"format": "json"},
		order:    Fallback,
		match:    matchMixcloud,
	},
	{
		endpoint: "https://sketchfab.com/oembed",
		params:   map[string]string{"format": "json"},
		order:    Fallback,
		match:    matchSketchfab,
	},
	{
		endpoint: "https://www.flickr.com/services/oembed/",
		params:   map[string]string{"format": "json"},
		order:    Fallback,
		match:    matchFlickr,
	},
	{
		endpoint: "https://giphy.com/services/oembed",
		order:    Fallback,
		match:    matchGiphy,
	},
	{
		endpoint: "https://speakerdeck.com/oembed.json",
		order:    Fallback,
		match:    matchSpeakerDeck,
	},
}

func Lookup(page *url.URL) (Target, bool) {
	if page == nil || (page.Scheme != "https" && page.Scheme != "http") {
		return Target{}, false
	}
	host := strings.ToLower(page.Hostname())
	if host == "" {
		return Target{}, false
	}
	segments := pathSegments(page.Path)
	query := page.Query()
	for _, entry := range providers {
		if !entry.match(host, segments, query) {
			continue
		}
		endpoint, err := url.Parse(entry.endpoint)
		if err != nil {
			continue
		}
		values := endpoint.Query()
		for key, value := range entry.params {
			values.Set(key, value)
		}
		values.Set("url", page.String())
		endpoint.RawQuery = values.Encode()
		return Target{Endpoint: endpoint, Order: entry.order}, true
	}
	return Target{}, false
}

func pathSegments(raw string) []string {
	trimmed := strings.Trim(raw, "/")
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func matchYouTube(host string, segments []string, query url.Values) bool {
	if host == "youtu.be" {
		return len(segments) >= 1
	}
	if !slices.Contains([]string{"youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com"}, host) {
		return false
	}
	if len(segments) == 0 {
		return false
	}
	switch strings.ToLower(segments[0]) {
	case "watch":
		return strings.TrimSpace(query.Get("v")) != ""
	case "playlist":
		return strings.TrimSpace(query.Get("list")) != ""
	case "shorts", "live", "embed":
		return len(segments) >= 2
	default:
		return false
	}
}

func matchHostStatus(hosts ...string) func(string, []string, url.Values) bool {
	return func(host string, segments []string, _ url.Values) bool {
		if !slices.Contains(hosts, host) || len(segments) < 3 {
			return false
		}
		kind := strings.ToLower(segments[1])
		return kind == "status" || kind == "statuses"
	}
}

func matchReddit(host string, segments []string, _ url.Values) bool {
	if !slices.Contains([]string{"reddit.com", "www.reddit.com", "old.reddit.com", "m.reddit.com"}, host) {
		return false
	}
	if len(segments) >= 2 && strings.EqualFold(segments[0], "comments") {
		return true
	}
	if len(segments) >= 4 && slices.Contains([]string{"r", "user", "u"}, strings.ToLower(segments[0])) {
		return strings.EqualFold(segments[2], "comments")
	}
	return false
}

func matchPinterest(host string, segments []string, _ url.Values) bool {
	if host != "pinterest.com" && host != "www.pinterest.com" {
		return false
	}
	return len(segments) >= 2 && strings.EqualFold(segments[0], "pin")
}

func matchVimeo(host string, segments []string, _ url.Values) bool {
	if host == "player.vimeo.com" {
		return len(segments) >= 2 && strings.EqualFold(segments[0], "video") && allDigits(segments[1])
	}
	if host != "vimeo.com" && host != "www.vimeo.com" || len(segments) == 0 {
		return false
	}
	if allDigits(segments[0]) {
		return true
	}
	switch strings.ToLower(segments[0]) {
	case "channels", "ondemand":
		return len(segments) >= 3 && allDigits(segments[2])
	case "groups", "album", "showcase":
		return len(segments) >= 4 && (strings.EqualFold(segments[2], "videos") || strings.EqualFold(segments[2], "video")) && allDigits(segments[3])
	default:
		return false
	}
}

func matchSpotify(host string, segments []string, _ url.Values) bool {
	if host != "open.spotify.com" {
		return false
	}
	if len(segments) >= 3 && strings.HasPrefix(strings.ToLower(segments[0]), "intl-") {
		segments = segments[1:]
	}
	if len(segments) < 2 {
		return false
	}
	return slices.Contains([]string{"track", "album", "playlist", "episode", "show", "artist"}, strings.ToLower(segments[0]))
}

var soundCloudReserved = []string{
	"discover", "search", "stream", "you", "pages", "terms-of-use",
	"charts", "stations", "upload", "messages", "notifications", "settings", "people", "jobs",
}

func matchSoundCloud(host string, segments []string, _ url.Values) bool {
	if !slices.Contains([]string{"soundcloud.com", "www.soundcloud.com", "m.soundcloud.com"}, host) {
		return false
	}
	return len(segments) >= 2 && !slices.Contains(soundCloudReserved, strings.ToLower(segments[0]))
}

func matchAppleMusic(host string, segments []string, _ url.Values) bool {
	if host != "music.apple.com" {
		return false
	}
	if len(segments) >= 3 && len(segments[0]) == 2 {
		segments = segments[1:]
	}
	return len(segments) >= 2 && slices.Contains([]string{"album", "song", "playlist", "music-video", "station", "artist"}, strings.ToLower(segments[0]))
}

func matchApplePodcasts(host string, segments []string, _ url.Values) bool {
	if host != "podcasts.apple.com" {
		return false
	}
	if len(segments) >= 3 && len(segments[0]) == 2 {
		segments = segments[1:]
	}
	return len(segments) >= 2 && strings.EqualFold(segments[0], "podcast")
}

func matchDeezer(host string, segments []string, _ url.Values) bool {
	if host != "deezer.com" && host != "www.deezer.com" {
		return false
	}
	if len(segments) >= 3 && len(segments[0]) == 2 {
		segments = segments[1:]
	}
	return len(segments) >= 2 && slices.Contains([]string{"track", "album", "playlist", "episode", "podcast", "show", "artist"}, strings.ToLower(segments[0]))
}

func matchBluesky(host string, segments []string, _ url.Values) bool {
	if host != "bsky.app" || len(segments) < 4 {
		return false
	}
	return strings.EqualFold(segments[0], "profile") && strings.EqualFold(segments[2], "post")
}

func matchDailymotion(host string, segments []string, _ url.Values) bool {
	if host == "dai.ly" {
		return len(segments) >= 1
	}
	if host != "dailymotion.com" && host != "www.dailymotion.com" {
		return false
	}
	return len(segments) >= 2 && strings.EqualFold(segments[0], "video")
}

var streamableReserved = []string{
	"login", "signup", "pricing", "privacy", "terms", "videos", "tools", "about", "help",
}

func matchStreamable(host string, segments []string, _ url.Values) bool {
	if host != "streamable.com" && host != "www.streamable.com" {
		return false
	}
	return len(segments) == 1 && !slices.Contains(streamableReserved, strings.ToLower(segments[0]))
}

func matchTED(host string, segments []string, _ url.Values) bool {
	if host != "ted.com" && host != "www.ted.com" {
		return false
	}
	return len(segments) >= 2 && strings.EqualFold(segments[0], "talks")
}

func matchLoom(host string, segments []string, _ url.Values) bool {
	if host != "loom.com" && host != "www.loom.com" {
		return false
	}
	return len(segments) >= 2 && slices.Contains([]string{"share", "embed"}, strings.ToLower(segments[0]))
}

var mixcloudReserved = []string{
	"discover", "live", "categories", "tags", "upload", "pro", "login", "signup", "about", "settings", "search",
}

func matchMixcloud(host string, segments []string, _ url.Values) bool {
	if host != "mixcloud.com" && host != "www.mixcloud.com" {
		return false
	}
	return len(segments) >= 2 && !slices.Contains(mixcloudReserved, strings.ToLower(segments[0]))
}

func matchSketchfab(host string, segments []string, _ url.Values) bool {
	if host != "sketchfab.com" && host != "www.sketchfab.com" {
		return false
	}
	return len(segments) >= 2 && slices.Contains([]string{"3d-models", "models"}, strings.ToLower(segments[0]))
}

func matchFlickr(host string, segments []string, _ url.Values) bool {
	if host == "flic.kr" {
		return len(segments) >= 2 && strings.EqualFold(segments[0], "p")
	}
	if host != "flickr.com" && host != "www.flickr.com" {
		return false
	}
	return len(segments) >= 3 && strings.EqualFold(segments[0], "photos")
}

func matchGiphy(host string, segments []string, _ url.Values) bool {
	if host == "gph.is" {
		return len(segments) >= 1
	}
	if host != "giphy.com" && host != "www.giphy.com" {
		return false
	}
	return len(segments) >= 2 && slices.Contains([]string{"gifs", "clips", "stickers", "embed"}, strings.ToLower(segments[0]))
}

var speakerDeckReserved = []string{
	"c", "p", "search", "signin", "signup", "pro", "features", "about", "privacy", "terms", "tos",
}

func matchSpeakerDeck(host string, segments []string, _ url.Values) bool {
	if host != "speakerdeck.com" && host != "www.speakerdeck.com" {
		return false
	}
	return len(segments) >= 2 && !slices.Contains(speakerDeckReserved, strings.ToLower(segments[0]))
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}
