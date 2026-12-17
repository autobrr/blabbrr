package api

import (
	"context"
	"net/http"

	"github.com/s0up4200/blabbrr/internal/oidc"
)

const callbackRoute = "/auth/oidc/callback"

func (b Base) OIDCCallback() string { return b.Path() + "api" + callbackRoute }

type identityKey struct{}

func (s *Server) attemptCookie(value string, age int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // G124: Secure is mandatory for HTTPS, only loopback callbacks allow HTTP
		Name: "blabbrr_oidc", Value: value, Path: s.base.OIDCCallback(), MaxAge: age,
		Secure: s.sessions.Cookie.Secure, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
}

func (s *Server) oidcFailed(w http.ResponseWriter, r *http.Request, reason string) {
	s.log.Warn().Str("reason", reason).Msg("OpenID Connect sign-in failed")
	http.Redirect(w, r, s.base.Path()+"?signin=failed", http.StatusSeeOther)
}

func (s *Server) startOIDC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	ready, err := s.accounts.Ready(r.Context())
	if err != nil || !ready || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		s.oidcFailed(w, r, "sign-in unavailable")
		return
	}
	location, binding, err := s.oidc.Begin(r.Context(), r.URL.Query().Get("remember") == "true")
	if err != nil {
		s.oidcFailed(w, r, err.Error())
		return
	}
	http.SetCookie(w, s.attemptCookie(binding, int(oidc.AttemptLifetime.Seconds())))
	http.Redirect(w, r, location, http.StatusSeeOther) //nolint:gosec // G710: Begin takes the destination only from the configured issuer’s discovery document
}

func (s *Server) completeOIDC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	cookie, err := r.Cookie("blabbrr_oidc")
	if err != nil {
		s.oidcFailed(w, r, "missing sign-in cookie")
		return
	}
	http.SetCookie(w, s.attemptCookie("", -1))
	q := r.URL.Query()
	code := q.Get("code")
	if q.Has("error") || len(q["state"]) != 1 || len(q["code"]) != 1 {
		code = ""
	}
	result, err := s.oidc.Complete(r.Context(), cookie.Value, q.Get("state"), code)
	if err != nil {
		s.oidcFailed(w, r, err.Error())
		return
	}
	pass, err := s.accounts.SignInOIDC(r.Context(), result.Identity)
	if err != nil {
		s.oidcFailed(w, r, "account access denied")
		return
	}
	ctx := context.WithValue(r.Context(), identityKey{}, result.Identity)
	s.sessions.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.holdPass(w, r, pass) {
			return
		}
		s.sessions.RememberMe(r.Context(), result.Remember)
		http.Redirect(w, r, s.base.Path(), http.StatusSeeOther)
	})).ServeHTTP(w, r.WithContext(ctx))
}

func (p Public) MatchesCallback(callback string) bool {
	return p.address == "" || p.link("api"+callbackRoute) == callback
}
