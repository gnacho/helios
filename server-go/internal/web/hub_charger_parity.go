package web

import (
	"errors"
	"log"
	"net/http"
	"net/url"

	"helios-server/internal/auth"
	"helios-server/internal/extensions"
	"helios-server/internal/hub"
	"helios-server/internal/solar"
)

// The pieces that made the hub charger page behave differently from the local
// one (#386): changing charger or period without reloading, the day curve
// refreshing on its own, and the photo upload.

// handleHubSiteChgPatch serves GET /hub/{site}/ui/chg: swaps the charger or
// the history period in place, like /ui/chg does on an installation.
func (u *UI) handleHubSiteChgPatch(w http.ResponseWriter, r *http.Request) {
	key, _ := splitSitePath(r.URL.Path)
	u.patchPanel(w, r, "/hub/"+key+"/charger", "chg-body", u.handleHubSiteCargador)
}

// handleHubSiteChgCurve serves GET /hub/{site}/ui/chg-curve?key=: today's
// curve of one charger, read from the installation every minute. A failed
// read patches nothing, so the curve already drawn stays.
func (u *UI) handleHubSiteChgCurve(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	site, _ := splitSitePath(r.URL.Path)
	t, err := u.resolveHubSite(site)
	chg := r.URL.Query().Get("key")
	if err != nil || t.IsPush() || !extensions.SanitizeImageKey(chg) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	day, err := hub.NewSiteClient(t.URL, t.Token).ChargerDay(r.Context(), chg, solar.TodayStr())
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	curve := chgDayCurveChart(lang, day.Points, newPalette().Consumo)
	patchCharts(w, r, []chartPatch{{sel: "chg-curve-" + chg, comp: chgCurveSVG(curve)}})
}

// handleHubSiteChargerImageUpload serves POST /hub/{site}/charger/charger-image:
// the same upload as the local page, processed by the hub and stored at the
// installation through its API. Hub admins only, like the controls.
func (u *UI) handleHubSiteChargerImageUpload(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	site, _ := splitSitePath(r.URL.Path)
	t, err := u.resolveHubSite(site)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	base := "/hub/" + siteKey(t)
	if !isAdmin {
		http.Error(w, "solo admin", http.StatusForbidden)
		return
	}
	if t.IsPush() {
		w.WriteHeader(http.StatusConflict)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, chargerImageMaxBytes)
	if err := r.ParseMultipartForm(chargerImageMaxBytes); err != nil {
		http.Redirect(w, r, base+"/charger?imgerr=1", http.StatusSeeOther)
		return
	}
	key := r.PostFormValue("charger")
	if !extensions.SanitizeImageKey(key) {
		http.Redirect(w, r, base+"/charger", http.StatusSeeOther)
		return
	}
	back := base + "/charger?tab=" + url.QueryEscape(key)
	dataURL, err := chargerImageFromForm(r)
	if err != nil {
		http.Redirect(w, r, back+"&imgerr=1", http.StatusSeeOther)
		return
	}
	if err := hub.NewSiteClient(t.URL, t.Token).PutChargerImage(r.Context(), key, dataURL); err != nil {
		log.Printf("[hub] foto del cargador %s en %s: %v", key, t.Name, err)
		var ae *hub.ChargerActionError
		if errors.As(err, &ae) && (ae.Status == http.StatusForbidden || ae.Status == http.StatusUnauthorized) {
			http.Redirect(w, r, back+"&imgerr=token", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, back+"&imgerr=1", http.StatusSeeOther)
		return
	}
	if u.DB != nil {
		u.DB.Audit(username, userID, "hub.charger.image", map[string]string{"site": t.Name, "charger": key})
	}
	// The cached state says whether the charger has a picture: drop it so the
	// page that follows shows the new one.
	hubChargerCache.mu.Lock()
	delete(hubChargerCache.entries, t.URL)
	hubChargerCache.mu.Unlock()
	http.Redirect(w, r, back, http.StatusSeeOther)
}
