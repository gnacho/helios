package web

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/auth"
	"helios-server/internal/hub"
	"helios-server/internal/solar"
)

// /hub is the aggregated view: one card per installation, painted from what
// each of them reports. Nothing is stored, so a restart starts with an empty
// board that refills on the next request.

type hubCardView struct {
	ID   string
	Name string
	URL  string
	// Detail is the hub's own page for this installation, empty when the hub
	// cannot read it (a push site has no token to query with).
	Detail     string
	IsPush     bool
	Color      string
	State      string
	StateClass string
	Error      string
	Version    string

	HasToday   bool
	Today      hub.Day
	Live       *hub.Live
	D7         hub.Window
	D30        hub.Window
	Spark      hubSpark
	Day        DayChartModel
	HasDay     bool
	LastUpdate string

	// Flow is the installation's live energy flow, the diagram its own
	// panel draws; FlowView carries the node texts that diagram reads.
	Flow     flowModel
	FlowView dashboardView
}

// hubFlowLive turns the live block of a summary into the reading the flow
// diagram expects. A site whose Home Assistant is down reports zeros, which
// must not be drawn as a measured standstill, so it gets no reading at all.
func hubFlowLive(l *hub.Live) *solar.LiveData {
	if l == nil || !l.HaOnline {
		return nil
	}
	return &solar.LiveData{
		Production:   l.ProductionKw,
		Consumption:  l.ConsumptionKw,
		Grid:         l.GridKw,
		BatteryPower: l.BatteryKw,
		Soc:          l.Soc,
		Connected:    true,
	}
}

// buildHubFlow builds the flow of one card. uid keeps its path ids apart from
// the other cards on the board.
func buildHubFlow(lang, uid string, l *hub.Live) (flowModel, dashboardView) {
	live := hubFlowLive(l)
	f := buildFlow(lang, live)
	f.UID = uid
	f.Static = true
	d := dashboardView{pageProps: pageProps{Lang: lang}, LiveConnected: live != nil}
	if live != nil {
		d.ProductionText = fmtKwVal(lang, live.Production)
		d.ConsumptionText = fmtKw(lang, live.Consumption)
	}
	return f, d
}

// hubDayTTL is how long the day series of an installation is reused. The series
// has one point every five minutes, so a minute of reuse cannot show anything
// older than the installation itself has.
const hubDayTTL = time.Minute

type hubDayEntry struct {
	at   time.Time
	date string
	pts  []solar.DayPoint
}

// hubDayCache is keyed by the installation address: two sites never share an
// entry and a changed address invalidates by itself.
var hubDayCache = struct {
	mu      sync.Mutex
	entries map[string]hubDayEntry
}{entries: map[string]hubDayEntry{}}

// hubDayPoints reads today's curve from one installation. A failure is not an
// error here: the board is an aggregate and a site that cannot answer keeps its
// figures, it just loses the chart.
func hubDayPoints(ctx context.Context, t hub.Target) []solar.DayPoint {
	today := solar.TodayStr()
	hubDayCache.mu.Lock()
	e, ok := hubDayCache.entries[t.URL]
	hubDayCache.mu.Unlock()
	if ok && e.date == today && time.Since(e.at) < hubDayTTL {
		return e.pts
	}
	s, err := hub.NewSiteClient(t.URL, t.Token).Day(ctx, today)
	if err != nil {
		return nil
	}
	hubDayCache.mu.Lock()
	hubDayCache.entries[t.URL] = hubDayEntry{at: time.Now(), date: today, pts: s.Points}
	hubDayCache.mu.Unlock()
	return s.Points
}

// hubDaySeries reads every installation at once. Doing it one after another
// would add up the timeouts of all of them, and the board would be as slow as
// the sum of its sites instead of as slow as the slowest one.
func hubDaySeries(ctx context.Context, cards []hub.Card) map[string][]solar.DayPoint {
	out := map[string][]solar.DayPoint{}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, c := range cards {
		if c.Target.IsPush() || c.Summary == nil {
			continue
		}
		wg.Add(1)
		go func(t hub.Target) {
			defer wg.Done()
			pts := hubDayPoints(ctx, t)
			if len(pts) == 0 {
				return
			}
			mu.Lock()
			out[t.ID] = pts
			mu.Unlock()
		}(c.Target)
	}
	wg.Wait()
	return out
}

