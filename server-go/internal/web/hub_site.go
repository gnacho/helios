package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/starfederation/datastar-go/datastar"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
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
	// LastSeen is when the hub last got a good answer from this installation,
	// and LastRows what that answer said. A site that just went quiet is not
	// the same as one that was never reachable, and the page must say which.
	LastSeen string
	LastRows []hubSiteLastRow
	// RetryHref is this same page: the cause is usually transient.
	RetryHref string
}

// hubSiteLastRow is one figure of the last known reading.
type hubSiteLastRow struct{ Label, Value string }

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

// splitSitePath cuts "/hub/montesol/battery" into the installation key and the
// page below it. The key is taken from the path and not from the chi parameter
// on purpose: the Datastar menu re-renders a page through /ui/nav, which clones
// the request with the target path but without that site's route parameters.
func splitSitePath(path string) (key, sub string) {
	rest := strings.TrimPrefix(path, "/hub/")
	if rest == path || rest == "" {
		return "", ""
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return rest[:i], rest[i:]
	}
	return rest, "/"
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
		kpis    solar.DayKpis
		kpisErr error
	)
	wg.Add(4)
	go func() { defer wg.Done(); live, liveErr = c.Live(ctx) }()
	go func() { defer wg.Done(); series, dayErr = c.Day(ctx, solar.TodayStr()) }()
	go func() { defer wg.Done(); topo, topoErr = c.Topology(ctx) }()
	go func() { defer wg.Done(); kpis, kpisErr = c.Kpis(ctx, solar.TodayStr()) }()
	wg.Wait()

	// Live is the one read that cannot be missing: without it there are no
	// instantaneous figures and the page would be a row of dashes.
	if liveErr != nil {
		return m, liveErr
	}
	m.Live = &live.Live
	// The installation also reports whether its own Home Assistant is
	// connected, and nothing on the page reads it: the signal that used to
	// carry it was dropped in #304 for exactly that reason.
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
	// The figures of the day come from the installation's own consolidated
	// KPIs, the same ones its pages show (exactDayKpis locally). Integrating
	// the series is only the fallback: it is an approximation, and showing a
	// different number here than on the installation would be the exact drift
	// this whole view exists to avoid.
	m.Kpis = IntegrateSeries(m.Series.Points, untilMin(m), liveSoc(m.Live))
	if kpisErr == nil {
		m.Kpis = DayKpis{
			ProductionKwh:        kpis.ProductionKwh,
			ConsumptionKwh:       kpis.ConsumptionKwh,
			GridImportKwh:        kpis.GridImportKwh,
			GridExportKwh:        kpis.GridExportKwh,
			BatteryChargedKwh:    kpis.BatteryChargedKwh,
			BatteryDischargedKwh: kpis.BatteryDischargedKwh,
			Soc:                  liveSoc(m.Live),
			AutoconsumoPct:       kpis.AutoconsumoPct,
			AutosuficienciaPct:   kpis.AutosuficienciaPct,
			PeakProductionKw:     kpis.PeakProductionKw,
			PeakAt:               kpis.PeakAt,
		}
	}
	return m, nil
}

var errHubSitePushOnly = errors.New("la instalación informa por push: el hub no puede consultarla")

// errHubSiteNoCharger marks an installation whose charger extension is off or
// has no charger configured: the page exists only when there is something to
// show, and the menu must not offer it either.
var errHubSiteNoCharger = errors.New("la instalación no tiene cargador")

// hubSiteCacheTTL is how long the slow reads of an installation are reused. The
// daily history is up to three years of rows and the period navigation
// re-renders the page on every click, so without this each click would download
// the whole history again. Two minutes is well inside the daily resolution of
// what it holds.
const hubSiteCacheTTL = 2 * time.Minute

type hubSiteSlow struct {
	at      time.Time
	hist    []db.DailyRow
	install hub.RemoteInstall
}

// hubSiteCache is keyed by the installation address, so two sites never share
// an entry and a changed address invalidates by itself.
var hubSiteCache = struct {
	mu      sync.Mutex
	entries map[string]hubSiteSlow
}{entries: map[string]hubSiteSlow{}}

// slowReads returns the daily history and the installation description, from
// cache when fresh. Both are required: the history is the content of these
// pages, and without the site's own prices the euros and the CO2 would be
// computed with the hub's tariffs, which is a different claim.
func slowReads(ctx context.Context, t hub.Target) ([]db.DailyRow, hub.RemoteInstall, error) {
	hubSiteCache.mu.Lock()
	e, ok := hubSiteCache.entries[t.URL]
	hubSiteCache.mu.Unlock()
	if ok && time.Since(e.at) < hubSiteCacheTTL {
		return e.hist, e.install, nil
	}

	c := hub.NewSiteClient(t.URL, t.Token)
	var (
		wg      sync.WaitGroup
		hist    []db.DailyRow
		histErr error
		in      hub.RemoteInstall
		inErr   error
	)
	wg.Add(2)
	go func() { defer wg.Done(); hist, histErr = c.HistoryWindow(ctx) }()
	go func() { defer wg.Done(); in, inErr = c.Install(ctx) }()
	wg.Wait()
	if histErr != nil {
		return nil, hub.RemoteInstall{}, histErr
	}
	if inErr != nil {
		return nil, hub.RemoteInstall{}, inErr
	}

	hubSiteCache.mu.Lock()
	hubSiteCache.entries[t.URL] = hubSiteSlow{at: time.Now(), hist: hist, install: in}
	hubSiteCache.mu.Unlock()
	return hist, in, nil
}

