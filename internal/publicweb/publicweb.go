package publicweb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"

	"code.dny.dev/ssrf"
)

const (
	requestTimeout = 5 * time.Second
	maxRedirects   = 5
)

var publicOnly = ssrf.New(ssrf.WithAnyPort(), ssrf.WithAllowedV6Prefixes(ssrf.IPv6NAT64Prefix))

type Client struct {
	http  *http.Client
	agent string
}

func New(agent string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = (&net.Dialer{Timeout: requestTimeout, KeepAlive: 30 * time.Second, Control: dialPublic}).DialContext
	return &Client{http: &http.Client{Transport: transport, CheckRedirect: limitRedirects}, agent: agent}
}

func Unguarded(client *http.Client, agent string) *Client {
	limited := *client
	limited.CheckRedirect = limitRedirects
	return &Client{http: &limited, agent: agent}
}

func limitRedirects(_ *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("the site redirected more than %d times", maxRedirects)
	}
	return nil
}

func dialPublic(network, address string, conn syscall.RawConn) error {
	if err := publicOnly.Safe(network, address, conn); err != nil {
		return err
	}
	ip := netip.MustParseAddrPort(address).Addr()
	if !ssrf.IPv6NAT64Prefix.Contains(ip) {
		return nil
	}
	mapped := ip.As16()
	return publicOnly.SafeAddr(netip.AddrFrom4([4]byte(mapped[12:])))
}

type Ask struct {
	URL            string
	Accept         string
	AcceptLanguage string
	Limit          int64
	Follow         func(*url.URL) error
	// Skim returns what reads the part of an answer that matters, by content
	// type. The download ends once that returns. Without it, or for nil, Get
	// reads the whole answer.
	Skim func(contentType string) func(io.Reader)
}

type Answer struct {
	URL  *url.URL
	Type string
	Body []byte
	Cut  bool
}

func (c *Client) Get(ctx context.Context, ask Ask) (Answer, error) {
	client := c.http
	if ask.Follow != nil {
		checked := *c.http
		checked.CheckRedirect = func(request *http.Request, via []*http.Request) error {
			if err := limitRedirects(request, via); err != nil {
				return err
			}
			return ask.Follow(request.URL)
		}
		client = &checked
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, ask.URL, nil)
	if err != nil {
		return Answer{}, err
	}
	request.Header.Set("User-Agent", c.agent)
	request.Header.Set("Accept", ask.Accept)
	if ask.AcceptLanguage != "" {
		request.Header.Set("Accept-Language", ask.AcceptLanguage)
	}
	response, err := client.Do(request)
	if err != nil {
		return Answer{}, err
	}
	if response.StatusCode >= http.StatusBadRequest {
		drain(response)
		return Answer{}, fmt.Errorf("%s answered %d", ask.URL, response.StatusCode)
	}
	var skim func(io.Reader)
	if ask.Skim != nil {
		skim = ask.Skim(response.Header.Get("Content-Type"))
	}
	content := io.LimitReader(response.Body, ask.Limit+1)
	var body []byte
	if skim == nil {
		defer drain(response)
		body, err = io.ReadAll(content)
	} else {
		defer response.Body.Close()
		body, err = skimmed(content, skim)
	}
	if err != nil {
		return Answer{}, fmt.Errorf("read %s: %w", ask.URL, err)
	}
	cut := int64(len(body)) > ask.Limit
	if cut {
		body = body[:ask.Limit]
	}
	return Answer{URL: response.Request.URL, Type: response.Header.Get("Content-Type"), Body: body, Cut: cut}, nil
}

// skimmed returns what skim read of content.
func skimmed(content io.Reader, skim func(io.Reader)) ([]byte, error) {
	var body bytes.Buffer
	watched := &watchedReader{Reader: content}
	skim(io.TeeReader(watched, &body))
	return body.Bytes(), watched.err
}

// watchedReader keeps the error that ended a read early.
type watchedReader struct {
	io.Reader
	err error
}

func (r *watchedReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

func drain(response *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	_ = response.Body.Close()
}

func IsHostNotFound(err error) bool {
	failed, ok := errors.AsType[*net.DNSError](err)
	return ok && failed.IsNotFound
}
