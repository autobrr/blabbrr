package api

import (
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/capacity"

	"github.com/alexedwards/scs/v2"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/klauspost/compress/gzhttp"
	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/compat"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/oidc"
	"github.com/s0up4200/blabbrr/internal/presets"
	"github.com/s0up4200/blabbrr/internal/previews"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/tenant"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

const (
	requestTimeout = 15 * time.Second
	searchTimeout  = 3 * time.Second
	maxBodyBytes   = 64 << 10
	SessionCookie  = "snug_user_session"
)

type Parts struct {
	// Tenants runs each user's chat. Requests reach the tenant of the user
	// that signed in.
	Tenants  *tenant.Registry
	OIDC     *oidc.Provider
	Accounts *auth.Accounts
	Logins   control.LoginStore
	// ExternalUploads serves the account's upload destinations.
	ExternalUploads bool
	// UploadLimit is the largest file in bytes that built-in hosting takes,
	// or zero when it is off.
	UploadLimit int64
	Web         fs.FS
	Log         zerolog.Logger
	// Stopping closes when the server shuts down. It ends the event streams,
	// which otherwise stay open until the grace period runs out.
	Stopping <-chan struct{}
}

type Config struct {
	Base          Base
	Public        Public
	SecureCookies bool
	Version       string
	heartbeat     time.Duration
}

// Server is the HTTP API as one request sees it. Signed-in requests carry
// the tenant of their user; the rest leave the tenant fields empty.
type Server struct {
	*site
	destinations *bouncer.UploadDestinations
	disk         *capacity.Budget
	chat         *bouncer.Bouncer
	history      *history.Reader
	notifier     *push.Notifier
	uploads      *uploads.Store
}

type site struct {
	tenants         *tenant.Registry
	rune            *oidc.RuneGrants
	oidc            *oidc.Provider
	accounts        *auth.Accounts
	externalUploads bool
	uploadLimit     int64
	web             fs.FS
	log             zerolog.Logger
	busyLog         zerolog.Logger
	base            Base
	heartbeat       time.Duration
	sessions        *scs.SessionManager
	logins          control.LoginStore
	pushMu          guard.Mutex
	public          Public
	version         string
	compat          compat.Versions
	stopping        <-chan struct{}
}

func New(parts Parts, config Config) http.Handler {
	sessions := scs.New()
	sessions.Store = loginStore{parts.Logins, sessions.Codec, parts.Accounts}
	sessions.Cookie.Name = SessionCookie
	sessions.Cookie.Path = config.Base.Path()
	sessions.Cookie.HttpOnly = true
	sessions.Cookie.SameSite = http.SameSiteLaxMode
	sessions.Cookie.Secure = config.SecureCookies || (parts.OIDC != nil && parts.OIDC.Secure())
	sessions.Cookie.Persist = false
	server := &Server{site: &site{
		tenants:         parts.Tenants,
		oidc:            parts.OIDC,
		accounts:        parts.Accounts,
		externalUploads: parts.ExternalUploads,
		uploadLimit:     parts.UploadLimit,
		web:             parts.Web,
		log:             parts.Log,
		busyLog:         parts.Log.Sample(&zerolog.BurstSampler{Burst: 1, Period: time.Minute}),
		base:            config.Base,
		heartbeat:       cmp.Or(config.heartbeat, heartbeatInterval),
		sessions:        sessions,
		logins:          parts.Logins,
		public:          config.Public,
		version:         config.Version,
		compat:          compat.Read().For(config.Version),
		stopping:        parts.Stopping,
	}}

	router := chi.NewRouter()
	router.Use(middleware.Recoverer)
	router.Route("/api", func(api chi.Router) {
		api.Use(http.NewCrossOriginProtection().Handler, requireRequestedWith)
		if server.oidc != nil {
			server.rune = server.oidc.NewRuneGrants()
			api.With(middleware.Timeout(requestTimeout)).Get("/auth/oidc/rune", server.startRune)
			api.With(middleware.Timeout(requestTimeout)).Post("/auth/oidc/rune/redeem", server.redeemRune)
			api.With(middleware.Timeout(requestTimeout)).Get("/auth/oidc/start", server.startOIDC)
			api.With(middleware.Timeout(requestTimeout)).Get(callbackRoute, server.completeOIDC)
		}
		api.Group(func(public chi.Router) {
			public.Use(sessions.LoadAndSave, middleware.Timeout(requestTimeout))
			public.Get("/auth/check-setup", server.checkSetup)
			public.Post("/auth/setup", server.setup)
			public.Post("/auth/login", server.login)
			public.Post("/auth/logout", server.logout)
		})
		api.Group(func(private chi.Router) {
			private.Use(sessions.LoadAndSave, server.requireSession)
			private.Get("/events", server.scoped((*Server).events))
			private.Post("/uploads", server.scoped((*Server).upload))
			private.With(middleware.Timeout(10*time.Minute)).Post("/storage/preview", server.scoped((*Server).previewRetention))
			private.With(middleware.Timeout(10*time.Minute)).Post("/storage/cleanup/preview", server.scoped((*Server).previewCleanup))
			private.With(middleware.Timeout(20*time.Second)).Post("/soju/review", server.scoped((*Server).reviewSoju))
			private.With(middleware.Timeout(40*time.Second)).Post("/soju/moves/plan", server.scoped((*Server).planMove))
			private.With(middleware.Timeout(40*time.Second)).Post("/soju/preview", server.scoped((*Server).previewSoju))
			private.With(middleware.Timeout(30*time.Second)).Post("/soju/setup", server.scoped((*Server).setUpSoju))
			move := private.With(middleware.Timeout(70 * time.Second))
			move.Post("/soju/move", server.scoped((*Server).moveSoju))
			move.Post("/soju/move/pinned", server.scoped((*Server).moveSoju))
			uncompressed := private.With(middleware.Timeout(requestTimeout))
			uncompressed.Put("/auth/password", server.scoped((*Server).changePassword))
			if server.externalUploads {
				uncompressed.Post("/upload-destinations/{destination}/grant", server.scoped((*Server).grantUpload))
			}
			private.Group(func(bounded chi.Router) {
				bounded.Use(middleware.Timeout(requestTimeout), compress(gzip.BestSpeed, "application/json"))
				bounded.Get("/auth/me", server.scoped((*Server).me))
				bounded.Get("/version", server.scoped((*Server).versions))
				if server.externalUploads {
					bounded.Put("/upload-default", server.scoped((*Server).setUploadDefault))
					bounded.Get("/upload-destinations", server.scoped((*Server).listDestinations))
					bounded.Post("/upload-destinations", server.scoped((*Server).saveDestination))
					bounded.Put("/upload-destinations/{destination}", server.scoped((*Server).saveDestination))
					bounded.Delete("/upload-destinations/{destination}", server.scoped((*Server).removeDestination))
					bounded.Post("/upload-destinations/{destination}/guest", server.scoped((*Server).saveGuest))
				}
				bounded.Get("/buffers/{buffer}/messages", server.scoped((*Server).page))
				bounded.Post("/buffers/{buffer}/messages", server.scoped((*Server).send))
				bounded.Put("/buffers/{buffer}/read", server.scoped((*Server).markRead))
				bounded.Put("/buffers/{buffer}/muted", server.scoped((*Server).muteBuffer))
				bounded.Put("/buffers/{buffer}/mentions", server.scoped((*Server).excludeMentions))
				bounded.Put("/buffers/{buffer}/order", server.scoped((*Server).orderBuffers))
				bounded.Put("/buffers/{buffer}/place", server.scoped((*Server).moveConversation))
				bounded.Post("/conversations/reset", server.scoped((*Server).resetConversations))
				bounded.Post("/conversations/close", server.scoped((*Server).closeChats))
				bounded.Put("/buffers/{buffer}/relays", server.scoped((*Server).setRelay))
				bounded.Put("/buffers/{buffer}/previews", server.scoped((*Server).choosePreviews))
				bounded.Get("/buffers/{buffer}/preview", server.scoped((*Server).linkPreview))
				bounded.Get("/previews/{token}", server.scoped((*Server).previewPicture))
				bounded.Get("/buffers/{buffer}/members", server.scoped((*Server).members))
				bounded.Post("/buffers/{buffer}/moderate", server.scoped((*Server).moderate))
				bounded.Get("/buffers/{buffer}/settings", server.scoped((*Server).channelSettings))
				bounded.Get("/messages/{message}/reply-plan", server.scoped((*Server).replyPlan))
				bounded.Put("/messages/{message}/bookmark", server.scoped((*Server).bookmark))
				bounded.Get("/search", server.scoped((*Server).search))
				bounded.Get("/mentions", server.scoped((*Server).mentions))
				bounded.Get("/mention-words", server.scoped((*Server).mentionWords))
				bounded.Put("/mention-words", server.scoped((*Server).setMentionWords))
				bounded.Get("/mention-words/preview", server.scoped((*Server).previewMentions))
				bounded.Get("/storage", server.scoped((*Server).storage))
				bounded.Put("/storage/retention", server.scoped((*Server).confirmRetention))
				bounded.Put("/storage/logging", server.scoped((*Server).saveLogging))
				bounded.Get("/storage/cleanup", server.scoped((*Server).cleanupStatus))
				bounded.Put("/storage/cleanup", server.scoped((*Server).confirmCleanup))
				bounded.Put("/buffers/{buffer}/type", server.scoped((*Server).channelType))
				bounded.Get("/buffers/{buffer}/deletion", server.scoped((*Server).deletionSize))
				bounded.Delete("/buffers/{buffer}", server.scoped((*Server).deleteConversation))
				bounded.Get("/preferences", server.scoped((*Server).preferences))
				bounded.Patch("/preferences", server.scoped((*Server).changePreferences))
				bounded.Get("/presets", server.scoped((*Server).presets))
				bounded.Post("/networks", server.scoped((*Server).addNetwork))
				bounded.Post("/networks/pinned", server.scoped((*Server).addNetwork))
				bounded.Put("/networks/order", server.scoped((*Server).orderNetworks))
				bounded.Get("/networks/{network}", server.scoped((*Server).networkSettings))
				bounded.Put("/networks/{network}", server.scoped((*Server).editNetwork))
				bounded.Put("/networks/{network}/pinned", server.scoped((*Server).editNetwork))
				bounded.Put("/networks/{network}/connected", server.scoped((*Server).setConnected))
				bounded.Post("/networks/{network}/operator", server.scoped((*Server).signInOperator))
				bounded.Put("/networks/{network}/muted", server.scoped((*Server).muteNetwork))
				bounded.Get("/networks/{network}/icon", server.scoped((*Server).networkIcon))
				bounded.Delete("/networks/{network}", server.scoped((*Server).removeNetwork))
				bounded.Post("/soju/networks", server.scoped((*Server).sojuNetworks))
				bounded.Post("/soju/imports", server.scoped((*Server).importSoju))
				bounded.Post("/soju/history", server.scoped((*Server).bringOldMessages))
				bounded.Post("/soju/moves", server.scoped((*Server).startMove))
				bounded.Put("/activity", server.scoped((*Server).reportActivity))
				bounded.Get("/push", server.scoped((*Server).pushKey))
				bounded.Put("/push/devices", server.scoped((*Server).pushRegister))
				bounded.Delete("/push/devices", server.scoped((*Server).pushForget))
			})
		})
	})
	web := compress(gzip.DefaultCompression,
		"text/html", "text/css", "text/javascript", "text/plain", "application/json", "application/manifest+json", "application/wasm", "image/svg+xml")
	router.NotFound(web(http.HandlerFunc(server.serveWeb)).ServeHTTP)
	return server.routes(router)
}

func (s *Server) routes(site *chi.Mux) http.Handler {
	downloads := site
	files := s.public.filePath()
	if s.public.files != nil {
		downloads = chi.NewRouter()
		downloads.Use(middleware.Recoverer)
		downloads.MethodNotAllowed(http.NotFound)
	}
	if s.uploadLimit > 0 {
		downloads.Get(files+"/{token}/{name}", s.uploaded)
		downloads.Head(files+"/{token}/{name}", s.uploaded)
	}
	var chat http.Handler = site
	if s.base.prefix() != "" {
		chat = s.mountAtBase(site)
	}
	if s.public.files == nil {
		return chat
	}
	hosts := make(map[string]http.Handler)
	for _, host := range authorities(s.public.chat) {
		hosts[host] = chat
	}
	for _, host := range authorities(s.public.files) {
		hosts[host] = downloads
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler := hosts[strings.ToLower(r.Host)]
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

func (s *Server) mountAtBase(site http.Handler) http.Handler {
	base := s.base
	outer := chi.NewRouter()
	outer.Handle(base.prefix()+"/*", http.StripPrefix(base.prefix(), site))
	outer.Get(base.prefix(), func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, base.Path(), http.StatusMovedPermanently)
	})
	if s.public.files == nil {
		outer.NotFound(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "blabbrr is served at "+base.Path(), http.StatusNotFound)
		})
	}
	return outer
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	query := r.URL.Query()
	cursor := history.Latest()
	switch {
	case query.Has("before"):
		cursor = history.Before(queryID[domain.MessageID](query.Get("before")))
	case query.Has("after"):
		cursor = history.After(queryID[domain.MessageID](query.Get("after")))
	case query.Has("around"):
		id := queryID[domain.MessageID](query.Get("around"))
		if query.Get("unread") == "1" {
			cursor = history.UnreadBoundary(id)
		} else {
			cursor = history.Around(id)
		}
	}
	limit, _ := strconv.Atoi(query.Get("limit"))
	page, err := s.history.Page(r.Context(), buffer, cursor, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, struct {
		history.Page
		Nicks []string `json:"nicks,omitempty"`
	}{page, s.chat.InlineNicks(r.Context(), buffer, page.Messages)})
}

