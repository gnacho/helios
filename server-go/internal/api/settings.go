package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/alerts"
	"helios-server/internal/extensions"
	"helios-server/internal/install"
	"helios-server/internal/update"
	"helios-server/internal/version"
	"helios-server/internal/web"
)

// handleGetSettings returns everything the installation settings forms need.
// It never exposes a secret: the HA connection state is a boolean, and neither
// the HA address nor any token travels in this payload (the extensions config
// holds only entity ids and names). Reading needs the read scope (or a browser
// session); no admin role is required to read.
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	installName, _ := s.DB.KVGet("installName")
	installLocation, _ := s.DB.KVGet("installLocation")
	installLat, _ := s.DB.KVGet("installLat")
	installLon, _ := s.DB.KVGet("installLon")

	resumen := ""
	if raw, err := s.DB.KVGet(alerts.KVResumenHora); err == nil {
		if h, m, ok := alerts.ParseHoraMin(raw); ok {
			resumen = alerts.FormatHoraMin(h, m)
		}
	}
	if resumen == "" {
		resumen = alerts.ResumenHoraDefecto
	}

	haConnected := false
	if s.HA != nil {
		haConnected = s.HA.IsConnected()
	}

	var topo install.Topology
	if s.Install != nil {
		topo = s.Install.Get()
	}
	var cfg extensions.Config
	if s.ExtStore != nil {
		cfg = s.ExtStore.Get()
	}
	prices := s.prices()

	writeJSON(w, 200, map[string]any{
		"installName":     installName,
		"installLocation": installLocation,
		"installLat":      installLat,
		"installLon":      installLon,
		"priceImport":     prices.PriceImport,
		"priceExport":     prices.PriceExport,
		"co2Factor":       prices.Co2PerKwh,
		"topology":        topo,
		"extensions":      cfg,
		"autoUpdate":      update.AutoEnabled(s.dataDir),
		"resumenHora":     resumen,
		"haConnected":     haConnected,
		"version":         version.Version,
	})
}

// handlePostSettings applies one section of the installation settings. Writing
// needs an admin (here) plus write scope (enforced by the token middleware for
// a Bearer request). A read-only token never reaches this handler: it gets 403
// from the auth middleware. The response mirrors the local PRG flags.
func (s *Server) handlePostSettings(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := s.currentUser(r)
	if !isAdmin {
		writeJSON(w, 403, map[string]any{"ok": false, "error": "forbidden"})
		return
	}
	section := chi.URLParam(r, "section")
	if !web.ValidSettingsSection(section) {
		writeJSON(w, 404, map[string]any{"ok": false, "error": "unknown"})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": section})
		return
	}

	var flag string
	var ok bool
	switch section {
	case "install":
		flag, ok = s.UI.ApplyInstall(username, userID,
			strings.TrimSpace(r.PostFormValue("install_name")),
			strings.TrimSpace(r.PostFormValue("install_location")))
	case "topology":
		flag, ok = s.UI.ApplyTopology(username, userID, r.PostForm)
	case "extensions":
		flag, ok = s.UI.ApplyExtensions(username, userID, r.PostForm)
	case "prices":
		flag, ok = s.UI.ApplyPrices(username, userID, r.PostForm)
	case "auto-update":
		flag, ok = s.UI.ApplyAutoUpdate(username, userID, r.PostForm)
	case "summary-time":
		flag, ok = s.UI.ApplyResumenHora(r.PostForm)
	}
	if ok {
		writeJSON(w, 200, map[string]any{"ok": true, "flag": flag})
		return
	}
	writeJSON(w, 400, map[string]any{"ok": false, "error": flag})
}