// hubBoardSignals declares the series the board's charts read. The chart binds
// each series to $chart.total and $chart.consumo, which on an installation come
// with its dashboard signals; the board has to declare them itself or every
// series would be bound to a signal that does not exist. They are the defaults
// of the panel: production and consumption on, inverters off (the board does
// not draw them, so it does not declare them either).
func hubBoardSignals() string { return `{"chart":{"total":true,"consumo":true,"bateria":false}}` }

// nowMinLocal is the minute of the day the "now" marker is drawn at. The board
// has no live reading of its own to take it from, and an installation reporting
// from another timezone would need the contract to carry it.
func nowMinLocal() int {
	n := time.Now()
	return n.Hour()*60 + n.Minute()
}

// hubSpark is the small chart each installation shows on the board, the same
// production-against-consumption reading as the app's own panel but drawn from
// what already travels in the contract: the daily points of the 7-day window.
// Nothing new is asked of the installation.
type hubSpark struct {
	Has      bool
	Days     int
	ProdPath string
	ConsPath string
	// PeakKwh is the top of the scale, which the two curves share. Scaling
	// each one to its own maximum would draw a site that barely produces the
	// same as one that covers everything it spends.
	PeakKwh float64
}

// Las medidas del viewBox. El SVG se estira al ancho de su columna.
const hubSparkW, hubSparkH = 220.0, 72.0

// fmtWindowEnergy prints the energy of a window, or a dash when the window has
// no days on record. A freshly installed site has nothing to average yet, and
// printing 0,0 there reads as "this roof produces nothing", right next to a
// live chart showing it producing: the two statements contradicted each other
// on the same card.
func fmtWindowEnergy(lang string, w hub.Window) string {
	if w.DaysWithData == 0 {
		return "-"
	}
	return fmtEnergy(lang, w.ProductionKwh)
}

func buildHubSpark(w hub.Window) hubSpark {
	if len(w.Daily) < 2 {
		return hubSpark{}
	}
	prod := make([]float64, len(w.Daily))
	cons := make([]float64, len(w.Daily))
	peak := 0.0
	for i, p := range w.Daily {
		prod[i], cons[i] = p.ProductionKwh, p.ConsumptionKwh
		peak = math.Max(peak, math.Max(p.ProductionKwh, p.ConsumptionKwh))
	}
	if peak <= 0 {
		// Días a cero son un dato: la tarjeta dice que no hay nada que pintar
		// en vez de dibujar dos rectas pegadas al suelo que parecen una avería.
		return hubSpark{}
	}
	return hubSpark{
		Has:      true,
		Days:     len(w.Daily),
		ProdPath: sparkArea(prod, peak, hubSparkW, hubSparkH),
		ConsPath: sparkLine(cons, peak, hubSparkW, hubSparkH),
		PeakKwh:  roundTo(peak, 1),
	}
}

// sparkPoints projects a series onto the viewBox against a scale given from
// outside, which is what lets two series share it.
func sparkPoints(values []float64, peak, w, h float64) []cpoint {
	if peak <= 0 {
		peak = 1
	}
	pts := make([]cpoint, len(values))
	for i, v := range values {
		x := 2 + float64(i)/(float64(len(values))-1)*(w-4)
		y := 2 + (1-v/peak)*(h-4)
		pts[i] = cpoint{x, y}
	}
	return pts
}

// monotoneLine, not monotonePath: the latter cuts the stroke wherever two
// points are further apart in x than one five-minute sample, which is right
// for the intraday curves and useless here. With one point per day it emitted
// nothing but MoveTo commands and the curve simply did not show.
func sparkLine(values []float64, peak, w, h float64) string {
	if len(values) < 2 {
		return ""
	}
	return monotoneLine(sparkPoints(values, peak, w, h))
}