func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var body struct {
		ConfirmAutobrr history.AutobrrRevision `json:"confirmAutobrr"`
		Text           string                  `json:"text"`
		ClientTag      string                  `json:"clientTag"`
		Follow         bool                    `json:"follow"`
		ReplyTo        domain.MessageID        `json:"replyTo"`
		Quote          bouncer.QuoteMode       `json:"quote"`
	}
	if !decode(w, r, &body) {
		return
	}
	sent, err := s.chat.Send(r.Context(), bouncer.SendRequest{
		ConfirmAutobrr: body.ConfirmAutobrr,
		Buffer:         buffer, Text: body.Text, ClientTag: body.ClientTag, Follow: body.Follow, ReplyTo: body.ReplyTo, Quote: body.Quote,
	})
	partial := errors.Is(err, bouncer.ErrPartialSend)
	if err != nil && !partial {
		s.fail(w, err)
		return
	}
	reply := map[string]any{"messages": sent.Messages, "partial": partial}
	if sent.Opened != 0 {
		reply["opened"] = sent.Opened
	}
	if sent.Note != "" {
		reply["note"] = sent.Note
	}
	respond(w, http.StatusOK, reply)
}

func (s *Server) markRead(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var body domain.ReadChange
	if !decode(w, r, &body) {
		return
	}
	chosen := 0
	for _, given := range []bool{body.From != 0, body.UpTo != 0, body.MentionsUpTo != 0, len(body.Mentions) > 0} {
		if given {
			chosen++
		}
	}
	if chosen > 1 || body.From < 0 || body.UpTo < 0 || body.MentionsUpTo < 0 {
		respondError(w, http.StatusBadRequest, "choose one read position")
		return
	}
	state, err := s.chat.SetRead(r.Context(), buffer, body)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, state)
}

