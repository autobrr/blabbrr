package bouncer

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/previews"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

type fakePreviews struct {
	mu    guard.Mutex
	asked []string
}

func (f *fakePreviews) Preview(_ context.Context, link string, allow func(string) error) (previews.Preview, error) {
	parsed, err := url.Parse(link)
	if err != nil {
		return previews.Preview{}, err
	}
	site, _ := publicweb.Site(parsed.Host)
	if err := allow(site); err != nil {
		return previews.Preview{}, fmt.Errorf("%w: %w", previews.ErrRefused, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, link)
	return previews.Preview{Link: link, Site: site, Kind: previews.Page, Title: "A page"}, nil
}

func (f *fakePreviews) Picture(context.Context, string) (previews.PictureData, error) {
	return previews.PictureData{}, previews.ErrNoPicture
}

func (f *fakePreviews) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

func TestLinkPreviewsFollowTheSettingsTheChatAndTheSites(t *testing.T) {
	ctx := t.Context()
	fake := &fakePreviews{}
	started := runWith(t, openStore(t), Options{Previews: fake})
	tracker := quietNetwork("Tracker", "irc.tracker.org")
	tracker.Channels = []domain.ChannelConfig{{Name: "#chat"}, {Name: "#tracker-announce"}}
	network, err := started.bouncer.AddNetwork(ctx, tracker)
	if err != nil {
		t.Fatal(err)
	}
	buffers, err := started.reader.Buffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	find := func(name string) domain.BufferID {
		index := slices.IndexFunc(buffers, func(buffer domain.Buffer) bool { return buffer.Network == network.ID && buffer.Name == name })
		if index < 0 {
			t.Fatalf("no buffer %s in %+v", name, buffers)
		}
		return buffers[index].ID
	}
	chat, announce := find("#chat"), find("#tracker-announce")
	server := buffers[slices.IndexFunc(buffers, func(buffer domain.Buffer) bool { return buffer.Kind == domain.BufferServer })].ID
	shown := func(buffer domain.BufferID, link string) error {
		_, err := started.bouncer.LinkPreview(ctx, buffer, link)
		return err
	}

	if err := shown(chat, "https://example.com/a"); !errors.Is(err, previews.ErrRefused) || fake.count() != 0 {
		t.Fatalf("with previews off as they start, a link said %v and %d links were fetched", err, fake.count())
	}
	on, off := true, false
	if _, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{LinkPreviews: &on}); err != nil {
		t.Fatal(err)
	}
	if err := shown(chat, "https://example.com/a"); err != nil {
		t.Errorf("with previews on, a link in #chat said %v", err)
	}
	for buffer, link := range map[domain.BufferID]string{
		announce: "https://example.com/b",
		chat:     "https://www.tracker.org/torrents/1",
		server:   "https://example.com/c",
	} {
		if err := shown(buffer, link); !errors.Is(err, previews.ErrRefused) {
			t.Errorf("%s in buffer %d said %v, want it refused", link, buffer, err)
		}
	}

	youtube := []string{"https://www.YouTube.com/watch?v=1"}
	hidden, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{NeverPreview: &youtube})
	if err != nil || !reflect.DeepEqual(hidden.NeverPreview, []string{"youtube.com"}) {
		t.Fatalf("hiding a YouTube link gave %v (%v), want the site youtube.com hidden", hidden.NeverPreview, err)
	}
	if err := shown(chat, "https://m.youtube.com/watch?v=2"); !errors.Is(err, previews.ErrRefused) {
		t.Errorf("a link to a hidden site said %v", err)
	}
	nowhere := []string{"youtube.com", "localhost"}
	if _, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{NeverPreview: &nowhere}); !errors.Is(err, ErrInvalid) {
		t.Errorf("hiding localhost said %v, want it refused as invalid", err)
	}

	loud, err := started.bouncer.ChoosePreviews(ctx, announce, domain.PreviewsOn)
	if err != nil || loud.Previews != domain.PreviewsOn {
		t.Fatalf("choosing previews in the announce channel gave %+v (%v)", loud, err)
	}
	started.waitFor(t, "the choice to be shared", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.ID == announce && changed.Buffer.Previews == domain.PreviewsOn
	})
	if _, err := started.bouncer.ChoosePreviews(ctx, chat, domain.PreviewsOff); err != nil {
		t.Fatal(err)
	}
	if _, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{LinkPreviews: &off}); err != nil {
		t.Fatal(err)
	}
	if err := shown(announce, "https://example.com/d"); err != nil {
		t.Errorf("with previews off everywhere else, the channel that chose them said %v", err)
	}
	if err := shown(chat, "https://example.com/e"); !errors.Is(err, previews.ErrRefused) {
		t.Errorf("the channel that turned them off said %v", err)
	}
	if _, err := started.bouncer.ChoosePreviews(ctx, chat, "sometimes"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown choice said %v", err)
	}
	if fake.count() != 2 {
		t.Errorf("%d links were fetched, want the two that were allowed", fake.count())
	}
}

func TestABlabbrrWithNoPreviewerShowsNoPreviews(t *testing.T) {
	started := runWith(t, openStore(t), Options{})
	if _, err := started.bouncer.LinkPreview(t.Context(), 1, "https://example.com/"); !errors.Is(err, previews.ErrRefused) {
		t.Errorf("got %v, want previews refused", err)
	}
}
