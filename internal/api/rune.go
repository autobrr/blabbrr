package api

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/oidc"
)

func (s *Server) startRune(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	site, mode := r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Sec-Fetch-Mode")
	if (site != "" && site != "none") || (mode != "" && mode != "navigate") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	q := r.URL.Query()
	port, err := strconv.ParseUint(q.Get("port"), 10, 16)
	valid := func(name string) bool {
		value, err := hex.DecodeString(q.Get(name))
		return len(q[name]) == 1 && err == nil && len(value) == 32
	}
	if err != nil || port < 1024 || len(q["port"]) != 1 || !valid("state") || !valid("challenge") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	target := &oidc.RuneReturn{Port: uint16(port), State: q.Get("state"), Challenge: strings.ToLower(q.Get("challenge"))}
	s.beginOIDC(w, r, oidc.Options{Rune: target})
}

func returnRune(w http.ResponseWriter, r *http.Request, target *oidc.RuneReturn, code string) {
	q := url.Values{"state": {target.State}}
	if code == "" {
		q.Set("error", "failed")
	} else {
		q.Set("code", code)
	}
	location := "http://127.0.0.1:" + strconv.Itoa(int(target.Port)) + "/blabbrr?" + q.Encode()
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (s *Server) redeemRune(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
		Remember bool   `json:"rememberMe"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	identity, ok := s.rune.Redeem(body.Code, body.Verifier)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	holder, pass, err := s.accounts.SignInOIDC(r.Context(), identity)
	if err != nil {
		s.fail(w, err)
		return
	}
	view, err := s.as(r.Context(), holder.UserID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.saveOIDCSession(w, r, identity, holder.UserID, pass, body.Remember, func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusOK, view.holder(holder, domain.OIDC))
	})
}