func (s *Server) muteBuffer(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var body struct {
		Muted   bool `json:"muted"`
		Minutes int  `json:"minutes"`
	}
	if !decode(w, r, &body) {
		return
	}
	changed, err := s.chat.MuteBuffer(r.Context(), buffer, body.Muted, body.Minutes)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, changed)
}

func (s *Server) excludeMentions(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var body struct {
		Excluded bool `json:"excluded"`
	}
	if !decode(w, r, &body) {
		return
	}
	changed, err := s.chat.ExcludeMentions(r.Context(), buffer, body.Excluded)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, changed)
}

func (s *Server) bookmark(w http.ResponseWriter, r *http.Request) {
	message, ok := pathID[domain.MessageID](w, r, "message")
	if !ok {
		return
	}
	var body struct {
		Saved bool `json:"saved"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.chat.Bookmark(r.Context(), message, body.Saved); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setRelay(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var body struct {
		Nick  string `json:"nick"`
		Relay bool   `json:"relay"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.chat.SetRelay(r.Context(), buffer, body.Nick, body.Relay); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) orderBuffers(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var order domain.BuffersOrdered
	if !decode(w, r, &order) {
		return
	}
	if err := s.chat.OrderBuffers(r.Context(), id, order); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) moveConversation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var move domain.ConversationMove
	if !decode(w, r, &move) {
		return
	}
	if err := s.chat.MoveConversation(r.Context(), id, move); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resetConversations(w http.ResponseWriter, r *http.Request) {
	var reset domain.ConversationReset
	if !decode(w, r, &reset) {
		return
	}
	if err := s.chat.ResetConversations(r.Context(), reset); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) closeChats(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Chats []domain.ChatState `json:"chats"`
	}
	if !decode(w, r, &body) {
		return
	}
	outcomes, err := s.chat.CloseChats(r.Context(), body.Chats)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, map[string][]domain.ChatClosed{"chats": outcomes})
}