// handleHubSiteDashboard serves GET /hub/{site}: the installation's own
// dashboard, filled with what that installation reports right now.
func (u *UI) handleHubSiteDashboard(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, sub := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, hub.Target{Name: key}, err)
		return
	}

	p := u.siteProps(r, userID, t, "")

	pal := newPalette()
	m, err := buildRemoteDashboard(r.Context(), t, pal)
	if err != nil {
		if sub == "/ui/day-chart" {
			http.Error(w, "instalación no disponible", http.StatusBadGateway)
			return
		}
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}
	// The curve repaints itself every minute, and inside the hub it asks this
	// same path with the site prefix: answer with the fragment, not the page.
	if sub == "/ui/day-chart" {
		ik, in := chartInvKeys(m)
		chart, chartBattery := buildDashboardDayCharts(lang, p.SiteBase, m.Series.Points, untilMin(m), ik, in)
		d := dashboardView{
			pageProps:    pageProps{Lang: lang, SiteBase: p.SiteBase},
			Chart:        chart,
			ChartBattery: chartBattery,
			Bars:         buildDashboardBarsChart(lang, m.Series.Points, pal),
		}
		patchCharts(w, r, []chartPatch{{sel: "day-chart", comp: dayChartBody(d)}})
		return
	}
	// The hub has no location of its own to compute sun times with, so the
	// arc follows the sun the site itself reports.
	sunrise, sunset := sunMinutes(m.Live)
	d := buildDashboardView(lang, p, pal, m, sunrise, sunset)
	_ = DashboardPage(d).Render(r.Context(), w)
}

// siteProps is the page frame of a hub detail view: the menu points inside the
// hub and the live signals come from that site's own relay, never from
// /ui/stream, which on a hub has no Home Assistant behind it.
func (u *UI) siteProps(r *http.Request, userID string, t hub.Target, sub string) pageProps {
	base := "/hub/" + siteKey(t)
	p := u.baseProps(r, userID, base+strings.TrimSuffix(sub, "/"), "")
	p.Title = t.Name
	p.HubOn = true
	p.SiteName = t.Name
	p.SiteBase = base
	p.StreamURL = base + "/stream"
	p.SiteSwitch = u.siteSwitch(t, sub)
	p.SiteCharger = u.siteHasCharger(r.Context(), t)
	// Con SiteBase ya puesto, la direccion del deslizamiento puede comparar
	// la pagina anterior con esta dentro del menu de la instalacion.
	p.NavDir = navDirFrom(p, r)
	return p
}

// hubChargerCache reuses the charger state of an installation across the pages
// of its detail view, exactly like the slow reads: the menu of every page asks
// for it (to decide whether the charger entry belongs), and it changes far
// slower than a page render.
type hubChargerEntry struct {
	at    time.Time
	state hub.RemoteChargerState
}

var hubChargerCache = struct {
	mu      sync.Mutex
	entries map[string]hubChargerEntry
}{entries: map[string]hubChargerEntry{}}

// remoteChargerState reads the charger state of an installation, cached like
// the slow reads. Only a good answer is cached: a site that just went quiet is
// asked again on the next render, so the menu entry does not linger on a dead
// installation.
func (u *UI) remoteChargerState(ctx context.Context, t hub.Target) (hub.RemoteChargerState, error) {
	if t.IsPush() {
		return hub.RemoteChargerState{}, errHubSitePushOnly
	}
	hubChargerCache.mu.Lock()
	e, ok := hubChargerCache.entries[t.URL]
	hubChargerCache.mu.Unlock()
	if ok && time.Since(e.at) < hubSiteCacheTTL {
		return e.state, nil
	}
	c := hub.NewSiteClient(t.URL, t.Token)
	state, err := c.ChargerState(ctx)
	if err != nil {
		return hub.RemoteChargerState{}, err
	}
	hubChargerCache.mu.Lock()
	hubChargerCache.entries[t.URL] = hubChargerEntry{at: time.Now(), state: state}
	hubChargerCache.mu.Unlock()
	return state, nil
}

// siteHasCharger reports whether an installation has an active charger. A
// failed read answers false: the menu entry is a convenience, and hiding it on
// a transient error is safer than pointing at a page that cannot render.
func (u *UI) siteHasCharger(ctx context.Context, t hub.Target) bool {
	state, err := u.remoteChargerState(ctx, t)
	return err == nil && state.Active && len(state.Chargers) > 0
}

// siteSwitchItem is one installation in the switcher of a detail view.
type siteSwitchItem struct {
	Name   string
	Href   string
	Active bool
	// Push marks an installation that reports by pushing: its detail cannot
	// be read, so the entry warns instead of pretending.
	Push bool
	// Board is the global summary entry that opens the list.
	Board bool
}

// siteSwitch lists the installations of this hub, each pointing at the same
// page of the other installation: jumping from the histórico of one site to the
// histórico of the next should not go through the board.
func (u *UI) siteSwitch(current hub.Target, sub string) []siteSwitchItem {
	if u.HubSites == nil {
		return nil
	}
	targets, err := u.HubSites.Targets()
	if err != nil || len(targets) == 0 {
		return nil
	}
	// The relay and the Datastar patches are not pages: the switcher keeps
	// the reader on a real page of the other installation.
	page := strings.TrimSuffix(sub, "/")
	if strings.HasPrefix(page, "/ui/") || page == "/stream" {
		page = ""
	}
	out := make([]siteSwitchItem, 0, len(targets))
	for _, t := range targets {
		out = append(out, siteSwitchItem{
			Name:   t.Name,
			Href:   "/hub/" + siteKey(t) + page,
			Active: t.ID == current.ID,
			Push:   t.IsPush(),
		})
	}
	return out
}

