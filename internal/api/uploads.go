package api

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/s0up4200/blabbrr/internal/uploads"
)

const (
	uploadPolicy = "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox"
	megabyte     = 1 << 20
)

type uploadReply struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func sizeText(size int64) string {
	if size >= megabyte {
		return strconv.FormatInt(size/megabyte, 10) + " MB"
	}
	return strconv.FormatInt(size, 10) + " bytes"
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	limit := s.uploads.Limit()
	tooLarge := "the file is larger than the " + sizeText(limit) + " this server takes"
	if limit > 0 && r.ContentLength > limit {
		respondError(w, http.StatusRequestEntityTooLarge, tooLarge)
		return
	}
	saved, err := s.uploads.Save(r.URL.Query().Get("name"), r.Body)
	switch {
	case errors.Is(err, uploads.ErrOff):
		respondError(w, http.StatusForbidden, "uploads are turned off on this server")
	case errors.Is(err, uploads.ErrTooLarge):
		respondError(w, http.StatusRequestEntityTooLarge, tooLarge)
	case errors.Is(err, uploads.ErrEmpty):
		respondError(w, http.StatusBadRequest, "the file is empty")
	case err != nil && r.Context().Err() != nil:
	case err != nil:
		s.log.Error().Err(err).Msg("saving an upload failed")
		respondError(w, http.StatusInternalServerError, "internal error")
	default:
		link := s.public.link("uploads/" + saved.Token + "/" + url.PathEscape(saved.Name))
		respond(w, http.StatusCreated, uploadReply{URL: link, Name: saved.Name, Size: saved.Size})
	}
}

func (s *Server) uploaded(w http.ResponseWriter, r *http.Request) {
	name, _ := url.PathUnescape(chi.URLParam(r, "name"))
	file, err := s.uploads.Open(chi.URLParam(r, "token"), name)
	if err != nil {
		if !errors.Is(err, uploads.ErrNotFound) {
			s.log.Error().Err(err).Msg("reading an upload failed")
			respondError(w, http.StatusInternalServerError, "internal error")
			return
		}
		respondError(w, http.StatusNotFound, "no such file")
		return
	}
	defer file.Close()
	disposition := "attachment"
	if file.Inline {
		disposition = "inline"
	}
	header := w.Header()
	header.Set("Content-Type", file.Type)
	header.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": file.Name}))
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", uploadPolicy)
	header.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", file.Modified, file)
}
