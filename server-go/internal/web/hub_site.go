package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/starfederation/datastar-go/datastar"

	"helios-server/internal/auth"
	"helios-server/internal/hub"
	"helios-server/internal/install"
	"helios-server/internal/solar"
)

// The hub detail pages show one registered installation in full, inside the
// hub, reading it through its public API with the stored token. The pages
// themselves are the installation pages: the only difference is where the model
// comes from, so a figure can never mean one thing here and another there.

// hubSiteRefresh is how often a detail page asks the site for fresh live
// figures. The installation's own dashboard is pushed on every HA tick; over
// the network a slower poll keeps the page alive without hammering the site.
const hubSiteRefresh = 10 * time.Second

// hubSiteErrorView explains why an installation cannot be shown. It never
// renders half a dashboard: an empty page would read as "no production".
type hubSiteErrorView struct {
	pageProps
	SiteName string
	Headline string
	Detail   string
}

// siteSlug is the readable URL segment of an installation name. Names come
// from the user, so anything outside letters and digits becomes a dash.
func siteSlug(name string) string {
	var b strings.Builder
	lastDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		f := foldAccent(r)
		// Only plain ASCII survives: a URL segment should be typable, and
		// anything else (ordinals, emoji, other scripts) becomes a separator.
		// A name that leaves nothing behind is addressed by its id instead.
		if (f >= 'a' && f <= 'z') || (f >= '0' && f <= '9') {
			b.WriteRune(f)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// foldAccent maps the accented vowels a Spanish install name may carry, so
// "Montesol Ático" and "montesol-atico" are the same slug.
func foldAccent(r rune) rune {
	switch r {
	case 'á', 'à', 'ä', 'â':
		return 'a'
	case 'é', 'è', 'ë', 'ê':
		return 'e'
	case 'í', 'ì', 'ï', 'î':
		return 'i'
	case 'ó', 'ò', 'ö', 'ô':
		return 'o'
	case 'ú', 'ù', 'ü', 'û':
		return 'u'
	case 'ñ':
		return 'n'
	case 'ª':
		return 'a'
	case 'º':
		return 'o'
	}
	return r
}

// siteKey is the URL segment that addresses an installation: its slug when the
// name yields one, otherwise its id. A name written in another script must
// still be reachable.
func siteKey(t hub.Target) string {
	if s := siteSlug(t.Name); s != "" {
		return s
	}
	return t.ID
}

// resolveHubSite finds an enabled installation by slug or by id. The slug is
// what the links use; the id keeps working when two names collide.
func (u *UI) resolveHubSite(key string) (hub.Target, error) {
	if u.HubSites == nil {
		return hub.Target{}, errors.New("hub sin registro de instalaciones")
	}
	targets, err := u.HubSites.Targets()
	if err != nil {
		return hub.Target{}, err
	}
	key = strings.ToLower(strings.TrimSpace(key))
	for _, t := range targets {
		if strings.EqualFold(t.ID, key) || siteKey(t) == key {
			return t, nil
		}
	}
	return hub.Target{}, errHubSiteUnknown
}

var errHubSiteUnknown = errors.New("instalación no registrada en este hub")

// buildRemoteDashboard assembles the dashboard model of a remote installation.
// The three reads run together: a detail page should cost one round trip, not
// three in a row.
func buildRemoteDashboard(ctx context.Context, t hub.Target, pal Palette) (dashboardModel, error) {
	m := dashboardModel{Palette: pal}
	if t.IsPush() {
		return m, errHubSitePushOnly
	}
	c := hub.NewSiteClient(t.URL, t.Token)

	var (
		wg      sync.WaitGroup
		live    *hub.RemoteLive
		liveErr error
		series  solar.DaySeries
		dayErr  error
		topo    install.Topology
		topoErr error
	)
	wg.Add(3)
	go func() { defer wg.Done(); live, liveErr = c.Live(ctx) }()
	go func() { defer wg.Done(); series, dayErr = c.Day(ctx, solar.TodayStr()) }()
	go func() { defer wg.Done(); topo, topoErr = c.Topology(ctx) }()
	wg.Wait()

	// Live is the one read that cannot be missing: without it there are no
	// instantaneous figures and the page would be a row of dashes.
	if liveErr != nil {
		return m, liveErr
	}
	m.Live = &live.Live
	m.Online = live.Connected
	if dayErr == nil {
		m.Series = series
	}
	if topoErr == nil {
		m.Invs = topo.Inverters
		for _, b := range topo.BatteryList() {
			if b.Enabled {
				m.BatKwh += b.CapacityKwh
			}
		}
	}
	m.Kpis = IntegrateSeries(m.Series.Points, untilMin(m), liveSoc(m.Live))
	return m, nil
}

var errHubSitePushOnly = errors.New("la instalación informa por push: el hub no puede consultarla")

// handleHubSiteDashboard serves GET /hub/{site}: the installation's own
// dashboard, filled with what that installation reports right now.
func (u *UI) handleHubSiteDashboard(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key := chi.URLParam(r, "site")

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, key, err)
		return
	}

	base := "/hub/" + siteKey(t)
	p := u.baseProps(r, userID, base, "")
	p.Title = t.Name
	p.HubOn = true
	p.SiteName = t.Name
	p.SiteBase = base
	p.StreamURL = base + "/stream"

	pal := newPalette()
	m, err := buildRemoteDashboard(r.Context(), t, pal)
	if err != nil {
		u.renderHubSiteError(w, r, lang, t.Name, err)
		return
	}
	// The hub has no location of its own to compute sun times with, so the
	// arc follows the sun the site itself reports.
	sunrise, sunset := sunMinutes(m.Live)
	d := buildDashboardView(lang, p, pal, m, sunrise, sunset)
	_ = DashboardPage(d).Render(r.Context(), w)
}