func (s *Server) orderNetworks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Networks []domain.NetworkID `json:"networks"`
	}
	if !decode(w, r, &body) {
		return
	}
	order, err := s.chat.OrderNetworks(r.Context(), body.Networks)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"networks": order})
}

func (s *Server) muteNetwork(w http.ResponseWriter, r *http.Request) {
	network, ok := pathID[domain.NetworkID](w, r, "network")
	if !ok {
		return
	}
	var body struct {
		Muted bool `json:"muted"`
	}
	if !decode(w, r, &body) {
		return
	}
	changed, err := s.chat.MuteNetwork(r.Context(), network, body.Muted)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, changed)
}

func (s *Server) networkIcon(w http.ResponseWriter, r *http.Request) {
	network, ok := pathID[domain.NetworkID](w, r, "network")
	if !ok {
		return
	}
	picture, hash, err := s.chat.NetworkIcon(r.Context(), network)
	if err != nil {
		s.fail(w, err)
		return
	}
	tag := `"` + hash + `"`
	header := w.Header()
	header.Set("Content-Type", "image/png")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'")
	header.Set("ETag", tag)
	if r.URL.Query().Get("v") == hash {
		header.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		header.Set("Cache-Control", "private, no-cache")
	}
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(picture)
}

func (s *Server) members(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	members, err := s.chat.Members(r.Context(), buffer)
	if err != nil {
		s.fail(w, err)
		return
	}
	powers, err := s.chat.Powers(r.Context(), buffer)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"members": members, "may": powers.May, "byAccount": powers.ByAccount})
}

