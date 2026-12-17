package oidc

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"maps"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

type runeGrant struct {
	challenge string
	identity  domain.SignInIdentity
	expires   time.Time
}

type RuneGrants struct {
	mu      guard.Mutex
	now     func() time.Time
	pending map[string]runeGrant
}

func (p *Provider) NewRuneGrants() *RuneGrants {
	return &RuneGrants{now: p.config.Now, pending: make(map[string]runeGrant)}
}

func (g *RuneGrants) Issue(challenge string, identity domain.SignInIdentity) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	maps.DeleteFunc(g.pending, func(_ string, grant runeGrant) bool { return !now.Before(grant.expires) })
	if len(g.pending) >= 1024 {
		return ""
	}
	code := rand.Text()
	g.pending[code] = runeGrant{challenge, identity, now.Add(time.Minute)}
	return code
}

func (g *RuneGrants) Redeem(code, verifier string) (domain.SignInIdentity, bool) {
	digest := sha256.Sum256([]byte(verifier))
	g.mu.Lock()
	defer g.mu.Unlock()
	grant, ok := g.pending[code]
	if !ok || subtle.ConstantTimeCompare([]byte(grant.challenge), []byte(hex.EncodeToString(digest[:]))) != 1 || !g.now().Before(grant.expires) {
		return domain.SignInIdentity{}, false
	}
	delete(g.pending, code)
	return grant.identity, true
}