func sparkArea(values []float64, peak, w, h float64) string {
	if len(values) < 2 {
		return ""
	}
	pts := sparkPoints(values, peak, w, h)
	base := h - 2
	return fmt.Sprintf("%s L %.2f %.2f L %.2f %.2f Z",
		monotoneLine(pts), pts[len(pts)-1].x, base, pts[0].x, base)
}

type hubView struct {
	pageProps
	IsAdmin   bool
	Cards     []hubCardView
	Empty     bool
	Sites     []hub.SiteView
	Totals    hub.Day
	TotalsD7  hub.Window
	TotalsD30 hub.Window
	HasToday  int
	Missing   int
	Saved     bool
	Deleted   bool
	TestMsg   string
	TestFail  string
	Error     string

	// PushToken is shown once, right after it is issued: only its hash is
	// stored, so there is no second chance to read it.
	PushToken   string
	PushSiteID  string
	PushSiteURL string
}

func (u *UI) handleHub(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	p := u.baseProps(r, userID, "/hub", "")
	p.Title = T(lang, "hub.title")
	p.HubOn = true

	v := hubView{pageProps: p, IsAdmin: u.isAdmin(userID)}

	var cards []hub.Card
	if u.HubSites != nil && u.Board != nil {
		targets, err := u.HubSites.Targets()
		if err != nil {
			v.Error = err.Error()
		} else {
			cards = u.Board.Snapshot(r.Context(), targets)
		}
	}
	v.Empty = len(cards) == 0
	days := hubDaySeries(r.Context(), cards)
	for _, c := range cards {
		card := hubCardView{
			ID: c.Target.ID, Name: c.Target.Name, URL: c.Target.LinkURL(),
			IsPush: c.Target.IsPush(),
			Color:  c.Target.Color, State: c.State, Error: c.Err,
		}
		if !c.Target.IsPush() {
			card.Detail = "/hub/" + siteKey(c.Target)
		}
		switch c.State {
		case hub.StateOK:
			card.StateClass = "bg-emerald-500/10 text-emerald-500"
		case hub.StateStale:
			card.StateClass = "bg-amber-500/10 text-amber-500"
		default:
			card.StateClass = "bg-red-500/10 text-red-500"
		}
		if c.State != hub.StateOK {
			v.Missing++
		}
		if c.Summary != nil {
			card.Version = c.Summary.Site.Version
			if card.Name == "" {
				card.Name = c.Summary.Site.Name
			}
			card.Live = c.Summary.Live
			card.Flow, card.FlowView = buildHubFlow(lang, "-"+c.Target.ID, c.Summary.Live)
			card.D7 = c.Summary.WindowFor("7")
			card.D30 = c.Summary.WindowFor("30")
			card.Spark = buildHubSpark(card.D7)
			// The same chart the installation's own panel draws, built
			// from its own series: no inverter curves, which on the panel
			// start switched off anyway, so what is shown here is exactly
			// its default reading.
			if pts := days[c.Target.ID]; len(pts) > 0 {
				card.Day = buildDayChartIn(geomHubCard, lang, pts, nowMinLocal(), nil, nil, false)
				card.Day.UID = "-" + c.Target.ID
				card.HasDay = true
			}
			if c.Summary.Today != nil {
				card.HasToday = true
				card.Today = *c.Summary.Today
				v.HasToday++
				v.Totals.ProductionKwh += card.Today.ProductionKwh
				v.Totals.ConsumptionKwh += card.Today.ConsumptionKwh
				v.Totals.GridImportKwh += card.Today.GridImportKwh
				v.Totals.GridExportKwh += card.Today.GridExportKwh
			}
			v.TotalsD7.ProductionKwh += card.D7.ProductionKwh
			v.TotalsD7.ConsumptionKwh += card.D7.ConsumptionKwh
			v.TotalsD30.ProductionKwh += card.D30.ProductionKwh
			v.TotalsD30.ConsumptionKwh += card.D30.ConsumptionKwh
			// Without the days the sum is a window "with no data" and the
			// Total block printed a dash (#372). The total covers as many days
			// as the site that has the most.
			v.TotalsD7.DaysWithData = max(v.TotalsD7.DaysWithData, card.D7.DaysWithData)
			v.TotalsD30.DaysWithData = max(v.TotalsD30.DaysWithData, card.D30.DaysWithData)
		}
		if !c.FetchedAt.IsZero() {
			card.LastUpdate = c.FetchedAt.Format("15:04")
		}
		v.Cards = append(v.Cards, card)
	}
	v.Totals.ProductionKwh = roundTo(v.Totals.ProductionKwh, 2)
	v.Totals.ConsumptionKwh = roundTo(v.Totals.ConsumptionKwh, 2)
	v.Totals.GridImportKwh = roundTo(v.Totals.GridImportKwh, 2)
	v.Totals.GridExportKwh = roundTo(v.Totals.GridExportKwh, 2)
	v.TotalsD7.ProductionKwh = roundTo(v.TotalsD7.ProductionKwh, 2)
	v.TotalsD7.ConsumptionKwh = roundTo(v.TotalsD7.ConsumptionKwh, 2)
	v.TotalsD30.ProductionKwh = roundTo(v.TotalsD30.ProductionKwh, 2)
	v.TotalsD30.ConsumptionKwh = roundTo(v.TotalsD30.ConsumptionKwh, 2)

	_ = HubPage(v).Render(r.Context(), w)
}