func (s *Server) channelSettings(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	settings, err := s.chat.ChannelSettings(r.Context(), buffer)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, settings)
}

func (s *Server) moderate(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var action moderation.Action
	if !decode(w, r, &action) {
		return
	}
	moderated, err := s.chat.Moderate(r.Context(), buffer, action)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, moderated)
}

func (s *Server) replyPlan(w http.ResponseWriter, r *http.Request) {
	message, ok := pathID[domain.MessageID](w, r, "message")
	if !ok {
		return
	}
	plan, err := s.chat.PlanReply(r.Context(), message, bouncer.QuoteMode(r.URL.Query().Get("quote")))
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, plan)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), searchTimeout)
	defer cancel()
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("limit"))
	result, err := s.history.SearchBack(ctx, history.SearchRequest{
		Text:   query.Get("q"),
		Scope:  queryID[domain.BufferID](query.Get("buffer")),
		Before: queryID[domain.MessageID](query.Get("before")),
		Limit:  limit,
		Zone:   queryZone(query.Get("zone")),
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, result)
}

// queryZone returns nil for a missing or unknown time zone.
func queryZone(name string) *time.Location {
	if name == "" {
		return nil
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return zone
}

func (s *Server) mentions(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("limit"))
	messages, err := s.history.Mentions(r.Context(), queryID[domain.MessageID](query.Get("before")), limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if messages == nil {
		messages = []domain.Message{}
	}
	respond(w, http.StatusOK, map[string][]domain.Message{"messages": messages})
}

func (s *Server) presets(w http.ResponseWriter, _ *http.Request) {
	catalog, err := presets.All()
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, catalog)
}

func (s *Server) addNetwork(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pins         []string          `json:"pins"`
		Preset       string            `json:"preset"`
		Name         string            `json:"name"`
		Values       map[string]string `json:"values"`
		Secrets      map[string]string `json:"secrets"`
		Channels     []string          `json:"channels"`
		JoinAnnounce bool              `json:"joinAnnounce"`
		Address      string            `json:"address"`
		TLS          *bool             `json:"tls"`
	}
	if !decode(w, r, &body) {
		return
	}
	preset, err := presets.Find(body.Preset)
	if err != nil {
		s.fail(w, err)
		return
	}
	if body.Address != "" {
		preset.Address = body.Address
	}
	if body.TLS != nil {
		preset.TLS = *body.TLS
	}
	config, err := preset.Plan(presets.Setup{Name: body.Name, Values: body.Values, Secrets: body.Secrets, Channels: body.Channels, JoinAnnounce: body.JoinAnnounce})
	if err != nil {
		s.fail(w, err)
		return
	}
	config.Pins = body.Pins
	status, err := s.chat.AddNetwork(r.Context(), config)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusCreated, status)
}

func (s *Server) networkSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.NetworkID](w, r, "network")
	if !ok {
		return
	}
	settings, err := s.chat.NetworkSettings(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, settings)
}

