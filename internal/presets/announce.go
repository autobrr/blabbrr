package presets

import (
	"strings"
	"sync"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type location struct {
	host    string
	channel string
}

var announcements = sync.OnceValue(func() map[location]string {
	catalog, err := load()
	if err != nil {
		return nil
	}
	return announceIndex(catalog.Presets)
})

func announceIndex(presets []Preset) map[location]string {
	known := make(map[location]string)
	for _, p := range presets {
		host := bareHost(p.Address)
		if host == "" {
			continue
		}
		for _, channel := range p.Announce {
			if !domain.IsChannelName(channel) || strings.ContainsAny(channel, " \r\n,") {
				continue
			}
			key := location{host, domain.Fold(channel)}
			if _, exists := known[key]; exists {
				known[key] = ""
			} else {
				known[key] = p.Name
			}
		}
	}
	return known
}

func AnnounceSource(server, channel string) string {
	return announcements()[location{bareHost(server), domain.Fold(channel)}]
}
