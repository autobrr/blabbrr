package oidc

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

const AttemptLifetime = 5 * time.Minute

// A late return can restore the chat link for retry, but cannot sign in.
const ReturnLifetime = AttemptLifetime + 5*time.Minute

type Binding struct {
	State, Value string
}

type Config struct {
	Issuer, ClientID, ClientSecret, RedirectURL string
	Now                                         func() time.Time
}

type Provider struct {
	available atomic.Bool
	discovery singleflight.Group
	retry     chan struct{}
	config    Config
	mu        guard.Mutex
	pending   map[string]attempt
	starts    *rate.Limiter
}

type RuneReturn struct {
	Port             uint16
	State, Challenge string
}

type Options struct {
	Rune     *RuneReturn
	Tab      uuid.UUID
	Remember bool
	Buffer   domain.BufferID
	Message  domain.MessageID
}

type attempt struct {
	provider               *oidc.Provider
	state, nonce, verifier string
	started                time.Time
	options                Options
}

func New(config Config, callbackPath string) (*Provider, error) {
	callback, err := url.Parse(config.RedirectURL)
	if err != nil || !validURL(config.RedirectURL) || callback.EscapedPath() != callbackPath || callback.RawQuery != "" || callback.ForceQuery {
		return nil, errors.New("invalid OIDC redirect URL for this base path")
	}
	issuer, err := url.Parse(config.Issuer)
	if err != nil || !validURL(config.Issuer) || issuer.RawQuery != "" || issuer.ForceQuery || strings.TrimSpace(config.ClientID) == "" || strings.TrimSpace(config.ClientSecret) == "" {
		return nil, errors.New("OIDC needs an issuer, client ID and client secret")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Provider{config: config, retry: make(chan struct{}, 1), pending: make(map[string]attempt), starts: rate.NewLimiter(2, 32)}, nil
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))
}

func (p *Provider) Secure() bool {
	return strings.HasPrefix(strings.ToLower(p.config.RedirectURL), "https:")
}

var client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (p *Provider) oauth(provider *oidc.Provider) oauth2.Config {
	return oauth2.Config{ClientID: p.config.ClientID, ClientSecret: p.config.ClientSecret, RedirectURL: p.config.RedirectURL, Endpoint: provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID, "email"}}
}

func (p *Provider) Available() bool { return p.available.Load() }

func (p *Provider) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		if !p.Available() {
			_, _ = p.discover(ctx)
		}
		if p.Available() {
			select {
			case <-ctx.Done():
			case <-p.retry:
			}
		} else {
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}
	return nil
}

func (p *Provider) Retry(ctx context.Context) {
	if !p.Available() && p.starts.AllowN(p.config.Now(), 1) {
		_, _ = p.discover(ctx)
	}
}

func (p *Provider) discover(ctx context.Context) (*oidc.Provider, error) {
	result := p.discovery.DoChan("discovery", func() (any, error) {
		discovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), client.Timeout)
		defer cancel()
		provider, err := p.load(discovery)
		wasAvailable := p.available.Swap(err == nil)
		if wasAvailable && err != nil {
			select {
			case p.retry <- struct{}{}:
			default:
			}
		}
		return provider, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case reply := <-result:
		if reply.Err != nil {
			return nil, reply.Err
		}
		return reply.Val.(*oidc.Provider), nil
	}
}

func (p *Provider) load(ctx context.Context) (*oidc.Provider, error) {
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), p.config.Issuer)
	if err != nil {
		return nil, errors.New("discovery failed")
	}
	var endpoints oidc.ProviderConfig
	if provider.Claims(&endpoints) != nil || !validURL(endpoints.AuthURL) || !validURL(endpoints.TokenURL) || !validURL(endpoints.JWKSURL) || (endpoints.UserInfoURL != "" && !validURL(endpoints.UserInfoURL)) {
		return nil, errors.New("invalid provider endpoints")
	}
	return provider, nil
}

func (p *Provider) Begin(ctx context.Context, options Options) (location string, binding Binding, err error) {
	if !p.starts.AllowN(p.config.Now(), 1) {
		return "", Binding{}, errors.New("too many sign-in attempts")
	}
	provider, err := p.discover(ctx)
	if err != nil {
		return "", Binding{}, err
	}
	now := p.config.Now()
	a := attempt{provider: provider, state: rand.Text(), nonce: rand.Text(), verifier: oauth2.GenerateVerifier(), started: now, options: options}
	binding = Binding{State: a.state, Value: rand.Text()}
	p.mu.Lock()
	defer p.mu.Unlock()
	const maxPending = 1024
	lifetime := ReturnLifetime
	if len(p.pending) >= maxPending {
		lifetime = AttemptLifetime
	}
	maps.DeleteFunc(p.pending, func(_ string, old attempt) bool {
		return !now.Before(old.started.Add(lifetime))
	})
	if len(p.pending) >= maxPending {
		return "", Binding{}, errors.New("too many pending attempts")
	}
	p.pending[binding.Value] = a
	config := p.oauth(provider)
	return config.AuthCodeURL(a.state, oidc.Nonce(a.nonce), oauth2.S256ChallengeOption(a.verifier)), binding, nil
}

type Result struct {
	Options
	Identity domain.SignInIdentity
}

func (p *Provider) Complete(ctx context.Context, binding, state, code string) (Result, error) {
	p.mu.Lock()
	a, ok := p.pending[binding]
	matched := ok && state == a.state
	if matched {
		delete(p.pending, binding)
	}
	p.mu.Unlock()
	now := p.config.Now()
	if !matched || !now.Before(a.started.Add(ReturnLifetime)) {
		return Result{}, errors.New("invalid attempt")
	}
	result := Result{Options: a.options}
	if code == "" || !now.Before(a.started.Add(AttemptLifetime)) {
		return result, errors.New("cancelled or expired attempt")
	}
	ctx = oidc.ClientContext(ctx, client)
	config := p.oauth(a.provider)
	token, err := config.Exchange(ctx, code, oauth2.VerifierOption(a.verifier))
	if err != nil {
		return result, errors.New("token exchange failed")
	}
	raw, _ := token.Extra("id_token").(string)
	verifier := a.provider.Verifier(&oidc.Config{ClientID: config.ClientID, Now: p.config.Now})
	id, err := verifier.Verify(ctx, raw)
	if err != nil || id.Issuer != p.config.Issuer || id.Subject == "" || id.Nonce != a.nonce || id.IssuedAt.IsZero() || id.IssuedAt.After(p.config.Now().Add(time.Minute)) {
		return result, errors.New("invalid ID token")
	}
	var claims struct {
		Email           string `json:"email"`
		Verified        bool   `json:"email_verified"`
		AuthorizedParty string `json:"azp"`
	}
	if id.Claims(&claims) != nil || ((len(id.Audience) > 1 || claims.AuthorizedParty != "") && claims.AuthorizedParty != config.ClientID) {
		return result, errors.New("invalid ID token claims")
	}
	if id.AccessTokenHash != "" && id.VerifyAccessToken(token.AccessToken) != nil {
		return result, errors.New("invalid access token hash")
	}
	identity := domain.SignInIdentity{Issuer: id.Issuer, Subject: id.Subject}
	if claims.Verified && claims.Email != "" {
		identity.VerifiedEmail = claims.Email
	} else if a.provider.UserInfoEndpoint() != "" {
		info, err := a.provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
		if err != nil || info.Subject != id.Subject {
			return result, errors.New("UserInfo verification failed")
		}
		if info.EmailVerified {
			identity.VerifiedEmail = info.Email
		}
	}
	result.Identity = identity
	return result, nil
}
