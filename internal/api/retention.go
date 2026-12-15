package api

import (
	"net/http"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/capacity"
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
	reply := struct {
		history.Storage
		Cleanup   bouncer.CleanupStatus `json:"cleanup"`
		Ingestion bouncer.Ingestion     `json:"ingestion"`
		Capacity  *capacity.Report      `json:"capacity,omitempty"`
		Pressure  string                `json:"pressure,omitempty"`
	}{Storage: current, Ingestion: s.chat.Ingestion(), Cleanup: s.chat.CleanupStatus()}
	if s.disk != nil {
		report, err := s.disk.Report()
		if err != nil {
			s.log.Warn().Err(err).Msg("could not check free storage")
			reply.Pressure = "unknown"
		} else {
			reply.Capacity = &report
			reply.Pressure = report.State()
		}
	}
	if s.uploads == nil {
		reply.Pressure = "unavailable"
	}
	respond(w, http.StatusOK, reply)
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

func (s *Server) saveLogging(w http.ResponseWriter, r *http.Request) {
	var body history.LoggingChange
	if !decode(w, r, &body) {
		return
	}
	if err := s.chat.SetLogging(r.Context(), body); err != nil {
		s.fail(w, err)
		return
	}
	s.storage(w, r)
}
func (s *Server) previewCleanup(w http.ResponseWriter, r *http.Request) {
	var body history.CleanupRequest
	if !decode(w, r, &body) {
		return
	}
	review, err := s.chat.PreviewCleanup(r.Context(), body)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, review)
}

func (s *Server) cleanupStatus(w http.ResponseWriter, _ *http.Request) {
	respond(w, http.StatusOK, s.chat.CleanupStatus())
}

func (s *Server) confirmCleanup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirmation string `json:"confirmation"`
		Stop         string `json:"stop"`
	}
	if !decode(w, r, &body) {
		return
	}
	var status bouncer.CleanupStatus
	var err error
	switch {
	case body.Confirmation != "" && body.Stop == "":
		status, err = s.chat.ConfirmCleanup(r.Context(), body.Confirmation)
	case body.Stop != "" && body.Confirmation == "":
		status, err = s.chat.StopCleanup(body.Stop)
	default:
		err = history.ErrCleanup
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, status)
}
