package api

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	passKey    = "pass"
	userKey    = "user"
	lastingKey = "lasting"
)

type (
	sessionKey struct{}
	viewKey    struct{}
)

// loginStore binds each saved login to its user through auth, which refuses
// a login that does not match the user's current password.
type loginStore struct {
	control.LoginStore
	codec    scs.Codec
	accounts *auth.Accounts
}

var errNoContext = errors.New("api: the login store needs the request context")

// The session manager calls the context variants; these satisfy scs.Store.
func (loginStore) Find(string) ([]byte, bool, error)      { return nil, false, errNoContext }
func (loginStore) Commit(string, []byte, time.Time) error { return errNoContext }
func (loginStore) Delete(string) error                    { return errNoContext }

// RebindLogin binds the data of a login saved before several users to user,
// so that renewing it finds its user, and returns the password stamp in it.
func RebindLogin(data []byte, user string) ([]byte, string, error) {
	var codec scs.GobCodec
	deadline, values, err := codec.Decode(data)
	if err != nil {
		return nil, "", err
	}
	values[userKey] = user
	stamp, _ := values[passKey].(string)
	data, err = codec.Encode(deadline, values)
	return data, stamp, err
}

func (s loginStore) CommitCtx(ctx context.Context, token string, data []byte, expiry time.Time) error {
	_, values, err := s.codec.Decode(data)
	if err != nil {
		return err
	}
	pass, _ := values[passKey].(string)
	user, _ := values[userKey].(string)
	if identity, ok := ctx.Value(identityKey{}).(domain.SignInIdentity); ok {
		return s.accounts.StartOIDCSession(ctx, token, user, auth.Pass(pass), identity, data, expiry)
	}
	return s.accounts.StartSession(ctx, token, user, auth.Pass(pass), data, expiry)
}

type stay struct {
	RememberMe bool `json:"rememberMe"`
	Lasting    bool `json:"lasting"`
}

type credentialsBody struct {
	Username string `json:"username"`
	Password string `json:"password"`
	stay
}

type signInReply struct {
	Mode          auth.SignInMode `json:"mode"`
	OIDC          bool            `json:"oidc,omitzero"`
	OIDCAvailable bool            `json:"oidcAvailable"`
	AutoRedirect  bool            `json:"autoRedirect"`
}

func (s *Server) methods(mode auth.SignInMode) signInReply {
	return signInReply{
		Mode:          mode,
		OIDC:          mode == auth.OIDCOnly || mode == auth.Both,
		OIDCAvailable: s.oidc != nil && s.oidc.Available(),
		AutoRedirect:  s.accounts.AutoRedirect(),
	}
}

type holderReply struct {
	signInReply
	UserID       string              `json:"userId"`
	Method       domain.SignInMethod `json:"method"`
	Username     string              `json:"username"`
	Role         control.Role        `json:"role"`
	LocalHosting localHosting        `json:"localHosting"`
	UploadLimit  int64               `json:"uploadLimit"`
}

func (s *Server) holder(holder auth.Holder, method domain.SignInMethod) holderReply {
	result := holderReply{UserID: holder.UserID, Username: holder.Username, Role: holder.Role, Method: method, signInReply: s.methods(s.accounts.Mode(holder.HasPassword))}
	result.LocalHosting = s.hosting()
	result.UploadLimit = result.LocalHosting.Limit
	return result
}

