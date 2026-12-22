package api

import (
	"net/http"
	"regexp"

	"github.com/s0up4200/blabbrr/internal/auth"
)

const (
	clientHeader     = "Blabbrr-Client"
	longestClient    = 80
	number           = `(0|[1-9]\d*)`
	prereleasePart   = `(0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*)`
	buildPart        = `[0-9A-Za-z-]+`
	semanticVersion  = number + `\.` + number + `\.` + number + `(-` + prereleasePart + `(\.` + prereleasePart + `)*)?(\+` + buildPart + `(\.` + buildPart + `)*)?`
	nativeClientName = `[a-z]{1,16}`
)

var nativeClient = regexp.MustCompile(`^` + nativeClientName + `/(dev|` + semanticVersion + `)$`)

func (s *Server) recordClient(r *http.Request, session auth.Session) {
	client := r.Header.Get(clientHeader)
	if len(client) > longestClient || !nativeClient.MatchString(client) {
		return
	}
	if err := s.accounts.RecordClient(r.Context(), session, client); err != nil && r.Context().Err() == nil {
		s.log.Warn().Err(err).Msg("saving the client version failed")
	}
}

func (s *Server) versions(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, struct {
		Version              string   `json:"version"`
		MinimumClientVersion string   `json:"minimumClientVersion"`
		Features             []string `json:"features"`
	}{s.version, s.compat.MinimumClient, s.compat.Features})
}