// handleHubSiteStream serves GET /hub/{site}/stream: the same signal patches
// the installation pushes locally, polled from the site over the network.
func (u *UI) handleHubSiteStream(w http.ResponseWriter, r *http.Request) {
	t, err := u.resolveHubSite(chi.URLParam(r, "site"))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	lang := u.signalLang(r)
	pal := newPalette()

	gen := datastar.NewSSE(w, r)
	send := func() bool {
		ctx, cancel := context.WithTimeout(r.Context(), hubSiteRefresh)
		defer cancel()
		m, err := buildRemoteDashboard(ctx, t, pal)
		if err != nil {
			// A hiccup is not worth tearing the page down: keep the last
			// painted figures and try again on the next tick.
			return true
		}
		return gen.MarshalAndPatchSignals(dashboardSignals(lang, m)) == nil
	}
	if !send() {
		return
	}
	ticker := time.NewTicker(hubSiteRefresh)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if !send() {
				return
			}
		}
	}
}

// renderHubSiteError shows why the installation cannot be displayed, naming the
// cause instead of leaving an empty dashboard behind.
func (u *UI) renderHubSiteError(w http.ResponseWriter, r *http.Request, lang, name string, cause error) {
	userID, _ := auth.UserIDFrom(r.Context())
	p := u.baseProps(r, userID, "/hub", lang)
	p.Title = T(lang, "hub.siteUnavailable")
	p.HubOn = true

	v := hubSiteErrorView{pageProps: p, SiteName: name}
	status := http.StatusBadGateway

	var httpErr *hub.SiteHTTPError
	switch {
	case errors.Is(cause, errHubSiteUnknown):
		v.Headline = T(lang, "hub.siteUnknown")
		v.Detail = T(lang, "hub.siteUnknownDetail")
		status = http.StatusNotFound
	case errors.Is(cause, errHubSitePushOnly):
		v.Headline = T(lang, "hub.sitePush")
		v.Detail = T(lang, "hub.sitePushDetail")
		status = http.StatusConflict
	case errors.As(cause, &httpErr) && httpErr.Unauthorized():
		v.Headline = T(lang, "hub.siteToken")
		v.Detail = T(lang, "hub.siteTokenDetail")
	case errors.As(cause, &httpErr) && httpErr.Status == http.StatusServiceUnavailable:
		v.Headline = T(lang, "hub.siteNoLive")
		v.Detail = T(lang, "hub.siteNoLiveDetail")
	default:
		v.Headline = T(lang, "hub.siteUnreachable")
		v.Detail = T(lang, "hub.siteUnreachableDetail")
	}

	w.WriteHeader(status)
	_ = HubSiteErrorPage(v).Render(r.Context(), w)
}
