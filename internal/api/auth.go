package api

import (
	"context"
	"errors"
	"mime"
	"net/http"

	"github.com/s0up4200/blabbrr/internal/auth"
)

const passKey = "pass"

type holderKey struct{}

type credentialsBody struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	RememberMe bool   `json:"rememberMe"`
}

type holderReply struct {
	Username    string `json:"username"`
	UploadLimit int64  `json:"uploadLimit"`
}

func (s *Server) holder(holder auth.Holder) holderReply {
	result := holderReply{Username: holder.Username}
	if s.uploads != nil {
		result.UploadLimit = s.uploads.Limit()
	}
	return result
}

func (s *Server) checkSetup(w http.ResponseWriter, r *http.Request) {
	ready, err := s.accounts.Ready(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]bool{"setupRequired": !ready})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var body credentialsBody
	if !decodeJSON(w, r, &body) {
		return
	}
	holder, pass, err := s.accounts.Create(r.Context(), auth.Credentials{Username: body.Username, Password: body.Password})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info().Str("username", holder.Username).Msg("account created")
	s.startSession(w, r, holder, pass, true, http.StatusCreated)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body credentialsBody
	if !decodeJSON(w, r, &body) {
		return
	}
	holder, pass, err := s.accounts.SignIn(r.Context(), auth.Credentials{Username: body.Username, Password: body.Password})
	if err != nil {
		if errors.Is(err, auth.ErrRefused) || errors.Is(err, auth.ErrThrottled) {
			s.log.Warn().Str("remote", r.RemoteAddr).Err(err).Msg("sign-in refused")
		}
		s.fail(w, err)
		return
	}
	s.startSession(w, r, holder, pass, body.RememberMe, http.StatusOK)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, holder auth.Holder, pass auth.Pass, remember bool, status int) {
	if !s.holdPass(w, r, pass) {
		return
	}
	s.sessions.RememberMe(r.Context(), remember)
	respond(w, status, s.holder(holder))
}

func (s *Server) holdPass(w http.ResponseWriter, r *http.Request, pass auth.Pass) bool {
	ctx := r.Context()
	if err := s.sessions.RenewToken(ctx); err != nil {
		s.fail(w, errors.Join(err, s.sessions.Clear(ctx)))
		return false
	}
	s.sessions.Put(ctx, passKey, string(pass))
	return true
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.sessions.Destroy(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK, s.holder(holderOf(r.Context())))
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	pass, err := s.accounts.ChangePassword(r.Context(), s.pass(r.Context()), body.CurrentPassword, body.NewPassword)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info().Msg("password changed, every other sign-in ended")
	if s.holdPass(w, r, pass) {
		respond(w, http.StatusOK, s.holder(holderOf(r.Context())))
	}
}

func (s *Server) pass(ctx context.Context) auth.Pass {
	return auth.Pass(s.sessions.GetString(ctx, passKey))
}

func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		pass := s.pass(ctx)
		holder, err := s.accounts.Check(ctx, pass)
		switch {
		case errors.Is(err, auth.ErrRefused):
			if pass != "" {
				if err := s.sessions.Destroy(ctx); err != nil {
					s.log.Error().Err(err).Msg("ending a stale sign-in failed")
				}
			}
			respondError(w, http.StatusUnauthorized, "sign in first")
			return
		case err != nil:
			s.fail(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, holderKey{}, holder)))
	})
}

func holderOf(ctx context.Context) auth.Holder {
	holder, _ := ctx.Value(holderKey{}).(auth.Holder)
	return holder
}

func requireRequestedWith(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if r.Header.Get("X-Requested-With") == "" {
				respondError(w, http.StatusForbidden, "missing the X-Requested-With header")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		respondError(w, http.StatusUnsupportedMediaType, "send the body as application/json")
		return false
	}
	return decode(w, r, into)
}
