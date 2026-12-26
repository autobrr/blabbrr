package previews

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/sync/singleflight"

	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/oembed"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

const (
	maxPictureBytes  = 8 << 20
	maxOEmbedBytes   = 64 << 10
	maxPixels        = 40_000_000
	maxTitle         = 200
	maxDescription   = 300
	previewKept      = time.Hour
	missKept         = 10 * time.Minute
	keptPreviews     = 1024
	keptSources      = 4096
	keptPictureBytes = 64 << 20
	fetchTimeout     = 12 * time.Second
	parallelFetches  = 4
	pageAccept       = "text/html,application/xhtml+xml;q=0.9,image/*;q=0.8"
	oembedAccept     = "application/json"
	previewLanguage  = "en-US,en;q=0.9"
)

var (
	ErrRefused   = errors.New("previews: blabbrr does not open this link")
	ErrNothing   = errors.New("previews: the page has nothing to show")
	ErrNoPicture = errors.New("previews: no such picture")
	errSlow      = errors.New("the site took longer than 12 seconds")
	secretKeys   = []string{"passkey", "authkey", "torrent_pass", "torrentpass", "apikey", "api_key", "token", "key", "secret", "auth", "rsskey", "sid", "session", "sessionid", "password"}
	trackerPages = []string{"torrents.php", "details.php", "download.php", "takedownload.php"}
	pictureTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}
)

type Kind string

const (
	Page  Kind = "page"
	Image Kind = "image"
)