// handleHubSiteBateria serves GET /hub/{site}/battery.
func (u *UI) handleHubSiteBateria(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, sub := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, hub.Target{Name: key}, err)
		return
	}
	pal := newPalette()
	m, err := buildRemoteDashboard(r.Context(), t, pal)
	if err != nil {
		if sub == "/ui/bat-charts" {
			http.Error(w, "instalación no disponible", http.StatusBadGateway)
			return
		}
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}
	now := time.Now()
	day := flowDayParam(r.URL.Query().Get("day"), now)
	dayPast := day.Before(startOfDay(now))
	flowPoints := m.Series.Points
	if dayPast {
		if s, derr := hub.NewSiteClient(t.URL, t.Token).Day(r.Context(), day.Format("2006-01-02")); derr == nil {
			flowPoints = s.Points
		} else {
			flowPoints = nil
		}
	}
	base := "/hub/" + siteKey(t)
	if sub == "/ui/bat-charts" {
		flow := batFlowBody(batFlowWithBase(buildBatFlowChartForDay(lang, flowPoints, pal, day), base))
		if dayPast {
			patchCharts(w, r, []chartPatch{{sel: "bat-flow", comp: flow, outer: true}})
			return
		}
		view := bateriaView{pageProps: pageProps{Lang: lang}, Palette: pal}
		patchCharts(w, r, []chartPatch{
			{sel: "soc-gauge", comp: socGaugeSVG(view, buildSocGauge(lang, liveSocPtr(m.Live), batteryCapacityKwh(m), pal)), outer: true},
			{sel: "bat-flow", comp: flow, outer: true},
			{sel: "soc-day", comp: socDaySVG(buildSocDayChart(lang, m.Series.Points, untilMin(m), pal)), outer: true},
		})
		return
	}
	hist, _, err := slowReads(r.Context(), t)
	if err != nil {
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}
	p := u.siteProps(r, userID, t, "/battery")
	p.Title = T(lang, "nav.bateria") + " · " + t.Name
	v := buildBateriaView(lang, p, pal, m, hist)
	if dayPast {
		v.Flow = batFlowWithBase(buildBatFlowChartForDay(lang, flowPoints, pal, day), base)
	}
	_ = BateriaPage(v).Render(r.Context(), w)
}

// handleHubSiteInversores serves GET /hub/{site}/inverters and the two
// fragments the page refreshes itself with: the tab swap (/ui/inv) and the day
// curves (/ui/inv-charts).
func (u *UI) handleHubSiteInversores(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, sub := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, hub.Target{Name: key}, err)
		return
	}

	// The tab swap re-renders the whole page and keeps its inv-body region,
	// exactly like the installation does with /ui/inv.
	if sub == "/ui/inv" {
		u.patchPanel(w, r, "/hub/"+siteKey(t)+"/inverters", "inv-body", u.handleHubSiteInversores)
		return
	}

	pal := newPalette()
	m, err := buildRemoteDashboard(r.Context(), t, pal)
	if err != nil {
		if sub == "/ui/inv-charts" {
			http.Error(w, "instalación no disponible", http.StatusBadGateway)
			return
		}
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}
	hist, _, err := slowReads(r.Context(), t)
	if err != nil {
		if sub == "/ui/inv-charts" {
			http.Error(w, "instalación no disponible", http.StatusBadGateway)
			return
		}
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}

	base := "/hub/" + siteKey(t)
	if sub == "/ui/inv-charts" {
		patchInvCharts(w, r, lang, base, pal, m, hist, r.URL.Query())
		return
	}

	p := u.siteProps(r, userID, t, "/inverters")
	p.Title = T(lang, "nav.inversores") + " · " + t.Name
	v := buildInversoresView(lang, p, pal, m, hist, r.URL.Query())
	_ = InversoresPage(v).Render(r.Context(), w)
}

// handleHubSiteInvHistorico serves the per-inverter history of an
// installation, page and period patch (/ui/inv-historico).
func (u *UI) handleHubSiteInvHistorico(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, sub := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, hub.Target{Name: key}, err)
		return
	}
	hist, in, err := slowReads(r.Context(), t)
	if err != nil {
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}

	c := hub.NewSiteClient(t.URL, t.Token)
	src := invHistSource{
		Hist:      hist,
		Inverters: in.Topology.Inverters,
		DaySeries: func(date string) (solar.DaySeries, bool) {
			s, err := c.Day(r.Context(), date)
			if err != nil {
				return solar.DaySeries{}, false
			}
			return s, true
		},
		// SeriesCache stays nil on purpose: see invHistSource.
	}

	p := u.siteProps(r, userID, t, "/inverters")
	p.Title = T(lang, "invhistorico.title") + " · " + t.Name
	v := buildInvHistory(lang, p, newPalette(), r.URL.Query(), src)

	if sub == "/ui/inv-historico" {
		gen := datastar.NewSSE(w, r)
		_ = gen.PatchElementTempl(invHistoryBody(v), datastar.WithSelectorID("invh-body"), datastar.WithModeOuter())
		return
	}
	_ = InvHistoryPage(v).Render(r.Context(), w)
}

