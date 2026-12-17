package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"uuid"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/oidc"
)

const callbackRoute = "/auth/oidc/callback"

func (b Base) OIDCCallback() string { return b.Path() + "api" + callbackRoute }

type identityKey struct{}

const attemptPrefix = "blabbrr_oidc_"

func (s *Server) attemptCookie(name, value string, age int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // G124: Secure is mandatory for HTTPS, only loopback callbacks allow HTTP
		Name: name, Value: value, Path: s.base.OIDCCallback(), MaxAge: age,
		Secure: s.sessions.Cookie.Secure, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
}

func (s *Server) returnToChat(w http.ResponseWriter, r *http.Request, options oidc.Options, failure string) {
	query := url.Values{"signin": {"complete"}}
	if failure != "" {
		s.log.Warn().Str("reason", failure).Msg("OpenID Connect sign-in failed")
		query.Set("signin", "failed")
	}
	if !options.Remember {
		query.Set("remember", "false")
	}
	if options.Tab != uuid.Nil() {
		query.Set("tab", options.Tab.String())
	}
	if options.Buffer > 0 && options.Message > 0 {
		query.Set("buffer", strconv.FormatInt(int64(options.Buffer), 10))
		query.Set("message", strconv.FormatInt(int64(options.Message), 10))
	}
	http.Redirect(w, r, s.base.Path()+"?"+query.Encode(), http.StatusSeeOther)
}

func (s *Server) startOIDC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	query := r.URL.Query()
	options := oidc.Options{
		Remember: query.Get("remember") == "true",
		Buffer:   queryID[domain.BufferID](query.Get("buffer")),
		Message:  queryID[domain.MessageID](query.Get("message")),
	}
	if tab, err := uuid.Parse(query.Get("tab")); err == nil {
		options.Tab = tab
	}
	ready, err := s.accounts.Ready(r.Context())
	if err != nil || !ready || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		s.returnToChat(w, r, options, "sign-in unavailable")
		return
	}
	location, binding, err := s.oidc.Begin(r.Context(), options)
	if err != nil {
		s.returnToChat(w, r, options, err.Error())
		return
	}
	http.SetCookie(w, s.attemptCookie(attemptPrefix+binding.State, binding.Value, int(oidc.ReturnLifetime.Seconds())))
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (s *Server) completeOIDC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	q := r.URL.Query()
	cookie, err := r.Cookie(attemptPrefix + q.Get("state"))
	if err != nil {
		s.returnToChat(w, r, oidc.Options{}, "missing sign-in cookie")
		return
	}
	http.SetCookie(w, s.attemptCookie(cookie.Name, "", -1))
	code := q.Get("code")
	if q.Has("error") || len(q["state"]) != 1 || len(q["code"]) != 1 {
		code = ""
	}
	result, err := s.oidc.Complete(r.Context(), cookie.Value, q.Get("state"), code)
	if err != nil {
		s.returnToChat(w, r, result.Options, err.Error())
		return
	}
	pass, err := s.accounts.SignInOIDC(r.Context(), result.Identity)
	if err != nil {
		s.returnToChat(w, r, result.Options, "account access denied")
		return
	}
	ctx := context.WithValue(r.Context(), identityKey{}, result.Identity)
	s.sessions.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.holdPass(w, r, pass) {
			return
		}
		s.sessions.RememberMe(r.Context(), result.Remember)
		s.returnToChat(w, r, result.Options, "")
	})).ServeHTTP(w, r.WithContext(ctx))
}

func (p Public) MatchesCallback(callback string) bool {
	return p.address == "" || p.link("api"+callbackRoute) == callback
}
