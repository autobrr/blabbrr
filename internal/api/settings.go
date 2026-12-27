package api

import (
	"net/http"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type mentionHit struct {
	Message domain.Message `json:"message"`
	Before  string         `json:"before"`
	Match   string         `json:"match"`
	After   string         `json:"after"`
}

type mentionPreview struct {
	Scanned int          `json:"scanned"`
	Count   int          `json:"count"`
	Hits    []mentionHit `json:"hits"`
}

func (s *Server) mentionWords(w http.ResponseWriter, r *http.Request) {
	words, err := s.chat.MentionWords(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, map[string][]string{"words": words})
}

func (s *Server) setMentionWords(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Words []string `json:"words"`
	}
	if !decode(w, r, &body) {
		return
	}
	words, err := s.chat.SetMentionWords(r.Context(), body.Words)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, map[string][]string{"words": words})
}

func (s *Server) previewMentions(w http.ResponseWriter, r *http.Request) {
	preview, err := s.chat.PreviewMentions(r.Context(), r.URL.Query()["word"])
	if err != nil {
		s.fail(w, err)
		return
	}
	hits := make([]mentionHit, len(preview.Hits))
	for index, hit := range preview.Hits {
		hits[index] = mentionHit{Message: hit.Message, Before: hit.Before, Match: hit.Match, After: hit.After}
	}
	respond(w, http.StatusOK, mentionPreview{Scanned: preview.Scanned, Count: preview.Count, Hits: hits})
}

func (s *Server) preferences(w http.ResponseWriter, r *http.Request) {
	current, err := s.chat.Preferences(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, current)
}

func (s *Server) changePreferences(w http.ResponseWriter, r *http.Request) {
	var change domain.PreferencesChange
	if !decode(w, r, &change) {
		return
	}
	for _, write := range []*domain.AppearanceWrite{change.ShareAppearance, change.ChangeAppearance} {
		if write != nil && (write.UserID == "" || write.UserID != sessionOf(r.Context()).UserID) {
			respondError(w, http.StatusForbidden, "another user is signed in")
			return
		}
	}
	changed, err := s.chat.ChangePreferences(r.Context(), change)
	if err != nil {
		s.fail(w, err)
		return
	}
	respond(w, http.StatusOK, changed)
}