type Picture struct {
	Token    string `json:"token"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Type     string `json:"type"`
	Bytes    int    `json:"bytes"`
	Animated bool   `json:"animated"`
	Sideways bool   `json:"sideways,omitzero"`
}

type Preview struct {
	Link        string  `json:"link"`
	Site        string  `json:"site"`
	Kind        Kind    `json:"kind"`
	Name        string  `json:"name,omitzero"`
	Title       string  `json:"title,omitzero"`
	Description string  `json:"description,omitzero"`
	Picture     Picture `json:"picture,omitzero"`
}

type PictureData struct {
	Type string
	Data []byte
}

type found struct {
	preview Preview
	err     error
	sites   []string
	until   time.Time
}

type source struct {
	address string
	sites   []string
}

type Previewer struct {
	web      *publicweb.Client
	now      func() time.Time
	slots    chan struct{}
	flights  singleflight.Group
	mu       guard.Mutex
	previews *lru[string, found]
	sources  *lru[string, source]
	pictures *lru[string, PictureData]
}

func New(web *publicweb.Client) *Previewer {
	return &Previewer{
		web:      web,
		now:      time.Now,
		slots:    make(chan struct{}, parallelFetches),
		previews: newLRU[string](keptPreviews, one[found]),
		sources:  newLRU[string](keptSources, one[source]),
		pictures: newLRU[string](keptPictureBytes, func(picture PictureData) int { return len(picture.Data) }),
	}
}

func (p *Previewer) Preview(ctx context.Context, link string, allow func(site string) error) (Preview, error) {
	target, site, err := check(link)
	if err != nil {
		return Preview{}, err
	}
	if err := allow(site); err != nil {
		return Preview{}, refuse(err)
	}
	key := target.String()
	p.mu.Lock()
	cached, ok := p.previews.get(key)
	p.mu.Unlock()
	if !ok || p.now().After(cached.until) {
		outcome, err := wait(ctx, p.flights.DoChan(key, func() (any, error) {
			runCtx, cancel := context.WithTimeoutCause(context.WithoutCancel(ctx), fetchTimeout, errSlow)
			defer cancel()
			return p.fetch(runCtx, target, site, allow), nil
		}))
		if err != nil {
			return Preview{}, err
		}
		cached = outcome.(found)
	}
	for _, hop := range cached.sites {
		if err := allow(hop); err != nil {
			return Preview{}, refuse(err)
		}
	}
	return cached.preview, cached.err
}

func (p *Previewer) Picture(ctx context.Context, token string) (PictureData, error) {
	p.mu.Lock()
	picture, ok := p.pictures.get(token)
	from, known := p.sources.get(token)
	p.mu.Unlock()
	if ok {
		return picture, nil
	}
	if !known {
		return PictureData{}, ErrNoPicture
	}
	outcome, err := wait(ctx, p.flights.DoChan("picture "+token, func() (any, error) {
		runCtx, cancel := context.WithTimeoutCause(context.WithoutCancel(ctx), fetchTimeout, errSlow)
		defer cancel()
		if err := p.take(runCtx); err != nil {
			return nil, err
		}
		defer p.give()
		got, _, err := p.load(runCtx, from.address, func(string) error { return nil })
		return got.data, err
	}))
	if err != nil {
		return PictureData{}, err
	}
	return outcome.(PictureData), nil
}

func wait(ctx context.Context, results <-chan singleflight.Result) (any, error) {
	select {
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case result := <-results:
		return result.Val, result.Err
	}
}

func (p *Previewer) take(ctx context.Context) error {
	select {
	case p.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (p *Previewer) give() {
	select {
	case <-p.slots:
	default:
	}
}

func (p *Previewer) fetch(ctx context.Context, target *url.URL, site string, allow func(string) error) found {
	if err := p.take(ctx); err != nil {
		return found{err: err}
	}
	defer p.give()
	sites := []string{site}
	var triedOEmbed string
	directOEmbed, hasDirectOEmbed := oembed.Lookup(target)
	if hasDirectOEmbed && directOEmbed.Order == oembed.Prefer {
		triedOEmbed = directOEmbed.Endpoint.String()
		preview, oembedSites, err := p.fetchOEmbed(ctx, target, site, directOEmbed.Endpoint, allow)
		if err == nil {
			return p.remember(target.String(), found{preview: preview, sites: mergeSites(sites, oembedSites)})
		}
		if errors.Is(err, ErrRefused) {
			return p.remember(target.String(), found{err: err, sites: mergeSites(sites, oembedSites)})
		}
	}
	follow := func(next *url.URL) error {
		_, hop, err := check(next.String())
		if err != nil {
			return err
		}
		if err := allow(hop); err != nil {
			return refuse(err)
		}
		if !slices.Contains(sites, hop) {
			sites = append(sites, hop)
		}
		return nil
	}
	answer, err := p.web.Get(ctx, publicweb.Ask{
		URL: target.String(), Accept: pageAccept, AcceptLanguage: previewLanguage,
		Limit: maxPictureBytes, Follow: follow, Skim: skimHead,
	})
	if err != nil {
		if !errors.Is(err, ErrRefused) && hasDirectOEmbed && directOEmbed.Endpoint.String() != triedOEmbed {
			preview, oembedSites, oerr := p.fetchOEmbed(ctx, target, site, directOEmbed.Endpoint, allow)
			if oerr == nil {
				return p.remember(target.String(), found{preview: preview, sites: mergeSites(sites, oembedSites)})
			}
			if errors.Is(oerr, ErrRefused) {
				return p.remember(target.String(), found{err: oerr, sites: mergeSites(sites, oembedSites)})
			}
		}
		return p.remember(target.String(), found{err: fmt.Errorf("open %s: %w", target, err), sites: sites})
	}
	preview := Preview{Link: target.String(), Site: site, Kind: Page}
	kind, _, _ := mime.ParseMediaType(answer.Type)
	switch {
	case strings.HasPrefix(kind, "image/"):
		if answer.Cut {
			return p.remember(target.String(), found{err: fmt.Errorf("%w: the picture is larger than 8 MiB", ErrNothing), sites: sites})
		}
		picture, _, err := p.keep(answer.URL.String(), answer.Body, sites)
		if err != nil {
			return p.remember(target.String(), found{err: fmt.Errorf("%w: %w", ErrNothing, err), sites: sites})
		}
		preview.Kind, preview.Picture = Image, picture
	case isHTML(kind):
		tags := readHead(bytes.NewReader(answer.Body), answer.Type)
		if tags.ogTitle == "" && tags.twitterTitle == "" {
			if endpoint, ok := fallbackOEmbedEndpoint(target, answer.URL, tags.oembedURL, triedOEmbed); ok {
				oembedPreview, oembedSites, oerr := p.fetchOEmbed(ctx, target, site, endpoint, allow)
				if oerr == nil {
					return p.remember(target.String(), found{preview: oembedPreview, sites: mergeSites(sites, oembedSites)})
				}
				if errors.Is(oerr, ErrRefused) {
					return p.remember(target.String(), found{err: oerr, sites: mergeSites(sites, oembedSites)})
				}
			}
		}
		preview.Title = tidy(first(tags.ogTitle, tags.twitterTitle, tags.title), maxTitle)
		preview.Description = tidy(first(tags.ogDescription, tags.twitterDescription, tags.description), maxDescription)
		preview.Name = tidy(tags.name, maxTitle)
		if preview.Description == preview.Title {
			preview.Description = ""
		}
		if preview.Name == preview.Title {
			preview.Name = ""
		}
		if address := first(tags.ogImage, tags.twitterImage); address != "" {
			if resolved, err := answer.URL.Parse(address); err == nil {
				picture, pictureSites, err := p.load(ctx, resolved.String(), allow)
				if err == nil {
					preview.Picture = picture.picture
					sites = mergeSites(sites, pictureSites)
				}
			}
		}
		if preview.Picture.Token == "" && slices.Contains([]string{".gif", ".webp", ".png", ".apng"}, strings.ToLower(path.Ext(target.Path))) {
			if picture, hops, err := p.load(ctx, target.String(), allow); err == nil {
				preview = Preview{Link: target.String(), Site: site, Kind: Image, Picture: picture.picture}
				sites = mergeSites(sites, hops)
			}
		}
		if preview.Title == "" && preview.Picture.Token == "" {
			return p.remember(target.String(), found{err: fmt.Errorf("%w: %s has no title and no picture", ErrNothing, target), sites: sites})
		}
	default:
		return p.remember(target.String(), found{err: fmt.Errorf("%w: %s is %s", ErrNothing, target, first(kind, "of no type")), sites: sites})
	}
	return p.remember(target.String(), found{preview: preview, sites: sites})
}

func (p *Previewer) fetchOEmbed(ctx context.Context, target *url.URL, site string, endpoint *url.URL, allow func(string) error) (Preview, []string, error) {
	cleanEndpoint, endpointSite, err := check(endpoint.String())
	if err != nil {
		return Preview{}, nil, err
	}
	if err := allow(endpointSite); err != nil {
		return Preview{}, nil, refuse(err)
	}
	sites := []string{endpointSite}
	follow := func(next *url.URL) error {
		_, hop, err := check(next.String())
		if err != nil {
			return err
		}
		if err := allow(hop); err != nil {
			return refuse(err)
		}
		if !slices.Contains(sites, hop) {
			sites = append(sites, hop)
		}
		return nil
	}
	answer, err := p.web.Get(ctx, publicweb.Ask{
		URL: cleanEndpoint.String(), Accept: oembedAccept, AcceptLanguage: previewLanguage,
		Limit: maxOEmbedBytes, Follow: follow,
	})
	if err != nil {
		return Preview{}, sites, err
	}
	if answer.Cut {
		return Preview{}, sites, fmt.Errorf("%w: oembed response is larger than 64 KiB", ErrNothing)
	}
	kind, _, _ := mime.ParseMediaType(answer.Type)
	if kind != oembedAccept && !strings.HasSuffix(kind, "+json") {
		return Preview{}, sites, fmt.Errorf("%w: oembed response is %s", ErrNothing, first(kind, "of no type"))
	}
	doc, err := oembed.Parse(answer.URL, answer.Body)
	if err != nil {
		return Preview{}, sites, err
	}
	preview := Preview{
		Link:        target.String(),
		Site:        site,
		Kind:        Page,
		Name:        tidy(doc.Name, maxTitle),
		Title:       tidy(doc.Title, maxTitle),
		Description: tidy(doc.Description, maxDescription),
	}
	if preview.Description == preview.Title {
		preview.Description = ""
	}
	if preview.Name == preview.Title {
		preview.Name = ""
	}
	for _, address := range doc.Pictures {
		picture, pictureSites, err := p.load(ctx, address, allow)
		if err == nil {
			preview.Picture = picture.picture
			sites = mergeSites(sites, pictureSites)
			break
		}
	}
	if doc.Photo && preview.Picture.Token != "" && (preview.Title == "" || preview.Picture.Animated) {
		preview = Preview{Link: target.String(), Site: site, Kind: Image, Picture: preview.Picture}
	}
	if preview.Title == "" && preview.Picture.Token == "" {
		return Preview{}, sites, fmt.Errorf("%w: %s has no title and no picture", ErrNothing, target)
	}
	return preview, sites, nil
}

func fallbackOEmbedEndpoint(target, finalURL *url.URL, discoveredHref, tried string) (*url.URL, bool) {
	for _, candidate := range []*url.URL{finalURL, target} {
		if match, ok := oembed.Lookup(candidate); ok && match.Endpoint.String() != tried {
			return match.Endpoint, true
		}
	}
	if discoveredHref == "" || finalURL == nil {
		return nil, false
	}
	resolved, err := finalURL.Parse(discoveredHref)
	if err != nil || resolved.Scheme != "https" {
		return nil, false
	}
	clean, discoveredSite, err := check(resolved.String())
	if err != nil || clean.String() == tried {
		return nil, false
	}
	pageSite, ok := publicweb.Site(finalURL.Host)
	if !ok || discoveredSite != pageSite {
		return nil, false
	}
	return clean, true
}

func mergeSites(base, extra []string) []string {
	for _, site := range extra {
		if !slices.Contains(base, site) {
			base = append(base, site)
		}
	}
	return base
}

func (p *Previewer) remember(key string, result found) found {
	if errors.Is(result.err, ErrRefused) {
		return result
	}
	kept := previewKept
	if result.err != nil {
		kept = missKept
	}
	result.until = p.now().Add(kept)
	p.mu.Lock()
	p.previews.put(key, result)
	p.mu.Unlock()
	return result
}

type loaded struct {
	picture Picture
	data    PictureData
}

func (p *Previewer) load(ctx context.Context, address string, allow func(string) error) (loaded, []string, error) {
	target, site, err := check(address)
	if err != nil {
		return loaded{}, nil, err
	}
	if err := allow(site); err != nil {
		return loaded{}, nil, refuse(err)
	}
	sites := []string{site}
	follow := func(next *url.URL) error {
		_, hop, err := check(next.String())
		if err != nil {
			return err
		}
		if err := allow(hop); err != nil {
			return refuse(err)
		}
		sites = append(sites, hop)
		return nil
	}
	answer, err := p.web.Get(ctx, publicweb.Ask{
		URL: target.String(), Accept: "image/*", AcceptLanguage: previewLanguage,
		Limit: maxPictureBytes, Follow: follow,
	})
	if err != nil {
		return loaded{}, nil, err
	}
	if answer.Cut {
		return loaded{}, nil, errors.New("the picture is larger than 8 MiB")
	}
	picture, data, err := p.keep(address, answer.Body, sites)
	return loaded{picture: picture, data: data}, sites, err
}

func (p *Previewer) keep(address string, data []byte, sites []string) (Picture, PictureData, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Picture{}, PictureData{}, fmt.Errorf("read the picture: %w", err)
	}
	kind, ok := pictureTypes[format]
	if !ok {
		return Picture{}, PictureData{}, fmt.Errorf("the picture is %s", format)
	}
	if config.Width < 1 || config.Height < 1 || config.Width*config.Height > maxPixels {
		return Picture{}, PictureData{}, fmt.Errorf("the picture is %dx%d", config.Width, config.Height)
	}
	sum := sha256.Sum256([]byte(address))
	token := base64.RawURLEncoding.EncodeToString(sum[:18])
	picture := PictureData{Type: kind, Data: data}
	p.mu.Lock()
	p.sources.put(token, source{address: address, sites: sites})
	p.pictures.put(token, picture)
	p.mu.Unlock()
	return Picture{
		Token: token, Width: config.Width, Height: config.Height, Type: kind,
		Bytes: len(data), Animated: animated(format, data), Sideways: sideways(format, data),
	}, picture, nil
}

func check(link string) (*url.URL, string, error) {
	target, err := url.Parse(link)
	if err != nil || (target.Scheme != "https" && target.Scheme != "http") || target.Host == "" {
		return nil, "", fmt.Errorf("%w: %s is not a web address", ErrRefused, link)
	}
	if target.User != nil {
		return nil, "", fmt.Errorf("%w: %s carries a login", ErrRefused, target.Host)
	}
	site, ok := publicweb.Site(target.Host)
	if !ok {
		return nil, "", fmt.Errorf("%w: %s is not a public site", ErrRefused, target.Host)
	}
	for key := range target.Query() {
		if slices.Contains(secretKeys, strings.ToLower(key)) {
			return nil, "", fmt.Errorf("%w: the link carries a %s", ErrRefused, strings.ToLower(key))
		}
	}
	page := strings.ToLower(path.Base(target.Path))
	if strings.HasSuffix(page, ".torrent") || slices.Contains(trackerPages, page) {
		return nil, "", fmt.Errorf("%w: the link is a tracker page", ErrRefused)
	}
	target.Fragment, target.RawFragment = "", ""
	return target, site, nil
}

func refuse(err error) error {
	if errors.Is(err, ErrRefused) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrRefused, err)
}

type head struct {
	title, ogTitle, twitterTitle                   string
	description, ogDescription, twitterDescription string
	name, ogImage, twitterImage                    string
	oembedURL                                      string
}

func isHTML(kind string) bool {
	return kind == "text/html" || kind == "application/xhtml+xml"
}

// skimHead ends the download of a page after its head, which has all that a
// card shows. The rest can be megabytes, or come slowly.
func skimHead(contentType string) func(io.Reader) {
	if kind, _, _ := mime.ParseMediaType(contentType); !isHTML(kind) {
		return nil
	}
	return func(page io.Reader) { readHead(page, contentType) }
}

func readHead(page io.Reader, contentType string) head {
	reader, err := charset.NewReader(page, contentType)
	if err != nil {
		reader = page
	}
	tokens := html.NewTokenizer(reader)
	var tags head
	inTitle := false
	for {
		switch tokens.Next() {
		case html.CommentToken, html.DoctypeToken:
		case html.ErrorToken:
			return tags
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttributes := tokens.TagName()
			switch string(name) {
			case "body":
				return tags
			case "title":
				inTitle = tags.title == ""
			case "meta":
				if hasAttributes {
					tags.take(tokens)
				}
			case "link":
				if hasAttributes {
					tags.takeLink(tokens)
				}
			}
		case html.EndTagToken:
			name, _ := tokens.TagName()
			switch string(name) {
			case "head":
				return tags
			case "title":
				inTitle = false
			}
		case html.TextToken:
			if inTitle {
				tags.title += string(tokens.Text())
			}
		}
	}
}

func (h *head) takeLink(tokens *html.Tokenizer) {
	if h.oembedURL != "" {
		return
	}
	var rel, kind, href string
	for {
		name, value, more := tokens.TagAttr()
		switch strings.ToLower(string(name)) {
		case "rel":
			rel = string(value)
		case "type":
			kind = string(value)
		case "href":
			href = string(value)
		}
		if !more {
			break
		}
	}
	if !slices.Contains(strings.Fields(strings.ToLower(rel)), "alternate") {
		return
	}
	mediaType, _, _ := mime.ParseMediaType(kind)
	if mediaType != "application/json+oembed" {
		return
	}
	h.oembedURL = strings.TrimSpace(href)
}

func (h *head) take(tokens *html.Tokenizer) {
	var key, content string
	for {
		name, value, more := tokens.TagAttr()
		switch strings.ToLower(string(name)) {
		case "property", "name":
			if key == "" {
				key = strings.ToLower(strings.TrimSpace(string(value)))
			}
		case "content":
			content = string(value)
		}
		if !more {
			break
		}
	}
	var field *string
	switch key {
	case "og:title":
		field = &h.ogTitle
	case "twitter:title":
		field = &h.twitterTitle
	case "description":
		field = &h.description
	case "og:description":
		field = &h.ogDescription
	case "twitter:description":
		field = &h.twitterDescription
	case "og:site_name":
		field = &h.name
	case "og:image", "og:image:url", "og:image:secure_url":
		field = &h.ogImage
	case "twitter:image", "twitter:image:src":
		field = &h.twitterImage
	default:
		return
	}
	if *field == "" {
		*field = strings.TrimSpace(content)
	}
}

func tidy(text string, limit int) string {
	cleaned := strings.Map(func(r rune) rune {
		if isBidiFormat(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	text = strings.Join(strings.FieldsFunc(cleaned, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:limit-1])) + "…"
}

func isBidiFormat(r rune) bool {
	return r == 0x061C || r == 0x200E || r == 0x200F ||
		(r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2066 && r <= 0x2069)
}

func first(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
