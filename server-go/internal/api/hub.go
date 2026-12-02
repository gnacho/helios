package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/hub"
)

// Hub endpoints. A Helios install without registered installations simply has
// an empty registry: there is no separate mode and no extra process.

type hubSiteInput struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Token     string `json:"token"`
	Color     string `json:"color"`
	SortOrder int    `json:"sort_order"`
	Enabled   *bool  `json:"enabled"`
}

// hubCard is the JSON shape of one board row. It never carries the token.
type hubCard struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	URL       string                `json:"url"`
	Color     string                `json:"color"`
	State     string                `json:"state"`
	Error     string                `json:"error,omitempty"`
	FetchedAt string                `json:"fetched_at,omitempty"`
	Version   string                `json:"version,omitempty"`
	Today     *hub.Day              `json:"today"`
	Live      *hub.Live             `json:"live"`
	Windows   map[string]hub.Window `json:"windows"`
}

func (s *Server) handleHubSites(w http.ResponseWriter, r *http.Request) {
	if s.Hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub no disponible"})
		return
	}
	if _, _, isAdmin := s.currentUser(r); !isAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "solo administradores"})
		return
	}
	sites, err := s.Hub.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "no se pudo leer el registro"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": sites})
}

func (s *Server) handleHubSiteCreate(w http.ResponseWriter, r *http.Request) {
	if !s.hubAdmin(w, r) {
		return
	}
	var in hubSiteInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON no válido"})
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	site, err := s.Hub.Create(hub.SaveInput{
		Name: in.Name, URL: in.URL, Token: in.Token, Color: in.Color,
		SortOrder: in.SortOrder, Enabled: enabled,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	username, userID, _ := s.currentUser(r)
	_ = s.DB.Audit(username, userID, "hub.site.create", map[string]string{"id": site.ID, "url": site.URL})
	writeJSON(w, http.StatusCreated, site)
}

func (s *Server) handleHubSiteUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.hubAdmin(w, r) {
		return
	}
	var in hubSiteInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON no válido"})
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	site, err := s.Hub.Update(chi.URLParam(r, "id"), hub.SaveInput{
		Name: in.Name, URL: in.URL, Token: in.Token, Color: in.Color,
		SortOrder: in.SortOrder, Enabled: enabled,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	username, userID, _ := s.currentUser(r)
	_ = s.DB.Audit(username, userID, "hub.site.update", map[string]string{"id": site.ID})
	writeJSON(w, http.StatusOK, site)
}

func (s *Server) handleHubSiteDelete(w http.ResponseWriter, r *http.Request) {
	if !s.hubAdmin(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.Hub.Delete(id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "no se pudo borrar"})
		return
	}
	username, userID, _ := s.currentUser(r)
	_ = s.DB.Audit(username, userID, "hub.site.delete", map[string]string{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

// handleHubTest checks one installation before saving it. The token may come in
// the body (form that has not saved yet) or be reused from the stored one (edit
// form that does not resend secrets).
func (s *Server) handleHubTest(w http.ResponseWriter, r *http.Request) {
	if !s.hubAdmin(w, r) {
		return
	}
	var in struct {
		URL   string `json:"url"`
		Token string `json:"token"`
		ID    string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON no válido"})
		return
	}
	url := strings.TrimSpace(in.URL)
	token := in.Token
	if in.ID != "" && (url == "" || token == "") {
		storedURL, storedToken, err := s.Hub.Credentials(in.ID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if url == "" {
			url = storedURL
		}
		if token == "" {
			token = storedToken
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	sum, err := hub.Fetch(ctx, nil, url, token)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"name":     sum.Site.Name,
		"version":  sum.Site.Version,
		"contract": sum.Contract,
	})
}

// handleHubSummary returns one card per enabled installation. It is readable by
// any signed-in user: the board is the point of the hub.
func (s *Server) handleHubSummary(w http.ResponseWriter, r *http.Request) {
	if s.Hub == nil || s.Board == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub no disponible"})
		return
	}
	targets, err := s.Hub.Targets()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	cards := s.Board.Snapshot(r.Context(), targets)
	out := make([]hubCard, 0, len(cards))
	for _, c := range cards {
		card := hubCard{
			ID: c.Target.ID, Name: c.Target.Name, URL: c.Target.URL, Color: c.Target.Color,
			State: c.State, Error: c.Err,
		}
		if !c.FetchedAt.IsZero() {
			card.FetchedAt = c.FetchedAt.Format(time.RFC3339)
		}
		if c.Summary != nil {
			card.Version = c.Summary.Site.Version
			card.Today = c.Summary.Today
			card.Live = c.Summary.Live
			card.Windows = c.Summary.Windows
			if card.Name == "" {
				card.Name = c.Summary.Site.Name
			}
		}
		out = append(out, card)
	}
	writeJSON(w, http.StatusOK, map[string]any{"contract": hub.Contract, "cards": out})
}

func (s *Server) hubAdmin(w http.ResponseWriter, r *http.Request) bool {
	if s.Hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub no disponible"})
		return false
	}
	if _, _, isAdmin := s.currentUser(r); !isAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "solo administradores"})
		return false
	}
	return true
}