func (s *Server) editNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.NetworkID](w, r, "network")
	if !ok {
		return
	}
	var body struct {
		ConfirmAutobrr  history.AutobrrRevision `json:"confirmAutobrr"`
		Name            string                  `json:"name"`
		Address         string                  `json:"address"`
		TLS             bool                    `json:"tls"`
		Pins            []string                `json:"pins"`
		PinBase         []string                `json:"pinBase"`
		Trust           string                  `json:"trust"`
		Nick            string                  `json:"nick"`
		Account         string                  `json:"account"`
		AccountPassword *string                 `json:"accountPassword"`
		ServerPassword  *string                 `json:"serverPassword"`
		OnConnect       *bouncer.ConnectEdit    `json:"onConnect"`
		InviteCommands  jsontext.Value          `json:"inviteCommands"`
		InviteBase      []string                `json:"inviteBase"`
		InviteRevision  string                  `json:"inviteRevision"`
		Invites         []bouncer.InviteEdit    `json:"invites"`
		InviteSecrets   map[string]*string      `json:"inviteSecrets"`
		Website         string                  `json:"website"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.InviteCommands != nil {
		respondError(w, http.StatusBadRequest, "Please update your client and reopen Edit network. No changes were saved.")
		return
	}
	status, err := s.chat.EditNetwork(r.Context(), id, bouncer.NetworkEdit{
		ConfirmAutobrr:  body.ConfirmAutobrr,
		Pins:            body.Pins,
		PinBase:         body.PinBase,
		Trust:           body.Trust,
		Name:            body.Name,
		Address:         body.Address,
		TLS:             body.TLS,
		Nick:            body.Nick,
		Account:         body.Account,
		AccountPassword: body.AccountPassword,
		ServerPassword:  body.ServerPassword,
		OnConnect:       body.OnConnect,
		InviteBase:      body.InviteBase,
		InviteRevision:  body.InviteRevision,
		Invites:         body.Invites,
		InviteSecrets:   body.InviteSecrets,
		Website:         body.Website,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, status)
}

func (s *Server) signInOperator(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.NetworkID](w, r, "network")
	if !ok {
		return
	}
	var body struct {
		Connection string `json:"connection"`
		Name       string `json:"name"`
		Password   string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.chat.SignInOperator(r.Context(), id, body.Connection, body.Name, body.Password); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setConnected(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.NetworkID](w, r, "network")
	if !ok {
		return
	}
	var body struct {
		Connected bool `json:"connected"`
	}
	if !decode(w, r, &body) {
		return
	}
	status, err := s.chat.SetConnected(r.Context(), id, body.Connected)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, status)
}

func (s *Server) removeNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.NetworkID](w, r, "network")
	if !ok {
		return
	}
	if err := s.chat.RemoveNetwork(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deletionSize(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	messages, err := s.chat.DeletionSize(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, struct {
		Messages int64 `json:"messages"`
	}{messages})
}

func (s *Server) deleteConversation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	if err := s.chat.DeleteConversation(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type sojuLogin struct {
	Address  string `json:"address"`
	TLS      bool   `json:"tls"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (l sojuLogin) login() bouncer.SojuLogin {
	return bouncer.SojuLogin{Address: l.Address, TLS: l.TLS, Username: l.Username, Password: l.Password}
}

func (s *Server) bringOldMessages(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Network domain.NetworkID `json:"network"`
	}
	if !decode(w, r, &body) {
		return
	}
	job, err := s.chat.BringOldMessages(r.Context(), body.Network)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusAccepted, job)
}

func (s *Server) sojuNetworks(w http.ResponseWriter, r *http.Request) {
	var body sojuLogin
	if !decode(w, r, &body) {
		return
	}
	networks, err := s.chat.SojuNetworks(r.Context(), body.login())
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"networks": networks})
}

func (s *Server) importSoju(w http.ResponseWriter, r *http.Request) {
	var body struct {
		sojuLogin
		Names   []string `json:"names"`
		History bool     `json:"history"`
	}
	if !decode(w, r, &body) {
		return
	}
	imported, err := s.chat.ImportSoju(r.Context(), body.login(), body.Names, body.History)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusCreated, map[string]any{"networks": imported})
}

func (s *Server) reviewSoju(w http.ResponseWriter, r *http.Request) {
	var body struct {
		sojuLogin
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	review, err := s.chat.ReviewSoju(r.Context(), body.login(), body.ID, body.Name)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, struct {
		bouncer.SojuReview
		Templates []string `json:"templates,omitzero"`
	}{review, presets.InviteTemplates(review.Name, review.Address)})
}