// handleHubSiteCargador serves GET /hub/{site}/charger: the charger of an
// installation. The state, the day curve and the history come from the
// installation's own API. A hub admin also gets the controls, which post to
// handleHubSiteChargerAction; everyone else sees the read-only page.
func (u *UI) handleHubSiteCargador(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, _ := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, hub.Target{Name: key}, err)
		return
	}

	// The state decides both the menu entry and this page, and it is cached so
	// the two reads share one round trip.
	state, err := u.remoteChargerState(r.Context(), t)
	if err != nil {
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}
	if !state.Active || len(state.Chargers) == 0 {
		u.renderHubSiteError(w, r, lang, t, errHubSiteNoCharger)
		return
	}
	charger := pickRemoteCharger(state.Chargers, r.URL.Query().Get("tab"))

	c := hub.NewSiteClient(t.URL, t.Token)
	today := startOfDay(time.Now())
	from := today.AddDate(0, 0, -chargerHistoryFromDays).Format("2006-01-02")

	// Every charger of the site is read together (day curve + energy and daily
	// history with its charging windows), plus the site's own production rows
	// for the solar share of each bar. On a phone the pager swipes between
	// chargers and needs the neighbour already painted, like the local page
	// (#434).
	type chargerRead struct {
		day     hub.RemoteChargerDay
		dayErr  error
		chgHist hub.RemoteChargerHistory
		histErr error
	}
	reads := make([]chargerRead, len(state.Chargers))
	var (
		wg       sync.WaitGroup
		solarHis []db.DailyRow
		slowErr  error
	)
	for i := range state.Chargers {
		chgKey := state.Chargers[i].Key
		wg.Add(2)
		go func(i int, chgKey string) {
			defer wg.Done()
			reads[i].day, reads[i].dayErr = c.ChargerDay(r.Context(), chgKey, solar.TodayStr())
		}(i, chgKey)
		go func(i int, chgKey string) {
			defer wg.Done()
			reads[i].chgHist, reads[i].histErr = c.ChargerHistory(r.Context(), from, solar.TodayStr(), chgKey)
		}(i, chgKey)
	}
	wg.Add(1)
	go func() { defer wg.Done(); solarHis, _, slowErr = slowReads(r.Context(), t) }()
	wg.Wait()
	if slowErr != nil {
		u.renderHubSiteError(w, r, lang, t, slowErr)
		return
	}
	activeIdx := 0
	for i := range state.Chargers {
		if state.Chargers[i].Key == charger.Key {
			activeIdx = i
			break
		}
	}
	if err := reads[activeIdx].dayErr; err != nil {
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}
	if err := reads[activeIdx].histErr; err != nil {
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}
	allRead := true
	for i := range reads {
		if reads[i].dayErr != nil || reads[i].histErr != nil {
			allRead = false
			break
		}
	}
	panelsData := make([]remoteChargerPanel, 0, len(state.Chargers))
	if allRead {
		for i := range state.Chargers {
			panelsData = append(panelsData, remoteChargerPanel{
				Live: state.Chargers[i], Day: reads[i].day, Hist: reads[i].chgHist,
			})
		}
	} else {
		// A secondary charger that cannot be read degrades to the old
		// single-panel page instead of failing the whole view.
		panelsData = append(panelsData, remoteChargerPanel{
			Live: state.Chargers[activeIdx], Day: reads[activeIdx].day, Hist: reads[activeIdx].chgHist,
		})
	}

	p := u.siteProps(r, userID, t, "/charger")
	p.Title = T(lang, "nav.cargador") + " · " + t.Name
	_, _, isAdmin := u.currentUserActor(r)
	v := buildChargerReadOnly(lang, p, newPalette(), today, "/hub/"+siteKey(t), charger.Key, panelsData, state.Chargers, solarHis, r.URL.Query())
	// A hub admin drives every charger the installation says it can: controls
	// are enabled per panel, and an older installation without controls stays
	// read-only.
	if isAdmin {
		enableRemoteChargerControls(&v, lang, "/hub/"+siteKey(t), charger.Key, state.Chargers)
	}
	switch r.URL.Query().Get("imgerr") {
	case "1":
		v.ImgErr = true
	case "token":
		v.ImgErrToken = true
	}
	_ = ChargerPage(v).Render(r.Context(), w)
}

// enableRemoteChargerControls turns each read-only panel the installation lets
// the hub drive into the driveable one: the same controls as the local page,
// posting to the hub, and $chg signals refreshed by polling the hub, which
// reads the installation. Panels whose charger reports no controls (older
// versions) stay read-only.
func enableRemoteChargerControls(v *chargerView, lang, base, activeKey string, all []extensions.LiveCharger) {
	byKey := make(map[string]extensions.LiveCharger, len(all))
	for _, c := range all {
		byKey[c.Key] = c
	}
	enabled := false
	for _, sv := range v.Panels {
		live, ok := byKey[sv.Key]
		if !ok || live.Controls == nil {
			continue
		}
		sv.ReadOnly, sv.Remote = false, true
		stSig := "$chg." + live.Key + ".state"
		sv.ChipStateExpr = stSig
		sv.ChipTextExpr = "$chg." + live.Key + ".stateText"
		sv.ChipClassExpr = stSig + " == 'charging' ? '" + jsQuote(chgChipChargingCls) + "' : (" + stSig +
			" == 'connected' ? '" + jsQuote(chgChipConnectedCls) + "' : '" + jsQuote(chgChipIdleCls) + "')"
		fillChgControls(sv, lang, live.Key, *live.Controls, live, true, base+"/ui/charger/action")
		// The current power follows the polled state like the button and chip.
		if len(sv.Stats) > 0 {
			sv.Stats[0].Signal = "$chg." + live.Key + ".powerText"
		}
		if live.TempC != nil {
			sv.TempKnown = true
			sv.TempText = fmtInt(lang, math.Round(*live.TempC)) + " °C"
		}
		enabled = true
	}
	if !enabled {
		return
	}
	v.ReadOnly, v.Remote = false, true
	// Only reached for a hub admin: the photo upload goes with the controls.
	v.IsAdmin = true
	activeLive, ok := byKey[activeKey]
	if !ok && len(all) > 0 {
		activeLive = all[0]
	}
	signals := map[string]any{
		"chg": remoteChargerSignals(lang, all),
		"ui": map[string]any{"busy": false, "error": "", "charger": activeLive.Key, "action": "", "amps": nil,
			"pending": "", "pendingAt": 0},
		"schedTime":  "",
		"schedHours": 4,
	}
	if b, err := json.Marshal(signals); err == nil {
		v.Signals = string(b)
	}
	v.StreamURL = base + "/ui/charger/state"
}

