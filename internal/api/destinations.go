package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

type destination struct {
	Version    history.UploadVersion `json:"version"`
	Name       string                `json:"name"`
	Service    string                `json:"service"`
	UploadBase string                `json:"uploadBase"`
	ReadBase   string                `json:"readBase"`
	Credential domain.SecretState    `json:"credential"`
	Allowed    bool                  `json:"allowed"`
}

type destinationList struct {
	Default      string        `json:"default"`
	Services     []string      `json:"services"`
	Destinations []destination `json:"destinations"`
}

func describeDestination(d history.UploadDestination) destination {
	return destination{d.Version, d.Name, d.Endpoint.Service, d.Endpoint.UploadBase, d.Endpoint.ReadBase, d.Credential, d.Allowed}
}

func (s *Server) collection(list history.UploadCollection) destinationList {
	result := destinationList{Default: list.Default, Services: s.destinations.Services()}
	for _, d := range list.Destinations {
		result.Destinations = append(result.Destinations, describeDestination(d))
	}
	return result
}

func destinationError(w http.ResponseWriter, err error) {
	if errors.Is(err, history.ErrUploadRefused) {
		respondError(w, http.StatusConflict, "the upload destination changed or is unavailable")
		return
	}
	respondError(w, http.StatusInternalServerError, "could not access upload destinations")
}

func (s *Server) listDestinations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	list, err := s.destinations.List(r.Context(), sessionOf(r.Context()).SessionID)
	if err != nil {
		destinationError(w, err)
		return
	}
	respond(w, http.StatusOK, s.collection(list))
}

func uploadBase(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !validBaseURL(u, raw) {
		return ""
	}
	return baseAddress(u)
}

func (s *Server) saveDestination(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Version    history.UploadVersion `json:"version"`
		Name       *string               `json:"name"`
		Service    string                `json:"service"`
		UploadBase string                `json:"uploadBase"`
		ReadBase   string                `json:"readBase"`
		Key        *string               `json:"apiKey"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	endpoint := history.UploadEndpoint{Service: in.Service, UploadBase: uploadBase(in.UploadBase), ReadBase: uploadBase(in.ReadBase)}
	if strings.TrimSpace(in.ReadBase) == "" {
		endpoint.ReadBase = endpoint.DefaultReadBase()
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len([]rune(name)) > 80 || strings.ContainsFunc(name, unicode.IsControl) {
			respondError(w, http.StatusBadRequest, "enter a name of up to 80 characters")
			return
		}
		in.Name = &name
	}
	if endpoint.UploadBase == "" || endpoint.ReadBase == "" || (in.Key != nil && strings.ContainsFunc(*in.Key, func(c rune) bool { return c < 33 || c > 126 })) {
		respondError(w, http.StatusBadRequest, "check the name, HTTPS addresses and API key")
		return
	}
	ctx := r.Context()
	session := sessionOf(ctx).SessionID
	var saved history.UploadDestination
	var err error
	if r.Method == http.MethodPost {
		if in.Name == nil || in.Key == nil || *in.Key == "" {
			respondError(w, http.StatusBadRequest, "enter a name and upload key")
			return
		}
		saved, err = s.destinations.Add(ctx, session, *in.Name, endpoint, *in.Key)
	} else {
		if in.Version.ID != chi.URLParam(r, "destination") {
			destinationError(w, history.ErrUploadRefused)
			return
		}
		saved, err = s.destinations.Edit(ctx, session, in.Version, history.UploadEdit{KeepService: true, Name: in.Name, Endpoint: &endpoint, APIKey: in.Key})
	}
	if err != nil {
		destinationError(w, err)
		return
	}
	respond(w, http.StatusOK, describeDestination(saved))
}

func (s *Server) removeDestination(w http.ResponseWriter, r *http.Request) {
	var v history.UploadVersion
	if !decodeJSON(w, r, &v) {
		return
	}
	if v.ID != chi.URLParam(r, "destination") {
		destinationError(w, history.ErrUploadRefused)
		return
	}
	if err := s.destinations.Remove(r.Context(), sessionOf(r.Context()).SessionID, v); err != nil {
		destinationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) grantUpload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Version   history.UploadVersion `json:"version"`
		Size      int64                 `json:"size"`
		MediaType string                `json:"mediaType"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Version.ID != chi.URLParam(r, "destination") {
		destinationError(w, history.ErrUploadRefused)
		return
	}
	grant, err := s.destinations.Grant(r.Context(), sessionOf(r.Context()).SessionID, in.Version, history.PreparedUpload{Size: in.Size, MediaType: in.MediaType})
	if err != nil {
		destinationError(w, err)
		return
	}
	respond(w, http.StatusOK, struct {
		Version    history.UploadVersion `json:"version"`
		UploadBase string                `json:"uploadBase"`
		ReadBase   string                `json:"readBase"`
		Service    string                `json:"service"`
		Key        string                `json:"apiKey,omitempty"`
		Token      string                `json:"token,omitempty"`
	}{in.Version, grant.Endpoint.UploadBase, grant.Endpoint.ReadBase, grant.Endpoint.Service, grant.APIKey, grant.Token})
}

func (s *Server) setUploadDefault(w http.ResponseWriter, r *http.Request) {
	var v history.UploadVersion
	if !decodeJSON(w, r, &v) {
		return
	}
	if v.ID == history.BuiltIn {
		host := s.hosting()
		if host.Status != "enabled" || v.Configuration != host.Configuration || v.Credential != "" {
			destinationError(w, history.ErrUploadRefused)
			return
		}
	}
	if err := s.destinations.SetDefault(r.Context(), sessionOf(r.Context()).SessionID, v); err != nil {
		destinationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
