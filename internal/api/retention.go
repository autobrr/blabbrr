package api

import (
	"net/http"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/presets"
)

func (s *Server) storage(w http.ResponseWriter, r *http.Request) {
	current, err := s.history.Storage(r.Context(), presets.AnnounceSource)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, struct {
		history.Storage
		Ingestion bouncer.Ingestion `json:"ingestion"`
	}{current, s.chat.Ingestion()})
}

func (s *Server) previewRetention(w http.ResponseWriter, r *http.Request) {
	var body history.RetentionChange
	if !decode(w, r, &body) {
		return
	}
	impact, err := s.chat.PreviewRetention(r.Context(), body)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, impact)
}

func (s *Server) confirmRetention(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirmation string `json:"confirmation"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.chat.ConfirmRetention(r.Context(), body.Confirmation); err != nil {
		s.fail(w, err)
		return
	}
	s.storage(w, r)
}

func (s *Server) channelType(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var body struct {
		Type string `json:"type"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.chat.SetChannelType(r.Context(), buffer, body.Type); err != nil {
		s.fail(w, err)
		return
	}
	s.storage(w, r)
}