func (s *Server) moveSoju(w http.ResponseWriter, r *http.Request) {
	var body bouncer.DirectRequest
	if !decode(w, r, &body) {
		return
	}
	if unfilled(w, body.InviteCommands) {
		return
	}
	status, err := s.chat.MoveSoju(r.Context(), body)
	if pin, ok := errors.AsType[domain.UntrustedCertificateError](err); ok {
		respond(w, http.StatusBadRequest, map[string]string{"error": pin.Error(), "untrusted": string(pin)})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, status)
}

func unfilled(w http.ResponseWriter, inviteCommands []string) bool {
	if !slices.ContainsFunc(inviteCommands, func(command string) bool { return len(presets.Placeholders(command)) != 0 }) {
		return false
	}
	respondError(w, http.StatusBadRequest, "replace the placeholders in the invite command")
	return true
}

func (s *Server) planMove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Network domain.NetworkID `json:"network"`
	}
	if !decode(w, r, &body) {
		return
	}
	plan, err := s.chat.PlanMove(r.Context(), body.Network)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, struct {
		bouncer.MovePlan
		Templates []string `json:"templates,omitzero"`
	}{plan, presets.InviteTemplates(plan.Name, plan.Address)})
}

func (s *Server) previewSoju(w http.ResponseWriter, r *http.Request) {
	var body sojuLogin
	if !decode(w, r, &body) {
		return
	}
	offers, err := s.chat.PreviewSoju(r.Context(), body.login())
	if err != nil {
		s.fail(w, err)
		return
	}
	type offer struct {
		bouncer.SojuOffer
		Templates []string `json:"templates,omitzero"`
	}
	networks := make([]offer, 0, len(offers))
	for _, found := range offers {
		networks = append(networks, offer{found, presets.InviteTemplates(found.Name, found.Address)})
	}
	respond(w, http.StatusOK, map[string]any{"networks": networks})
}

func (s *Server) setUpSoju(w http.ResponseWriter, r *http.Request) {
	var body struct {
		sojuLogin
		Networks []bouncer.SojuChoice `json:"networks"`
	}
	if !decode(w, r, &body) {
		return
	}
	for _, choice := range body.Networks {
		if unfilled(w, choice.InviteCommands) {
			return
		}
	}
	moves, err := s.chat.MoveFromSoju(r.Context(), body.login(), body.Networks)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusAccepted, map[string]any{"moves": moves})
}

func (s *Server) startMove(w http.ResponseWriter, r *http.Request) {
	var body bouncer.MoveRequest
	if !decode(w, r, &body) || unfilled(w, body.InviteCommands) {
		return
	}
	move, err := s.chat.StartMove(r.Context(), body)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusAccepted, move)
}

func compress(level int, types ...string) func(http.Handler) http.Handler {
	wrap, err := gzhttp.NewWrapper(gzhttp.CompressionLevel(level), gzhttp.ContentTypes(types), gzhttp.EnableZstd(false))
	if err != nil {
		panic(err)
	}
	return func(next http.Handler) http.Handler { return wrap(next) }
}

