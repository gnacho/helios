package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/auth"
	"helios-server/internal/hub"
)

// handleHubSiteAjustes serves GET /hub/{site}/settings: the installation's own
// settings page, filled with what that installation reports through
// GET /api/settings. It renders the same sections (same templates) as the
// local page, with every form posting back through the hub.
func (u *UI) handleHubSiteAjustes(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, _ := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, hub.Target{Name: key}, err)
		return
	}

	_, _, isAdmin := u.currentUserActor(r)

	c := hub.NewSiteClient(t.URL, t.Token)
	remote, err := c.Settings(r.Context())
	if err != nil {
		var se *hub.SiteHTTPError
		if errors.As(err, &se) {
			switch {
			case se.Status == http.StatusNotFound:
				// The installation predates GET /api/settings.
				u.renderHubSiteSettingsError(w, r, lang, t, http.StatusNotFound,
					T(lang, "hub.siteSettingsVersion"), T(lang, "hub.siteSettingsVersionDetail"))
				return
			case se.Unauthorized():
				u.renderHubSiteSettingsError(w, r, lang, t, http.StatusBadGateway,
					T(lang, "hub.siteSettingsToken"), T(lang, "hub.siteSettingsTokenDetail"))
				return
			}
		}
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}

	p := u.siteProps(r, userID, t, "/settings")
	p.Title = T(lang, "nav.ajustes") + " · " + t.Name

	v := ajustesView{
		pageProps: p,
		IsAdmin:   isAdmin,
		Languages: profileLanguages(),
		// El nombre que edita el hub es el que el hub muestra; si el registro no
		// tiene nombre propio, se cae al que reporta la instalación.
		InstallName:     firstNonEmpty(t.Name, remote.InstallName),
		InstallLocation: remote.InstallLocation,
		SunNote:         hubSunNote(lang, remote),
		Topo:            remote.Topology,
		TopoCount:       len(remote.Topology.Inverters),
		InvCards:        buildInstallCards(lang, remote.Topology),
		Entities:        entityRows(remote.Topology),
		HAOk:            remote.HAConnected,
		ExtEnabled:      remote.Extensions.Enabled,
		ChargerEnabled:  remote.Extensions.CarCharger.Enabled,
		Chargers:        buildChargerForms(remote.Extensions, lang),
		BydEnabled:      remote.Extensions.Byd.Enabled,
		BydValues:       bydValuesMap(remote.Extensions),
		ResumenHora:     remote.ResumenHora,
		AutoUpdate:      remote.AutoUpdate,
		PriceImport:     decimalPrice(remote.PriceImport),
		PriceExport:     decimalPrice(remote.PriceExport),
		Co2Factor:       decimalPrice(remote.Co2Factor),
		RepoVersion:     remote.Version,
		Saved:           r.URL.Query().Get("saved"),
		Err:             r.URL.Query().Get("err"),
	}

	_ = AjustesPage(v).Render(r.Context(), w)
}

// hubSunNote computes the "Sol hoy" line of an installation from its remote
// coordinates. SunTimes is a pure function (no Home Assistant), so the hub can
// show the same note as the installation without asking HA for it.
func hubSunNote(lang string, remote *hub.RemoteSettings) string {
	if remote.InstallLat == "" || remote.InstallLon == "" {
		return ""
	}
	lat, e1 := strconv.ParseFloat(remote.InstallLat, 64)
	lon, e2 := strconv.ParseFloat(remote.InstallLon, 64)
	if e1 != nil || e2 != nil {
		return ""
	}
	sr, ss, ok := SunTimes(time.Now(), lat, lon)
	if !ok {
		return ""
	}
	return sunNoteText(lang, remote.InstallLocation, sr, ss)
}