func (s *Server) checkSetup(w http.ResponseWriter, r *http.Request) {
	mode, err := s.accounts.SignInMode(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.oidc != nil && r.URL.Query().Get("retry") == "true" {
		s.oidc.Retry(r.Context())
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, struct {
		signInReply
		SetupRequired        bool   `json:"setupRequired"`
		MinimumClientVersion string `json:"minimumClientVersion"`
	}{s.methods(mode), mode == auth.Setup, s.compat.MinimumClient})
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
	body.RememberMe = true
	s.startSession(w, r, holder, pass, body.stay, http.StatusCreated)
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
		if errors.Is(err, auth.ErrBusy) {
			s.busyLog.Warn().Msg("too many sign-ins at once, some people are told to try again")
		}
		s.fail(w, err)
		return
	}
	s.startSession(w, r, holder, pass, body.stay, http.StatusOK)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, holder auth.Holder, pass auth.Pass, wanted stay, status int) {
	view, err := s.as(r.Context(), holder.UserID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !s.signInAgain(w, r, holder.UserID, pass, wanted) {
		return
	}
	respond(w, status, view.holder(holder, domain.Password))
}

// signInAgain ends the sign-in that this browser held before, so its tenant
// drops the notification devices bound to it, and holds pass under a new
// token. A password change renews with holdPass instead, which keeps them.
func (s *Server) signInAgain(w http.ResponseWriter, r *http.Request, user string, pass auth.Pass, wanted stay) bool {
	if token := s.sessions.Token(r.Context()); token != "" {
		if err := s.accounts.RevokeSession(r.Context(), auth.SessionID(token)); err != nil {
			s.fail(w, err)
			return false
		}
	}
	if !s.holdPass(w, r, user, pass, wanted.Lasting && wanted.RememberMe && !fromBrowser(r)) {
		return false
	}
	s.sessions.RememberMe(r.Context(), wanted.RememberMe)
	return true
}

func fromBrowser(r *http.Request) bool {
	return len(r.Header.Values("Origin")) > 0 || len(r.Header.Values("Sec-Fetch-Site")) > 0
}

func (s *Server) holdPass(w http.ResponseWriter, r *http.Request, user string, pass auth.Pass, lasting bool) bool {
	ctx := r.Context()
	if err := s.sessions.RenewToken(ctx); err != nil {
		s.fail(w, errors.Join(err, s.sessions.Destroy(ctx)))
		return false
	}
	s.sessions.SetDeadline(ctx, s.accounts.SessionDeadline(lasting))
	s.sessions.Put(ctx, lastingKey, lasting)
	s.sessions.Put(ctx, userKey, user)
	s.sessions.Put(ctx, passKey, string(pass))
	return true
}

// as returns the server as the tenant of user sees it, starting the tenant
// if it is not running yet.
func (s *Server) as(ctx context.Context, user string) (*Server, error) {
	runtime, err := s.tenants.Create(ctx, user)
	if err != nil {
		return nil, err
	}
	return &Server{
		site: s.site, destinations: runtime.Destinations, disk: runtime.Storage, chat: runtime.Chat,
		history: runtime.History(), notifier: runtime.Notifier, uploads: runtime.Uploads,
	}, nil
}

// scoped serves a signed-in request with the tenant of its user.
func (s *Server) scoped(handle func(*Server, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		view, ok := r.Context().Value(viewKey{}).(*Server)
		if !ok {
			respondError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		handle(view, w, r)
	}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if token := s.sessions.Token(r.Context()); token != "" {
		if err := s.accounts.RevokeSession(r.Context(), auth.SessionID(token)); err != nil {
			s.fail(w, err)
			return
		}
	}
	if err := s.sessions.Destroy(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	session := sessionOf(r.Context())
	respond(w, http.StatusOK, s.holder(session.Holder, session.Method))
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	if sessionOf(r.Context()).Method != domain.Password {
		respondError(w, http.StatusForbidden, "Sign in with your password to change it.")
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	session := sessionOf(r.Context())
	pass, err := s.accounts.ChangePassword(r.Context(), session, s.pass(r.Context()), body.CurrentPassword, body.NewPassword)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info().Str("username", session.Username).Msg("password changed, every other sign-in ended")
	if s.holdPass(w, r, session.UserID, pass, s.sessions.GetBool(r.Context(), lastingKey)) {
		// Writing the response commits the replacement session through scs.
		respond(w, http.StatusOK, s.holder(session.Holder, session.Method))
		s.notifier.RenewSession(context.WithoutCancel(r.Context()), session.SessionID, auth.SessionID(s.sessions.Token(r.Context())))
	}
}

func (s *Server) pass(ctx context.Context) auth.Pass {
	return auth.Pass(s.sessions.GetString(ctx, passKey))
}

func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		pass := s.pass(ctx)
		session, err := s.accounts.Resume(ctx, s.sessions.Token(ctx), pass)
		switch {
		case errors.Is(err, auth.ErrRefused):
			if pass != "" {
				if err := s.logins.DeleteCtx(ctx, s.sessions.Token(ctx)); err != nil {
					s.log.Error().Err(err).Msg("ending a stale sign-in failed")
				}
			}
			respondError(w, http.StatusUnauthorized, "sign in first")
			return
		case err != nil:
			s.fail(w, err)
			return
		}
		s.recordClient(r, session)
		view, err := s.as(ctx, session.UserID)
		if err != nil {
			s.fail(w, err)
			return
		}
		ctx = context.WithValue(ctx, sessionKey{}, session)
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, viewKey{}, view)))
	})
}

func sessionOf(ctx context.Context) auth.Session {
	session, _ := ctx.Value(sessionKey{}).(auth.Session)
	return session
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