func (s *Server) serveWeb(w http.ResponseWriter, r *http.Request) {
	if s.public.files != nil {
		files, nested := strings.CutPrefix(s.public.filePath(), s.base.Path())
		if nested && (r.URL.Path == "/"+files || strings.HasPrefix(r.URL.Path, "/"+files+"/")) {
			http.NotFound(w, r)
			return
		}
	}
	if r.URL.Path == "/uploads" || strings.HasPrefix(r.URL.Path, "/uploads/") {
		s.missingUpload(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		respondError(w, http.StatusNotFound, "no such endpoint")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	} else if !fs.ValidPath(name) {
		respondError(w, http.StatusBadRequest, "invalid URL path")
		return
	} else if info, err := fs.Stat(s.web, name); err != nil || info.IsDir() {
		if path.Ext(name) != "" {
			respondError(w, http.StatusNotFound, "no such file")
			return
		}
		http.Redirect(w, r, s.base.Path(), http.StatusFound)
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFileFS(w, r, s.web, name) //nolint:gosec // G703: fs.Stat above already refused any path that leaves the embedded folder
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if warning, ok := errors.AsType[*history.AutobrrRevocationError](err); ok {
		respond(w, http.StatusConflict, map[string]string{
			"code": "autobrr_revoke", "network": warning.Network, "revision": string(warning.Revision), "error": warning.Error(),
		})
		return
	}
	if errors.Is(err, bouncer.ErrMoving) {
		respond(w, http.StatusServiceUnavailable, map[string]string{"code": "moving", "error": publicMessage(err)})
		return
	}
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, history.ErrCleanup), errors.Is(err, history.ErrLogging), errors.Is(err, history.ErrRetention), errors.Is(err, bouncer.ErrInvalid),
		errors.Is(err, bouncer.ErrNotSendable), errors.Is(err, presets.ErrInvalid), errors.Is(err, push.ErrInvalid),
		errors.Is(err, auth.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, auth.ErrRefused):
		status = http.StatusUnauthorized
	case errors.Is(err, auth.ErrWrongPassword):
		status = http.StatusForbidden
	case errors.Is(err, history.ErrStaleAutobrr), errors.Is(err, history.ErrStaleCleanup), errors.Is(err, history.ErrStaleLogging), errors.Is(err, history.ErrStaleRetention), errors.Is(err, auth.ErrSetUp), errors.Is(err, moderation.ErrRefused), errors.Is(err, bouncer.ErrRefused), errors.Is(err, bouncer.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, auth.ErrNoAccount):
		status = http.StatusPreconditionRequired
	case errors.Is(err, bouncer.ErrOperatorTLS):
		status = http.StatusPreconditionFailed
	case errors.Is(err, auth.ErrThrottled), errors.Is(err, auth.ErrBusy), errors.Is(err, bouncer.ErrOperatorPending):
		status = http.StatusTooManyRequests
	case errors.Is(err, history.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, bouncer.ErrOffline), errors.Is(err, bouncer.ErrStopped):
		status = http.StatusServiceUnavailable
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		status = http.StatusGatewayTimeout
	}
	if status == http.StatusInternalServerError {
		s.log.Error().Err(err).Msg("request failed")
		respondError(w, status, "internal error")
		return
	}
	respondError(w, status, publicMessage(err))
}

var explained = []error{history.ErrCleanup, history.ErrStaleCleanup, history.ErrLogging, history.ErrStaleLogging, history.ErrRetention, history.ErrStaleRetention, previews.ErrRefused, previews.ErrNothing, bouncer.ErrConflict, bouncer.ErrInvalid, bouncer.ErrNotSendable, bouncer.ErrRefused, presets.ErrInvalid, push.ErrInvalid, auth.ErrInvalid, moderation.ErrRefused}

func publicMessage(err error) string {
	message := err.Error()
	for _, sentinel := range explained {
		if detail, found := strings.CutPrefix(message, sentinel.Error()+": "); found && errors.Is(err, sentinel) {
			return detail
		}
	}
	for _, prefix := range []string{"bouncer: ", "presets: ", "history: ", "auth: "} {
		message = strings.ReplaceAll(message, prefix, "")
	}
	return message
}

func (s *Server) pushKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, struct {
		PublicKey  string `json:"publicKey"`
		Session    string `json:"session"`
		RecordSize int    `json:"recordSize"`
	}{s.notifier.PublicKey(), push.SessionTag(sessionOf(r.Context()).SessionID), push.RecordSize})
}

func (s *Server) pushRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if !decode(w, r, &body) {
		return
	}
	device := domain.PushDevice{SessionID: sessionOf(r.Context()).SessionID, Endpoint: body.Endpoint, P256dh: body.Keys.P256dh, Auth: body.Keys.Auth}
	// A previous sign-in may have ended while its registration body was in flight.
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	if _, err := s.accounts.CheckSession(r.Context(), device.SessionID); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.notifier.Register(r.Context(), device); err != nil {
		if errors.Is(err, push.ErrSession) {
			err = auth.ErrRefused
		}
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reportActivity(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Connection string `json:"connection"`
		Active     bool   `json:"active"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.notifier.ReportActivity(body.Connection, sessionOf(r.Context()).SessionID, body.Active); err != nil {
		respondError(w, http.StatusNotFound, "this connection has closed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pushForget(w http.ResponseWriter, r *http.Request) {
	if err := s.notifier.Forget(r.Context(), r.URL.Query().Get("endpoint"), sessionOf(r.Context()).SessionID); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, value, wire)
}

func respondError(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]string{"error": message})
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, maxBodyBytes), into); err != nil {
		respondError(w, http.StatusBadRequest, "the request body is not valid JSON")
		return false
	}
	return true
}

func pathID[T ~int64](w http.ResponseWriter, r *http.Request, name string) (T, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil || id <= 0 {
		respondError(w, http.StatusBadRequest, "bad "+name+" id")
		return 0, false
	}
	return T(id), true
}

func queryID[T ~int64](raw string) T {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return T(id)
}
