package api

import (
	"context"
	"encoding/json"
	"errors"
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
	Mode      string `json:"mode"`
}

// hubCard is the JSON shape of one board row. It never carries the token.
type hubCard struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	URL       string                `json:"url"`
	Mode      string                `json:"mode"`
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
		SortOrder: in.SortOrder, Enabled: enabled, Mode: in.Mode,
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
		SortOrder: in.SortOrder, Enabled: enabled, Mode: in.Mode,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if !site.IsPush() && s.Board != nil {
		// Back to pull: what it had pushed is no longer how this site reports.
		s.Board.ForgetPush(site.ID)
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
	if s.Board != nil {
		s.Board.ForgetPush(id)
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
			ID: c.Target.ID, Name: c.Target.Name, URL: c.Target.LinkURL(), Color: c.Target.Color,
			Mode: c.Target.Mode, State: c.State, Error: c.Err,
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

// handlePushIn receives the summary of an installation that cannot be called.
// It authenticates with the per-site push credential alone: there is no
// session and no browser involved, and the body is capped by the global
// request limit.
func (s *Server) handleHubPushIn(w http.ResponseWriter, r *http.Request) {
	if s.Hub == nil || s.Board == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub no disponible"})
		return
	}
	site, err := s.Hub.AuthenticatePush(bearerToken(r))
	if err != nil {
		if errors.Is(err, hub.ErrPushToken) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "credencial de push no válida"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "error interno"})
		return
	}
	var sum hub.Summary
	if err := json.NewDecoder(r.Body).Decode(&sum); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON no válido"})
		return
	}
	if sum.Contract != hub.Contract {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "contrato no compatible", "expected": hub.Contract, "got": sum.Contract,
		})
		return
	}
	s.Board.Accept(site.ID, &sum, time.Now())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "contract": hub.Contract})
}

// handleHubPushToken issues a push credential and returns it once. Asking
// again mints a new one and revokes the previous.
func (s *Server) handleHubPushToken(w http.ResponseWriter, r *http.Request) {
	if !s.hubAdmin(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	token, err := s.Hub.IssuePushToken(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	username, userID, _ := s.currentUser(r)
	_ = s.DB.Audit(username, userID, "hub.site.push_token", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "path": hub.PushPath})
}

// bearerToken extracts the credential of a push request. The push endpoint has
// its own authentication, so it does not go through the session middleware.
func bearerToken(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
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
