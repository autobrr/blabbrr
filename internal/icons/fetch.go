package icons

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"github.com/s0up4200/blabbrr/internal/publicweb"
)

const (
	fetchTimeout = 15 * time.Second
	maxPageBytes = 2 << 20
	maxIconBytes = 1 << 20
)

var (
	ErrNoIcon   = errors.New("no icon")
	errTooLarge = errors.New("the icon is larger than 1 MiB")
	errSlow     = errors.New("the site took longer than 15 seconds")
	fallbacks   = []string{"/favicon.ico", "/favicon.png", "/apple-touch-icon.png"}
)

type Fetcher struct {
	web *publicweb.Client
}

func NewFetcher(agent string) *Fetcher {
	return &Fetcher{web: publicweb.New(agent)}
}

func (f *Fetcher) Fetch(ctx context.Context, site string) (Icon, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, fetchTimeout, errSlow)
	defer cancel()
	var failures []error
	for _, host := range []string{site, "www." + site} {
		page := &url.URL{Scheme: "https", Host: host, Path: "/"}
		found, landed, pageErr := f.discover(ctx, page)
		if pageErr != nil {
			failures = append(failures, pageErr)
			if publicweb.IsHostNotFound(pageErr) {
				continue
			}
			landed = page
		}
		for _, candidate := range append(found, fallbackLinks(landed)...) {
			icon, err := f.load(ctx, candidate)
			if err == nil {
				return icon, nil
			}
			failures = append(failures, fmt.Errorf("%s: %w", candidate, err))
			if ctx.Err() != nil {
				return Icon{}, fmt.Errorf("%w for %s: %w", ErrNoIcon, site, context.Cause(ctx))
			}
		}
		if pageErr == nil {
			break
		}
	}
	return Icon{}, fmt.Errorf("%w for %s: %w", ErrNoIcon, site, errors.Join(failures...))
}

type link struct {
	href string
	side int
}

func (f *Fetcher) discover(ctx context.Context, page *url.URL) ([]string, *url.URL, error) {
	answer, err := f.web.Get(ctx, publicweb.Ask{URL: page.String(), Accept: "text/html,application/xhtml+xml", Limit: maxPageBytes})
	if err != nil {
		return nil, nil, err
	}
	landed := answer.URL
	reader, err := charset.NewReader(bytes.NewReader(answer.Body), answer.Type)
	if err != nil {
		reader = bytes.NewReader(answer.Body)
	}
	document, err := html.Parse(reader)
	if err != nil {
		return nil, landed, fmt.Errorf("parse %s: %w", landed, err)
	}
	var links []link
	for node := range document.Descendants() {
		if node.Type != html.ElementNode || node.Data != "link" {
			continue
		}
		if found, ok := iconLink(node, landed); ok {
			links = append(links, found)
		}
	}
	slices.SortStableFunc(links, func(left, right link) int { return cmp.Compare(rank(left.side), rank(right.side)) })
	hrefs := make([]string, 0, len(links))
	for _, found := range links {
		hrefs = append(hrefs, found.href)
	}
	return hrefs, landed, nil
}

func iconLink(node *html.Node, base *url.URL) (link, bool) {
	var rel, href, sizes, kind string
	for _, attribute := range node.Attr {
		switch strings.ToLower(attribute.Key) {
		case "rel":
			rel = strings.ToLower(attribute.Val)
		case "href":
			href = strings.TrimSpace(attribute.Val)
		case "sizes":
			sizes = strings.ToLower(attribute.Val)
		case "type":
			kind = strings.ToLower(attribute.Val)
		}
	}
	if href == "" || strings.Contains(kind, "svg") || !slices.ContainsFunc(strings.Fields(rel), isIconRel) {
		return link{}, false
	}
	resolved, err := base.Parse(href)
	if err != nil || strings.HasSuffix(strings.ToLower(resolved.Path), ".svg") {
		return link{}, false
	}
	if resolved.Scheme != "https" && resolved.Scheme != "http" && resolved.Scheme != "data" {
		return link{}, false
	}
	side := 0
	for size := range strings.FieldsSeq(sizes) {
		width, _, found := strings.Cut(size, "x")
		if parsed, err := strconv.Atoi(width); found && err == nil {
			side = max(side, parsed)
		}
	}
	return link{href: resolved.String(), side: side}, true
}

func isIconRel(token string) bool {
	return token == "icon" || token == "apple-touch-icon" || token == "apple-touch-icon-precomposed"
}

func rank(side int) int {
	switch {
	case side >= Size:
		return side
	case side == 0:
		return maxSide + 1
	default:
		return 2*maxSide - side
	}
}

func fallbackLinks(page *url.URL) []string {
	links := make([]string, 0, len(fallbacks))
	for _, path := range fallbacks {
		links = append(links, page.ResolveReference(&url.URL{Path: path}).String())
	}
	return links
}

func (f *Fetcher) load(ctx context.Context, address string) (Icon, error) {
	if inline, ok := strings.CutPrefix(address, "data:"); ok {
		data, err := decodeData(inline)
		if err != nil {
			return Icon{}, err
		}
		return Picture(data)
	}
	answer, err := f.web.Get(ctx, publicweb.Ask{URL: address, Accept: "image/*", Limit: maxIconBytes})
	if err != nil {
		return Icon{}, err
	}
	if strings.Contains(strings.ToLower(answer.Type), "svg") {
		return Icon{}, errors.New("the icon is an SVG")
	}
	if answer.Cut {
		return Icon{}, errTooLarge
	}
	return Picture(answer.Body)
}

func decodeData(inline string) ([]byte, error) {
	meta, payload, found := strings.Cut(inline, ",")
	if !found || !strings.HasSuffix(meta, ";base64") || strings.Contains(meta, "svg") {
		return nil, errors.New("the inline icon is not a base64 picture")
	}
	return base64.StdEncoding.DecodeString(payload)
}