// handleHubBoardPatch serves GET /hub/ui/board: el propio tablero se pide su
// fragmento cada 30 s para que las cifras no se queden congeladas hasta
// recargar (#436). Reutiliza handleHub para que el parche pinte exactamente lo
// mismo que la carga inicial.
func (u *UI) handleHubBoardPatch(w http.ResponseWriter, r *http.Request) {
	u.patchPanel(w, r, "/hub", "hub-board", u.handleHub)
}

func (u *UI) handleHubSites(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if !u.isAdmin(userID) {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	_ = HubSitesPage(u.sitesView(r, userID)).Render(r.Context(), w)
}

// sitesView builds the installations page, shared by the plain listing and by
// the answer that shows a freshly issued push token.
func (u *UI) sitesView(r *http.Request, userID string) hubView {
	lang := u.userLang(userID)
	p := u.baseProps(r, userID, "/hub", "")
	p.Title = T(lang, "hub.sitesTitle")

	v := hubView{pageProps: p, IsAdmin: true, Saved: r.URL.Query().Get("saved") == "1", Deleted: r.URL.Query().Get("deleted") == "1"}
	if u.HubSites != nil {
		sites, err := u.HubSites.List()
		if err != nil {
			v.Error = err.Error()
		} else {
			v.Sites = sites
		}
	}
	switch r.URL.Query().Get("test") {
	case "ok":
		v.TestMsg = r.URL.Query().Get("detail")
	case "fail":
		v.TestFail = r.URL.Query().Get("detail")
	}
	return v
}

func (u *UI) handleHubSiteCreate(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if !u.isAdmin(userID) || u.HubSites == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	_, err := u.HubSites.Create(hub.SaveInput{
		Name:    r.PostFormValue("name"),
		URL:     r.PostFormValue("url"),
		Token:   r.PostFormValue("token"),
		Color:   r.PostFormValue("color"),
		Mode:    r.PostFormValue("mode"),
		Enabled: r.PostFormValue("enabled") == "on",
	})
	if err != nil {
		http.Redirect(w, r, "/hub/sites?test=fail&detail="+queryEscape(err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/hub/sites?saved=1", http.StatusFound)
}

// handleHubSitePushToken issues a push credential and renders the page with it
// in plain text, once. It does not redirect on purpose: a secret has no
// business travelling in a URL, where it would end up in logs and history.
func (u *UI) handleHubSitePushToken(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if !u.isAdmin(userID) || u.HubSites == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	id := chi.URLParam(r, "id")
	token, err := u.HubSites.IssuePushToken(id)
	if err != nil {
		http.Redirect(w, r, "/hub/sites?test=fail&detail="+queryEscape(err.Error()), http.StatusFound)
		return
	}
	username, actorID, _ := u.currentUserActor(r)
	_ = u.DB.Audit(username, actorID, "hub.site.push_token", map[string]string{"id": id})

	v := u.sitesView(r, userID)
	v.PushToken = token
	v.PushSiteID = id
	v.PushSiteURL = hubPushEndpoint(r)
	_ = HubSitesPage(v).Render(r.Context(), w)
}

// hubPushEndpoint is the address an installation has to post to, built from the
// request so the hint matches however this hub is published.
func hubPushEndpoint(r *http.Request) string {
	scheme := "https"
	if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "http"
	}
	host := r.Host
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" {
		host = fwd
	}
	return scheme + "://" + host
}

func (u *UI) handleHubSiteUpdate(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if !u.isAdmin(userID) || u.HubSites == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	site, err := u.HubSites.Update(chi.URLParam(r, "id"), hub.SaveInput{
		Name:    r.PostFormValue("name"),
		URL:     r.PostFormValue("url"),
		Token:   r.PostFormValue("token"),
		Color:   r.PostFormValue("color"),
		Mode:    r.PostFormValue("mode"),
		Enabled: r.PostFormValue("enabled") == "on",
	})
	if err != nil {
		http.Redirect(w, r, "/hub/sites?test=fail&detail="+queryEscape(err.Error()), http.StatusFound)
		return
	}
	if !site.IsPush() && u.Board != nil {
		u.Board.ForgetPush(site.ID)
	}
	http.Redirect(w, r, "/hub/sites?saved=1", http.StatusFound)
}

func (u *UI) handleHubSiteDelete(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if !u.isAdmin(userID) || u.HubSites == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	id := chi.URLParam(r, "id")
	if err := u.HubSites.Delete(id); err != nil {
		http.Redirect(w, r, "/hub/sites?test=fail&detail="+queryEscape(err.Error()), http.StatusFound)
		return
	}
	if u.Board != nil {
		u.Board.ForgetPush(id)
	}
	http.Redirect(w, r, "/hub/sites?deleted=1", http.StatusFound)
}

// handleHubSiteTest asks one installation for its summary and reports back
// through the URL, so the page stays a plain form with a redirect.
func (u *UI) handleHubSiteTest(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if !u.isAdmin(userID) || u.HubSites == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	id := chi.URLParam(r, "id")
	// A push installation is not called: the check is whether its last message
	// arrived and how long ago.
	if site, err := u.HubSites.Get(id); err == nil && site != nil && site.IsPush() {
		at, ok := u.Board.LastPush(id)
		if !ok {
			http.Redirect(w, r, "/hub/sites?test=fail&detail="+queryEscape("sin datos enviados por la instalación"), http.StatusFound)
			return
		}
		detail := at.Format("15:04:05") + " (" + time.Since(at).Round(time.Second).String() + ")"
		http.Redirect(w, r, "/hub/sites?test=ok&detail="+queryEscape(detail), http.StatusFound)
		return
	}
	url, token, err := u.HubSites.Credentials(id)
	if err != nil {
		http.Redirect(w, r, "/hub/sites?test=fail&detail="+queryEscape(err.Error()), http.StatusFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	sum, err := hub.Fetch(ctx, nil, url, token)
	if err != nil {
		http.Redirect(w, r, "/hub/sites?test=fail&detail="+queryEscape(err.Error()), http.StatusFound)
		return
	}
	detail := sum.Site.Name + " (" + sum.Site.Version + ")"
	http.Redirect(w, r, "/hub/sites?test=ok&detail="+queryEscape(detail), http.StatusFound)
}

func (u *UI) isAdmin(userID string) bool {
	if userID == "" {
		return false
	}
	usr, err := u.DB.GetUserByID(userID)
	return err == nil && usr != nil && usr.Role == "admin"
}

func roundTo(v float64, digits int) float64 {
	f := math.Pow(10, float64(digits))
	return math.Round(v*f) / f
}

func queryEscape(s string) string { return url.QueryEscape(s) }