// remoteChargerSignals is the $chg subtree of an installation's chargers.
func remoteChargerSignals(lang string, all []extensions.LiveCharger) map[string]any {
	chg := map[string]any{}
	for _, c := range all {
		chg[c.Key] = chgSignalOf(lang, c)
	}
	return chg
}

// freshRemoteChargerState reads the charger state past the cache and stores
// it, so the pages that follow an action see the new state.
func (u *UI) freshRemoteChargerState(ctx context.Context, t hub.Target) (hub.RemoteChargerState, error) {
	hubChargerCache.mu.Lock()
	delete(hubChargerCache.entries, t.URL)
	hubChargerCache.mu.Unlock()
	return u.remoteChargerState(ctx, t)
}

// handleHubSiteChargerState serves GET /hub/{site}/ui/charger/state: the $chg
// signals of the installation, polled by the hub charger page.
func (u *UI) handleHubSiteChargerState(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, _ := splitSitePath(r.URL.Path)
	t, err := u.resolveHubSite(key)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	state, err := u.freshRemoteChargerState(r.Context(), t)
	gen := datastar.NewSSE(w, r)
	if err != nil {
		return
	}
	_ = gen.MarshalAndPatchSignals(map[string]any{"chg": remoteChargerSignals(lang, state.Chargers)})
}

// handleHubSiteChargerAction serves POST /hub/{site}/ui/charger/action: it
// forwards one charger action to the installation with the site token, then
// waits (bounded) for the installation to report the new state, like the
// local route waits for Home Assistant.
func (u *UI) handleHubSiteChargerAction(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	lang := u.userLang(userID)
	var body hub.ChargerAction
	decodeErr := json.NewDecoder(r.Body).Decode(&body)
	key, _ := splitSitePath(r.URL.Path)

	gen := datastar.NewSSE(w, r)
	fail := func(msg string) {
		_ = gen.MarshalAndPatchSignals(map[string]any{"ui": map[string]any{"pending": "", "error": msg}})
	}
	if !isAdmin || decodeErr != nil || body.Charger == "" {
		fail(T(lang, "common.error"))
		return
	}
	t, err := u.resolveHubSite(key)
	if err != nil {
		fail(T(lang, "common.error"))
		return
	}
	if u.DB != nil {
		u.DB.Audit(username, userID, "charger.action", map[string]any{"site": t.Name, "charger": body.Charger, "action": body.Action})
	}

	err = hub.NewSiteClient(t.URL, t.Token).ChargerAction(r.Context(), body)
	confirmed := err == nil
	var state hub.RemoteChargerState
	if err == nil {
		state, confirmed = u.waitRemoteCharger(r.Context(), t, body)
	} else {
		log.Printf("[hub-chg-action] %s %s %s error=%v", t.Name, body.Charger, body.Action, err)
		state, _ = u.freshRemoteChargerState(r.Context(), t)
	}

	patch := map[string]any{"ui": map[string]any{"pending": "", "error": ""}}
	if len(state.Chargers) > 0 {
		patch["chg"] = remoteChargerSignals(lang, state.Chargers)
	}
	switch {
	case err != nil:
		patch["ui"] = map[string]any{"pending": "", "error": remoteChargerActionError(lang, err)}
	case !confirmed:
		patch["ui"] = map[string]any{"pending": "", "error": T(lang, "cargador.errorNotConfirmed")}
	}
	_ = gen.MarshalAndPatchSignals(patch)
}