// handleHubSiteAjustesPost serves POST /hub/{site}/settings/{section}: it
// re-forwards the form to the installation with the stored token and redirects
// back to the settings page. Only a hub admin may do this. A read-only token
// (or one whose owner is not an admin there) comes back as 401/403 and is
// explained, not reported as a bare failure; a 404 means the installation
// predates the remote settings API.
func (u *UI) handleHubSiteAjustesPost(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, _ := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, hub.Target{Name: key}, err)
		return
	}

	_, _, isAdmin := u.currentUserActor(r)
	if !isAdmin {
		http.Redirect(w, r, "/hub/"+siteKey(t)+"/settings?err=forbidden", http.StatusSeeOther)
		return
	}
	section := chi.URLParam(r, "section")
	if !ValidSettingsSection(section) {
		http.Redirect(w, r, "/hub/"+siteKey(t)+"/settings?err="+section, http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/hub/"+siteKey(t)+"/settings?err="+section, http.StatusSeeOther)
		return
	}

	c := hub.NewSiteClient(t.URL, t.Token)
	res, err := c.PostSettings(r.Context(), section, r.PostForm)
	if err != nil {
		http.Redirect(w, r, "/hub/"+siteKey(t)+"/settings?err="+section, http.StatusSeeOther)
		return
	}

	redirectKey := siteKey(t)
	switch {
	case res.Status == http.StatusNotFound:
		http.Redirect(w, r, "/hub/"+redirectKey+"/settings?err=version", http.StatusSeeOther)
		return
	case res.Status == http.StatusUnauthorized || res.Status == http.StatusForbidden:
		http.Redirect(w, r, "/hub/"+redirectKey+"/settings?err=token", http.StatusSeeOther)
		return
	case res.OK:
		if section == "install" {
			// El nombre que edita el hub es el que el hub muestra: al guardarlo
			// se mantiene también el registro del hub a la par.
			if name := strings.TrimSpace(r.PostFormValue("install_name")); name != "" && name != t.Name {
				redirectKey = u.renameHubSite(t, name)
			}
		}
		http.Redirect(w, r, "/hub/"+redirectKey+"/settings?saved="+res.Flag, http.StatusSeeOther)
		return
	default:
		http.Redirect(w, r, "/hub/"+redirectKey+"/settings?err="+res.Flag, http.StatusSeeOther)
	}
}

// renameHubSite updates only the display name of a registered installation,
// preserving every other field, and returns the new URL key (the slug follows
// the name; when empty it falls back to the id, which never changes).
func (u *UI) renameHubSite(t hub.Target, name string) string {
	if u.HubSites == nil {
		return siteKey(t)
	}
	cur, err := u.HubSites.Get(t.ID)
	if err != nil || cur == nil {
		return siteKey(t)
	}
	if _, err := u.HubSites.Update(t.ID, hub.SaveInput{
		Name:      name,
		URL:       cur.URL,
		Color:     cur.Color,
		SortOrder: cur.SortOrder,
		Enabled:   cur.Enabled,
		Mode:      cur.Mode,
	}); err != nil {
		return siteKey(t)
	}
	return siteKey(hub.Target{ID: t.ID, Name: name})
}

// renderHubSiteSettingsError renders the hub-site error frame with a settings
// specific message (an installation too old for remote settings, or a token
// that cannot write).
func (u *UI) renderHubSiteSettingsError(w http.ResponseWriter, r *http.Request, lang string, t hub.Target, status int, headline, detail string) {
	userID, _ := auth.UserIDFrom(r.Context())
	p := u.baseProps(r, userID, "/hub", lang)
	p.Title = T(lang, "hub.siteUnavailable")
	p.HubOn = true
	if t.ID != "" {
		p.SiteName = t.Name
		p.SiteSwitch = u.siteSwitch(t, "")
	}
	v := hubSiteErrorView{pageProps: p, SiteName: t.Name, RetryHref: r.URL.RequestURI(), Headline: headline, Detail: detail}
	w.WriteHeader(status)
	_ = HubSiteErrorPage(v).Render(r.Context(), w)
}
