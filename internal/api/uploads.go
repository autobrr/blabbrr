package api

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/tenant"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

const (
	uploadPolicy = "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox"
	megabyte     = 1 << 20
	uploadIdle   = time.Minute
	uploadRate   = 32_000
)

type localHosting struct {
	Status        string `json:"status"`
	ReadBase      string `json:"readBase,omitempty"`
	Configuration string `json:"configuration,omitempty"`
	Limit         int64  `json:"limit"`
}

func (s *Server) uploadDestination() localHosting {
	base := cmp.Or(s.public.readBase(), "chat")
	revision := sha256.Sum256([]byte(s.base.Path() + "\x00" + baseAddress(s.public.chat) + "\x00" + base))
	return localHosting{ReadBase: base, Configuration: hex.EncodeToString(revision[:])}
}

func (s *Server) acceptsUpload(query url.Values) bool {
	if !query.Has("readBase") && !query.Has("configuration") {
		return true
	}
	current := s.uploadDestination()
	return slices.Equal(query["readBase"], []string{current.ReadBase}) &&
		slices.Equal(query["configuration"], []string{current.Configuration})
}

func (s *Server) hosting() localHosting {
	if s.uploads == nil {
		return localHosting{Status: "unavailable"}
	}
	if s.uploads.Limit() == 0 {
		return localHosting{Status: "disabled"}
	}
	hosting := s.uploadDestination()
	if s.disk != nil {
		switch state := s.disk.UploadState(); state {
		case "unavailable", "full":
			hosting.Status = state
			return hosting
		}
	}
	hosting.Status = "enabled"
	hosting.Limit = s.uploads.Limit()
	return hosting
}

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

type uploadBody struct {
	io.Reader
	controller    *http.ResponseController
	end, deadline time.Time
}

func (body *uploadBody) Read(p []byte) (int, error) {
	if time.Until(body.deadline) < uploadIdle/2 && body.deadline.Before(body.end) {
		body.deadline = time.Now().Add(uploadIdle)
		if body.deadline.After(body.end) {
			body.deadline = body.end
		}
		if err := body.controller.SetReadDeadline(body.deadline); err != nil {
			if !errors.Is(err, http.ErrNotSupported) {
				return 0, err
			}
			body.deadline = body.end
		}
	}
	return body.Reader.Read(p)
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	if s.uploads == nil {
		respondError(w, http.StatusServiceUnavailable, "file sharing is unavailable")
		return
	}
	query, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil || !s.acceptsUpload(query) {
		respond(w, http.StatusConflict, map[string]string{"code": "destination_changed", "error": "the upload destination changed"})
		return
	}
	limit := s.uploads.Limit()
	tooLarge := "the file is larger than the " + sizeText(limit) + " this server takes"
	if limit > 0 && r.ContentLength > limit {
		respondError(w, http.StatusRequestEntityTooLarge, tooLarge)
		return
	}
	var saved uploads.Saved
	var err error
	var body io.Reader = r.Body
	var track func(*os.File)
	if s.disk != nil && limit > 0 {
		bytes := r.ContentLength
		if bytes == 0 {
			respondError(w, http.StatusBadRequest, "the file is empty")
			return
		}
		if bytes < 0 {
			bytes = limit
		}
		reservation, reserveErr := s.disk.Reserve(bytes)
		if errors.Is(reserveErr, capacity.ErrSpace) {
			respondError(w, http.StatusInsufficientStorage, "the server has no room for this upload")
			return
		}
		if reserveErr != nil {
			respondError(w, http.StatusServiceUnavailable, "uploads are paused while the server checks storage")
			return
		}
		defer func() { reservation.Finish(saved.Size) }()
		track = reservation.Track
		controller := http.NewResponseController(w)
		defer func() { _ = controller.SetReadDeadline(time.Time{}) }()
		timeout := max(10*time.Minute, time.Duration((bytes+uploadRate-1)/uploadRate)*time.Second)
		body = &uploadBody{Reader: http.MaxBytesReader(w, r.Body, bytes), controller: controller, end: time.Now().Add(timeout)}
	}
	saved, err = s.uploads.Save(query.Get("name"), body, track)
	_, overLimit := errors.AsType[*http.MaxBytesError](err)
	switch {
	case errors.Is(err, uploads.ErrOff):
		respondError(w, http.StatusForbidden, "uploads are turned off on this server")
	case errors.Is(err, uploads.ErrTooLarge) || overLimit:
		respondError(w, http.StatusRequestEntityTooLarge, tooLarge)
	case errors.Is(err, os.ErrDeadlineExceeded):
		_ = r.Body.Close()
		respondError(w, http.StatusRequestTimeout, "the upload timed out")
	case errors.Is(err, uploads.ErrEmpty):
		respondError(w, http.StatusBadRequest, "the file is empty")
	case err != nil && r.Context().Err() != nil:
	case err != nil:
		s.log.Error().Err(err).Msg("saving an upload failed")
		respondError(w, http.StatusInternalServerError, "internal error")
	default:
		link := s.public.readBase() + "uploads/" + saved.Token + "/" + url.PathEscape(saved.Name)
		respond(w, http.StatusCreated, uploadReply{URL: link, Name: saved.Name, Size: saved.Size})
	}
}

// errUploadsUnavailable reports a link that no tenant holds while some
// tenant's uploads folder could not open.
var errUploadsUnavailable = errors.New("file sharing is unavailable")

// openUpload finds a public file among the users' uploads. Tokens are random,
// so a link names one file of one user. A tenant whose folder cannot be read
// does not hide a file that another tenant holds.
func (s *Server) openUpload(token, name string) (uploads.File, error) {
	var file uploads.File
	var found, unavailable bool
	var failure error
	s.tenants.Each(func(runtime *tenant.Runtime) bool {
		if runtime.Uploads == nil {
			unavailable = true
			return true
		}
		opened, err := runtime.Uploads.Open(token, name)
		switch {
		case err == nil:
			file, found = opened, true
			return false
		case !errors.Is(err, uploads.ErrNotFound) && !errors.Is(err, uploads.ErrOff):
			failure = errors.Join(failure, err)
		}
		return true
	})
	switch {
	case found:
		return file, nil
	case failure != nil:
		return file, failure
	case unavailable:
		return file, errUploadsUnavailable
	}
	return file, uploads.ErrNotFound
}

func (s *Server) uploaded(w http.ResponseWriter, r *http.Request) {
	name, _ := url.PathUnescape(chi.URLParam(r, "name"))
	file, err := s.openUpload(chi.URLParam(r, "token"), name)
	if errors.Is(err, errUploadsUnavailable) {
		respondError(w, http.StatusServiceUnavailable, "file sharing is unavailable")
		return
	}
	if err != nil {
		if !errors.Is(err, uploads.ErrNotFound) {
			s.log.Error().Err(err).Msg("reading an upload failed")
			respondError(w, http.StatusInternalServerError, "internal error")
			return
		}
		s.missingUpload(w, r)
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

func (s *Server) missingUpload(w http.ResponseWriter, r *http.Request) {
	if s.public.files != nil {
		http.NotFound(w, r)
		return
	}
	respondError(w, http.StatusNotFound, "no such file")
}