// waitRemoteCharger re-reads the installation until the charger shows the
// requested state, for at most a few seconds: the installation itself only
// answers once Home Assistant took the command, not once it applied it.
func (u *UI) waitRemoteCharger(ctx context.Context, t hub.Target, a hub.ChargerAction) (hub.RemoteChargerState, bool) {
	deadline := time.Now().Add(remoteChargerWait)
	for {
		state, err := u.freshRemoteChargerState(ctx, t)
		if err == nil {
			for _, c := range state.Chargers {
				if c.Key == a.Charger && remoteChargerMatches(c, a) {
					return state, true
				}
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return state, false
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// remoteChargerWait bounds waitRemoteCharger.
var remoteChargerWait = 3 * time.Second

// remoteChargerMatches tells whether the live state reflects the action.
func remoteChargerMatches(c extensions.LiveCharger, a hub.ChargerAction) bool {
	switch a.Action {
	case "on", "off":
		return c.SwitchOn != nil && *c.SwitchOn == (a.Action == "on")
	case "amp":
		return a.Amps == nil || (c.Amps != nil && math.Abs(*c.Amps-*a.Amps) < 0.05)
	case "schedule":
		return c.Scheduled
	case "unschedule":
		return !c.Scheduled && c.TimerRemainingS == nil
	}
	return true
}

// remoteChargerActionError turns a refused remote action into the same short
// messages as the local page. A 403 is the token: read-only, or not owned by
// an admin of the installation.
func remoteChargerActionError(lang string, err error) string {
	var ae *hub.ChargerActionError
	if !errors.As(err, &ae) {
		return T(lang, "common.error")
	}
	if ae.Status == http.StatusForbidden || ae.Status == http.StatusUnauthorized {
		return T(lang, "cargador.errorHubToken")
	}
	for _, known := range []error{extensions.ErrChargerNoSwitch, extensions.ErrChargerNoAmp, extensions.ErrChargerAmps,
		extensions.ErrChargerDelay, extensions.ErrChargerDuration, extensions.ErrChargerScheduleActive} {
		if ae.Message == known.Error() {
			return chargerActionError(lang, known)
		}
	}
	return T(lang, "common.error")
}

// pickRemoteCharger selects the charger the page shows: the one the tab asks
// for when it exists, otherwise the first, which is the main charger.
func pickRemoteCharger(chargers []extensions.LiveCharger, key string) extensions.LiveCharger {
	if key != "" {
		for _, c := range chargers {
			if c.Key == key {
				return c
			}
		}
	}
	return chargers[0]
}

// remoteChargerPanel is the fetched data of one charger of a remote site.
type remoteChargerPanel struct {
	Live extensions.LiveCharger
	Day  hub.RemoteChargerDay
	Hist hub.RemoteChargerHistory
}

// buildChargerReadOnly assembles the read-only charger view of a remote
// installation. It builds one panel per charger the site answered for so the
// mobile pager can swipe between them (#434), reusing the same pure builders
// as the local page (chip, day curve, history and stats) and leaving every
// control unset: the ReadOnly flag on the view is what the template respects
// to hide them.
func buildChargerReadOnly(lang string, p pageProps, pal Palette, today time.Time, base, activeKey string, panelsData []remoteChargerPanel, all []extensions.LiveCharger, solarRows []db.DailyRow, q url.Values) chargerView {
	v := chargerView{pageProps: p, Palette: pal, ReadOnly: true, IsAdmin: false}
	v.Panels = make([]*chgSingleView, 0, len(panelsData))
	activeIndex := 0
	for i, pd := range panelsData {
		sv := buildChargerReadOnlyPanel(lang, pal, today, base, pd.Live, pd.Day, pd.Hist, solarRows, q)
		if pd.Live.Key == activeKey {
			activeIndex = i
		}
		v.Panels = append(v.Panels, sv)
	}
	v.ActiveIndex = activeIndex
	v.Active = v.Panels[activeIndex]
	// Every charger of the site gets its tab, the active one marked.
	for _, c := range all {
		name := c.Name
		if name == "" {
			name = c.Key
		}
		v.Tabs = append(v.Tabs, chgTabView{
			Key:      c.Key,
			Name:     name,
			Active:   c.Key == activeKey,
			Charging: c.Charging,
		})
	}
	return v
}

// buildChargerReadOnlyPanel builds the panel of one remote charger from the
// data the installation reported for it.
func buildChargerReadOnlyPanel(lang string, pal Palette, today time.Time, base string, live extensions.LiveCharger, day hub.RemoteChargerDay, chgHist hub.RemoteChargerHistory, solarRows []db.DailyRow, q url.Values) *chgSingleView {
	state := "idle"
	if live.Charging {
		state = "charging"
	} else if live.Connected {
		state = "connected"
	}
	sv := &chgSingleView{
		Base:     base,
		Key:      live.Key,
		Name:     live.Name,
		Lang:     lang,
		Pal:      pal,
		ReadOnly: true,
		Chip:     chgChipFor(lang, state),
	}
	sv.Chip.Text = chgStateText(lang, state, live)
	if sv.Name == "" {
		sv.Name = T(lang, "nav.cargador")
	}
	// The picture travels the same way it does locally, but served by the hub
	// from the installation itself: the hub route forwards to the origin.
	if live.HasImage {
		sv.HasImage = true
		sv.ImageURL = base + "/charger/image/" + live.Key
	}

	// The three figures beside the curve: current power, today's energy and
	// the lifetime total, all reported by the installation.
	sv.Stats = []chgLiveStat{
		{IconKey: "zap", Label: T(lang, "cargador.currentPower"), Value: fmtKwVal(lang, live.PowerKw) + " kW"},
		{IconKey: "sun", Label: T(lang, "inversores.energyToday"), Value: fmtEnergy(lang, day.DayKwh) + " kWh"},
		{IconKey: "gauge", Label: T(lang, "cargador.lifetime"), Value: fmtEnergy(lang, day.TotalKwh) + " kWh"},
	}
	sv.Curve = chgDayCurveChart(lang, day.Points, pal.Consumo)

	period, anchor := chgPeriodFrom(q, today)
	sv.Period = period
	sv.Sel = buildChgSel(lang, base, period, anchor, today, sv.Key)
	sv.NavLabel = periodNavLabel(period, anchor, lang)
	sv.HistSub = periodSubtitle(period, anchor, lang)

	st := chgStats(lang, period, anchor, today, chgHist.Days, solarRows)
	sv.Hist, _ = chgHistoryChart(lang, period, anchor, today, chgHist.Days, solarRows, chgHist.Times, pal)
	sv.HistHasData = st.Kwh > 0
	sv.HistHasRows = st.DaysWithRow > 0
	fillChgTotals(sv, lang, st)
	return sv
}

// handleHubSiteCargadorImagen serves GET /hub/{site}/charger/image/{key}: the
// charger picture of a remote installation, streamed from that installation's
// own image endpoint. It is a passthrough: Content-Type, ETag and Cache-Control
// come from the origin, a matching If-None-Match is answered 304 by the origin
// and forwarded, and a site without that picture is a 404 with no body.
func (u *UI) handleHubSiteCargadorImagen(w http.ResponseWriter, r *http.Request) {
	key, _ := splitSitePath(r.URL.Path)
	t, err := u.resolveHubSite(key)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if t.IsPush() {
		w.WriteHeader(http.StatusConflict)
		return
	}
	// The key is validated before anything is asked of the origin: a bad key
	// never leaves the hub.
	imgKey := chi.URLParam(r, "key")
	if !extensions.SanitizeImageKey(imgKey) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	c := hub.NewSiteClient(t.URL, t.Token)
	resp, err := c.ChargerImage(r.Context(), imgKey, r.Header.Get("If-None-Match"))
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// ETag and Cache-Control come from the origin unchanged: the browser
	// revalidates against the installation's picture, never against anything
	// the hub could invent about it.
	if v := resp.Header.Get("ETag"); v != "" {
		w.Header().Set("ETag", v)
	}
	if v := resp.Header.Get("Cache-Control"); v != "" {
		w.Header().Set("Cache-Control", v)
	}

	switch resp.StatusCode {
	case http.StatusOK:
		if v := resp.Header.Get("Content-Type"); v != "" {
			w.Header().Set("Content-Type", v)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, resp.Body)
	case http.StatusNotModified:
		w.WriteHeader(http.StatusNotModified)
	case http.StatusNotFound:
		w.WriteHeader(http.StatusNotFound)
	default:
		w.WriteHeader(resp.StatusCode)
	}
}

// handleHubSiteHistorico serves GET /hub/{site}/history. The period
// navigation of the page is answered by the same handler, since it is a plain
// query string.
func (u *UI) handleHubSiteHistorico(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, sub := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		u.renderHubSiteError(w, r, lang, hub.Target{Name: key}, err)
		return
	}
	src, err := u.remoteHistSource(r.Context(), t)
	if err != nil {
		u.renderHubSiteError(w, r, lang, t, err)
		return
	}
	p := u.siteProps(r, userID, t, "/history")
	p.Title = T(lang, "nav.historico") + " · " + t.Name

	v := buildHistorico(lang, p, newPalette(), histQueryFrom(r, startOfDay(time.Now())), src)
	// /hub/{site}/ui/history is the in-place period swap, the same split the
	// installation makes between its page and /ui/history.
	if sub == "/ui/history" {
		gen := datastar.NewSSE(w, r)
		_ = gen.PatchElementTempl(historicoBody(v), datastar.WithSelectorID("hist-body"), datastar.WithModeOuter())
		return
	}
	_ = HistoricoPage(v).Render(r.Context(), w)
}

// remoteHistSource reads the histórico of an installation over its API. The
// day readers are not cached: they are one request each and only fire when the
// day period is open.
func (u *UI) remoteHistSource(ctx context.Context, t hub.Target) (histSource, error) {
	if t.IsPush() {
		return histSource{}, errHubSitePushOnly
	}
	hist, in, err := slowReads(ctx, t)
	if err != nil {
		return histSource{}, err
	}
	c := hub.NewSiteClient(t.URL, t.Token)
	return histSource{
		Hist:   hist,
		Prices: in.Prices,
		Kpis: func(date string) (solar.DayKpis, bool) {
			k, err := c.Kpis(ctx, date)
			if err != nil {
				return solar.DayKpis{}, false
			}
			return k, true
		},
		Series: func(date string) (solar.DaySeries, bool) {
			s, err := c.Day(ctx, date)
			if err != nil {
				return solar.DaySeries{}, false
			}
			return s, true
		},
	}, nil
}

// handleHubSiteHeat answers the two heatmap endpoints of a detail view: the
// series switch and the day chip. Both exist per site because otherwise the
// page would ask the hub, which holds no readings of its own.
func (u *UI) handleHubSiteHeat(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	key, sub := splitSitePath(r.URL.Path)

	t, err := u.resolveHubSite(key)
	if err != nil {
		http.Error(w, "instalación desconocida", http.StatusNotFound)
		return
	}

	if sub == "/ui/heat-day" {
		dt, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("date"), time.Local)
		if err != nil {
			http.Error(w, "bad date", http.StatusBadRequest)
			return
		}
		src, err := u.remoteDaySource(r.Context(), t)
		if err != nil {
			http.Error(w, "instalación no disponible", http.StatusBadGateway)
			return
		}
		pop := buildHeatPop(lang, histNav("/hub/"+siteKey(t)), newPalette(), startOfDay(dt), src)
		gen := datastar.NewSSE(w, r)
		_ = gen.PatchElementTempl(heatPopContent(pop), datastar.WithSelectorID("heat-pop"), datastar.WithModeInner())
		return
	}

	// Series switch: remember the choice like the local page does and repaint
	// the card with the year of this installation.
	metric := parseHeatMetric(r.URL.Query().Get("metric"))
	http.SetCookie(w, &http.Cookie{
		Name: heatMetricCookie, Value: string(metric), Path: "/",
		MaxAge: 365 * 24 * 3600, SameSite: http.SameSiteLaxMode,
	})
	src, err := u.remoteHistSource(r.Context(), t)
	if err != nil {
		http.Error(w, "instalación no disponible", http.StatusBadGateway)
		return
	}
	q := r.URL.Query()
	q.Set("hm", string(metric))
	q.Set("period", string(PeriodAno))
	r2 := r.Clone(r.Context())
	r2.URL.RawQuery = q.Encode()

	p := u.siteProps(r, userID, t, "/history")
	v := buildHistorico(lang, p, newPalette(), histQueryFrom(r2, startOfDay(time.Now())), src)
	gen := datastar.NewSSE(w, r)
	_ = gen.PatchElementTempl(historicoHeatCard(v), datastar.WithSelectorID("heat-slot"), datastar.WithModeInner())
}

// remoteDaySource reads single days of an installation, without pulling its
// whole history down for a hover chip.
func (u *UI) remoteDaySource(ctx context.Context, t hub.Target) (histSource, error) {
	if t.IsPush() {
		return histSource{}, errHubSitePushOnly
	}
	c := hub.NewSiteClient(t.URL, t.Token)
	in, err := c.Install(ctx)
	if err != nil {
		return histSource{}, err
	}
	return histSource{
		Prices: in.Prices,
		Kpis: func(date string) (solar.DayKpis, bool) {
			k, err := c.Kpis(ctx, date)
			if err != nil {
				return solar.DayKpis{}, false
			}
			return k, true
		},
	}, nil
}

// handleHubSiteStream serves GET /hub/{site}/stream: the same signal patches
// the installation pushes locally, polled from the site over the network.
func (u *UI) handleHubSiteStream(w http.ResponseWriter, r *http.Request) {
	key, _ := splitSitePath(r.URL.Path)
	t, err := u.resolveHubSite(key)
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
		sig := dashboardSignals(lang, m)
		delete(sig, "chart") // UI state seeded by the page, not by the stream
		return gen.MarshalAndPatchSignals(sig) == nil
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
func (u *UI) renderHubSiteError(w http.ResponseWriter, r *http.Request, lang string, t hub.Target, cause error) {
	userID, _ := auth.UserIDFrom(r.Context())
	p := u.baseProps(r, userID, "/hub", lang)
	p.Title = T(lang, "hub.siteUnavailable")
	p.HubOn = true

	// The switcher stays on this page too: when one installation is down, the
	// natural next move is looking at another, not going back to the board.
	// SiteBase is left empty on purpose, because this page belongs to no
	// installation: the menu is the hub's own.
	if t.ID != "" {
		p.SiteName = t.Name
		p.SiteSwitch = u.siteSwitch(t, "")
	}

	v := hubSiteErrorView{pageProps: p, SiteName: t.Name, RetryHref: r.URL.RequestURI()}
	v.LastSeen, v.LastRows = u.lastKnownOf(lang, t)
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
	case errors.Is(cause, errHubSiteNoCharger):
		v.Headline = T(lang, "hub.siteNoCharger")
		v.Detail = T(lang, "hub.siteNoChargerDetail")
		status = http.StatusNotFound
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

// lastKnownOf reports what the board last read from an installation, so a
// detail page that cannot reach it can still say what it knew and when. It
// asks nothing over the network: if the hub never got an answer, the page
// simply does not claim one.
func (u *UI) lastKnownOf(lang string, t hub.Target) (string, []hubSiteLastRow) {
	if u.Board == nil || t.ID == "" {
		return "", nil
	}
	sum, at, ok := u.Board.LastGood(t.ID)
	if !ok || sum == nil || at.IsZero() {
		return "", nil
	}
	seen := T(lang, "hub.siteLastSeenAt", map[string]string{
		"time": at.Format("15:04"),
		"age":  fmtAgo(lang, time.Since(at)),
	})
	var rows []hubSiteLastRow
	if sum.Today != nil {
		rows = append(rows,
			hubSiteLastRow{Label: T(lang, "common.production"), Value: fmtEnergy(lang, sum.Today.ProductionKwh) + " kWh"},
			hubSiteLastRow{Label: T(lang, "common.consumption"), Value: fmtEnergy(lang, sum.Today.ConsumptionKwh) + " kWh"},
		)
	}
	if sum.Live != nil {
		rows = append(rows, hubSiteLastRow{
			Label: T(lang, "hub.siteLastPower"),
			Value: fmtKwVal(lang, sum.Live.ProductionKw) + " kW",
		})
	}
	return seen, rows
}

// fmtAgo renders how long ago something happened, in the coarsest unit that
// still says something useful.
func fmtAgo(lang string, d time.Duration) string {
	switch {
	case d < time.Minute:
		return T(lang, "hub.siteAgoNow")
	case d < time.Hour:
		return T(lang, "hub.siteAgoMin", map[string]string{"n": fmtInt(lang, d.Minutes())})
	case d < 24*time.Hour:
		return T(lang, "hub.siteAgoHour", map[string]string{"n": fmtInt(lang, d.Hours())})
	default:
		return T(lang, "hub.siteAgoDay", map[string]string{"n": fmtInt(lang, d.Hours()/24)})
	}
}
