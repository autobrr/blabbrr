package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/previews"
)

func (s *Server) choosePreviews(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	var body struct {
		Previews domain.PreviewChoice `json:"previews"`
	}
	if !decode(w, r, &body) {
		return
	}
	changed, err := s.chat.ChoosePreviews(r.Context(), buffer, body.Previews)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, changed)
}

func (s *Server) linkPreview(w http.ResponseWriter, r *http.Request) {
	buffer, ok := pathID[domain.BufferID](w, r, "buffer")
	if !ok {
		return
	}
	found, err := s.chat.LinkPreview(r.Context(), buffer, r.URL.Query().Get("link"))
	switch {
	case err == nil:
		// Several accounts can share a browser, so every preview goes
		// through the signed-in user's preview settings.
		w.Header().Set("Cache-Control", "no-store")
		respond(w, http.StatusOK, found)
	case errors.Is(err, previews.ErrRefused):
		respondError(w, http.StatusForbidden, publicMessage(err))
	case errors.Is(err, previews.ErrNothing):
		respondError(w, http.StatusNotFound, publicMessage(err))
	case errors.Is(err, history.ErrNotFound), errors.Is(err, bouncer.ErrStopped), errors.Is(err, context.Canceled):
		s.fail(w, err)
	default:
		s.log.Debug().Err(err).Msg("a link preview failed")
		respondError(w, http.StatusBadGateway, "the site did not answer")
	}
}

func (s *Server) previewPicture(w http.ResponseWriter, r *http.Request) {
	picture, err := s.chat.PreviewPicture(r.Context(), chi.URLParam(r, "token"))
	if errors.Is(err, previews.ErrNoPicture) {
		respondError(w, http.StatusNotFound, "no such picture")
		return
	}
	if err != nil {
		s.log.Debug().Err(err).Msg("a preview picture failed")
		respondError(w, http.StatusBadGateway, "the site did not answer")
		return
	}
	header := w.Header()
	header.Set("Content-Type", picture.Type)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	header.Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(picture.Data)
}
