package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	langpkg "helios-server/internal/lang"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/starfederation/datastar-go/datastar"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/hub"
	"helios-server/internal/install"
	"helios-server/internal/push"
	"helios-server/internal/solar"
	"helios-server/internal/sse"
	"helios-server/internal/version"
)

//go:embed assets
var assetsEmbed embed.FS

// assetVersion is a short hash of the CSS and JS we ship. It travels in the
// query string (?v=...) because the files have a fixed name and are cached:
// without it, a change in the stylesheet could take minutes to show up.
var assetVersion = func() string {
	h := sha256.New()
	for _, name := range []string{"assets/css/app.build.css", "assets/js/gestures.js", "assets/js/datastar.js"} {
		if b, err := assetsEmbed.ReadFile(name); err == nil {
			h.Write(b)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}()

const (
	themeCookie      = "helios_theme"
	heatMetricCookie = "helios_heat_metric"
	accentCookie     = "helios_accent"
	densityCookie    = "helios_density"
	motionCookie     = "helios_motion"
)

type navItem struct {
	Path string
	Key  string
}

// navItems is the shared page registry; each entry becomes a route in Mount.
var navItems = []navItem{
	{"/", "nav.dashboard"},
	{"/inverters", "nav.inversores"},
	{"/battery", "nav.bateria"},
	{"/history", "nav.historico"},
	{"/charger", "nav.cargador"},
	{"/settings", "nav.ajustes"},
}

// pageProps carries everything a page render needs.
type pageProps struct {
	Lang    string
	Theme   string
	Version string
	Path    string
	// NavDir is the mobile slide direction of this full-page navigation:
	// "forward" | "back" | "" (see navDirFrom).
	NavDir string
	Title  string
	Error  string
	Next   string
	// DemoUser / DemoPass prefill the login form on a public demo (#415).
	DemoUser string
	DemoPass string
	// LoginUser / LoginPass carry what the visitor typed when the sign-in
	// fails or the IP is rate limited, so the form does not clear them (#432).
	LoginUser string
	LoginPass string

	Username string
	// IsAdmin gates the admin-only entries of the shell (the hub's user menu).
	IsAdmin    bool
	Collapsed  bool
	ChargerOn  bool
	BydOn      bool
	HubOn      bool
	HubOnly    bool // this instance is a hub: HELIOS_MODE=hub
	DateText   string
	InvCount   []string
	BatKwh     float64 // installed battery capacity (0 = no battery)
	Town       string  // install location without the province
	Alerts     []solar.LiveAlert
	AlertLevel string // "critical" | "warning" | "info" | ""
	AlertCount int
	AssetVer   string // content hash for /assets URLs

	// StreamURL is where the live pages subscribe for signal patches. An
	// installation streams its own figures from /ui/stream; a hub showing a
	// remote installation points this at that site's relay instead, so the
	// same page stays live without ever reading the hub's empty data.
	StreamURL string

	// SiteName labels the installation being shown when it is not this one
	// (hub detail pages); empty on an installation's own pages.
	SiteName string
	// SiteBase prefixes the in-page links of a hub detail view, so the page
	// navigates inside the hub instead of jumping to the local routes.
	SiteBase string
	// SiteSwitch lists every installation of this hub while one of them is
	// being shown, each one pointing at the page the reader is already on, so
	// comparing two installations is one click and not a trip to the board.
	SiteSwitch []siteSwitchItem
	// SiteCharger marks an installation with an active charger: the menu of its
	// detail view offers the charger page only then.
	SiteCharger bool

	// Per-device appearance prefs (cookies, like the React localStorage).
	AccentName   string // naranja|verde|azul|violeta
	AccentRGB    string // "" = brand orange
	Density      string // "comfortable" | "compact"
	ReduceMotion bool
}

// BrandName is what this instance calls itself. To the person looking at it, a
// hub is a different product: it aggregates installations and has none of its
// own, so it must not present itself as the installation app.
func (p pageProps) BrandName() string {
	if p.HubOnly {
		return T(p.Lang, "common.hubName")
	}
	return T(p.Lang, "common.appName")
}

// Tagline es la línea bajo la marca en la barra lateral. El hub no lleva
// coletilla: su nombre ya dice lo que es (#442).
func (p pageProps) Tagline() string {
	if p.HubOnly {
		return ""
	}
	return T(p.Lang, "common.tagline")
}

// DocTitle is the browser title. A hub names itself there, so a window or a
// bookmark is not mistaken for an installation. An installation keeps the bare
// page name it has always had.
func (p pageProps) DocTitle() string {
	if p.HubOnly && p.Title != "" && p.Title != p.BrandName() {
		return p.Title + " · " + p.BrandName()
	}
	if p.HubOnly {
		return p.BrandName()
	}
	return p.Title
}

// LoginSubtitle is the line under the brand on the sign-in page.
func (p pageProps) LoginSubtitle() string {
	if p.HubOnly {
		return T(p.Lang, "login.hubSubtitle")
	}
	return T(p.Lang, "login.subtitle")
}

// UI serves the templ pages. Root files (favicon, PWA manifest, service
// worker, icons) travel embedded in the binary, so a deployment needs no
// static directory. Ext/ExtHA give the pages access to the charger services
// in process (day curve + history); prices are the configured energy prices,
// replaced as a whole when they are saved because requests read them meanwhile.
// DataDir feeds the update-progress state of the Ajustes page; Push the VAPID
// config.
type UI struct {
	Auth     *auth.Auth
	DB       *db.DB
	Solar    *solar.Solar
	HA       solar.HAReader
	Install  *install.Store
	ExtStore *extensions.Store
	Ext      *extensions.Ext
	ExtHA    extensions.HA
	prices   atomic.Pointer[solar.PriceConfig]
	Hub      *sse.Hub
	HubSites *hub.Registry
	Board    *hub.Board
	// HubMode hides every installation page: the instance only aggregates.
	HubMode bool
	// DemoUser / DemoPass: public demo credentials shown on the login page
	// (#415). Empty on a normal installation.
	DemoUser string
	DemoPass string
	DataDir  string
	Push     *push.Service
	assets   http.Handler
}

func New(a *auth.Auth, database *db.DB, sol *solar.Solar, ha solar.HAReader, installStore *install.Store, extStore *extensions.Store, ext *extensions.Ext, extHA extensions.HA, prices solar.PriceConfig, hub *sse.Hub) *UI {
	sub, err := fs.Sub(assetsEmbed, "assets")
	if err != nil {
		panic("web: assets subtree: " + err.Error())
	}
	u := &UI{
		Auth:     a,
		DB:       database,
		Solar:    sol,
		HA:       ha,
		Install:  installStore,
		ExtStore: extStore,
		Ext:      ext,
		ExtHA:    extHA,
		Hub:      hub,
		assets:   http.StripPrefix("/assets/", http.FileServer(http.FS(sub))),
	}
	u.prices.Store(&prices)
	return u
}

// Prices returns the energy prices in use, the last ones saved.
func (u *UI) Prices() solar.PriceConfig {
	if p := u.prices.Load(); p != nil {
		return *p
	}
	return solar.PriceConfig{}
}

// Mount registers the page routes on the API router. JSON routes already
// registered keep working: this only adds HTML routes.
// navLog registra cada peticion de la UI (ruta, estado, duracion, agente y si
// el navegador revalida) cuando HELIOS_NAV_LOG esta activo. Sirve para
// diagnosticar problemas de pintado en un navegador concreto desde el servidor.
func navLog(next http.Handler) http.Handler {
	if os.Getenv("HELIOS_NAV_LOG") == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.Method == http.MethodGet {
			ua := r.UserAgent()
			if i := strings.Index(ua, ")"); i > 0 && i < 60 {
				ua = ua[:i+1]
			}
			log.Printf("[nav] %s %d %s mode=%s inm=%t ua=%q",
				logSafeValue(r.URL.Path), rec.status, time.Since(start).Round(time.Millisecond),
				logSafeValue(r.Header.Get("Sec-Fetch-Mode")), r.Header.Get("If-None-Match") != "", logSafeValue(ua))
		}
	})
}

// statusRecorder guarda el codigo de estado para el log de navegacion.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// navPatchExpr is the Datastar expression that navigates without reloading the
// document: it updates the URL, scrolls to the top and asks for the fragments
// (content, page head and menu state). Over the network a full navigation waits
// a round trip with a blank viewport in Firefox (measured: 114 ms TTFB to the
// public domain); patching removes that wait and keeps the shell untouched.
func navPatchExpr(path string) string {
	// El pushState solo si la URL cambia: al volver con atras/adelante la ruta
	// ya es la destino y un pushState ahi romperia la historia del navegador.
	return "if (location.pathname !== '" + path + "') { history.pushState({}, '', '" + path +
		"'); } window.scrollTo(0, 0); @get('/ui/nav?path=" + url.QueryEscape(path) + "')"
}

// dayChartWithBase is how the repainted day curve keeps asking the installation
// it belongs to instead of the hub, which has no curve.
func dayChartWithBase(c DayChartModel, base string) DayChartModel {
	c.Base = base
	return c
}

// pageHandlers maps the navigable paths to the handler that renders the page.
func (u *UI) pageHandler(path string) http.HandlerFunc {
	// The guard that keeps a hub from serving installation pages sits on the
	// routes, and /ui/nav calls the handler directly, so without this a patch
	// to "/" painted the hub's own empty dashboard (and its /ui/stream, which
	// a hub answers with 503) inside the frame of the page you came from.
	if u.HubMode && !hubAllowedPath(path) {
		return nil
	}
	// Hub detail pages are navigable too, and the menu patches through
	// /ui/nav like everywhere else. Their handlers read the installation from
	// the path, which is exactly what the nav patch rewrites.
	if key, sub := splitSitePath(path); key != "" && key != "sites" {
		switch sub {
		case "/":
			return u.handleHubSiteDashboard
		case "/battery":
			return u.handleHubSiteBateria
		case "/history":
			return u.handleHubSiteHistorico
		case "/inverters":
			return u.handleHubSiteInversores
		case "/inverters/history":
			return u.handleHubSiteInvHistorico
		case "/charger":
			return u.handleHubSiteCargador
		case "/settings":
			return u.handleHubSiteAjustes
		}
		return nil
	}
	switch path {
	case "/":
		return u.handleDashboard
	case "/inverters":
		return u.handleInversores
	case "/inverters/history":
		return u.handleInversoresHistorico
	case "/battery":
		return u.handleBateria
	case "/history":
		return u.handleHistorico
	case "/charger":
		return u.handleCargador
	case "/car":
		return u.handleCoche
	case "/settings":
		return u.handleAjustes
	case "/hub":
		// The board was missing here, so clicking "Hub" in the menu pushed the
		// URL and then got a 400 from this very function: the address said
		// /hub and the page still showed the one you were leaving.
		return u.handleHub
	}
	return nil
}

// fragment returns the HTML between two markers of a rendered page.
func fragment(html, name string) string {
	open := "<!--#" + name + "-->"
	close := "<!--/#" + name + "-->"
	i := strings.Index(html, open)
	if i < 0 {
		return ""
	}
	j := strings.Index(html[i:], close)
	if j < 0 {
		return ""
	}
	return html[i+len(open) : i+j]
}

// handleNavPatch renders the target page and patches only the regions that
// change: the content, the page head and the menu state. The shell (logo,
// sidebar frame, top bar) is never re-created.
func (u *UI) handleNavPatch(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("path")
	// A page loaded before the English paths (#384) still navigates with the
	// old ones.
	if p, ok := legacyPath(target); ok {
		target = p
	}
	handler := u.pageHandler(target)
	if handler == nil {
		http.Error(w, "ruta desconocida", http.StatusBadRequest)
		return
	}
	// La pagina se renderiza con su propia ruta: de ahi salen el titulo y el
	// elemento activo del menu.
	r2 := r.Clone(r.Context())
	r2.URL.Path = target
	r2.URL.RawQuery = ""
	rec := httptest.NewRecorder()
	handler(rec, r2)
	if rec.Code != http.StatusOK {
		http.Error(w, "error al renderizar", http.StatusInternalServerError)
		return
	}
	u.patchRegions(w, r, rec.Body.String(), true)
}

// patchRegions sends the marked chrome regions of a rendered page as a Datastar
// patch stream. Navigation and the shell toggles (#272) share it. En
// navegacion el shell se parchea primero y #page al final con view transition:
// la barra lateral se queda quieta y solo anima el contenido (#444).
func (u *UI) patchRegions(w http.ResponseWriter, r *http.Request, html string, animate bool) {
	gen := datastar.NewSSE(w, r)
	for _, region := range []string{"page-head", "header-mobile", "nav-primary", "nav-rail", "nav-bottom", "page"} {
		body := fragment(html, region)
		if body == "" {
			continue
		}
		var err error
		if region == "page" && animate {
			err = gen.PatchElementTempl(templ.Raw(body), datastar.WithSelectorID(region), datastar.WithModeInner(), datastar.WithViewTransitions())
		} else {
			err = gen.PatchElementTempl(templ.Raw(body), datastar.WithSelectorID(region), datastar.WithModeInner())
		}
		if err != nil {
			return
		}
	}
}

// patchPanel re-renders a page with its own query and patches one marked
// region of it: the shell and everything that does not change stay untouched.
func (u *UI) patchPanel(w http.ResponseWriter, r *http.Request, path, marker string, handler http.HandlerFunc) {
	r2 := r.Clone(r.Context())
	r2.URL.Path = path
	rec := httptest.NewRecorder()
	handler(rec, r2)
	if rec.Code != http.StatusOK {
		http.Error(w, "error al renderizar", http.StatusInternalServerError)
		return
	}
	body := fragment(rec.Body.String(), marker)
	if body == "" {
		http.Error(w, "panel desconocido", http.StatusInternalServerError)
		return
	}
	gen := datastar.NewSSE(w, r)
	_ = gen.PatchElementTempl(templ.Raw(body), datastar.WithSelectorID(marker), datastar.WithModeInner())
}

// handleChgPatch swaps the active charger without reloading the page.
func (u *UI) handleChgPatch(w http.ResponseWriter, r *http.Request) {
	u.patchPanel(w, r, "/charger", "chg-body", u.handleCargador)
}

// handleInvPatch swaps the active inverter (or the comparison) in place.
func (u *UI) handleInvPatch(w http.ResponseWriter, r *http.Request) {
	u.patchPanel(w, r, "/inverters", "inv-body", u.handleInversores)
}

// pagerStyle places the mobile track on the i-th panel without JS: the panels
// are w-full, so translating -i*100% of the track width lands on panel i.
func pagerStyle(i int) string {
	if i <= 0 {
		return "transform: translate3d(0, 0, 0)"
	}
	return "transform: translate3d(-" + strconv.Itoa(i*100) + "%, 0, 0)"
}

// clickTab is the click expression of the "clone" tabs: it updates the URL and
// patches the panel instead of navigating. Enter on a link fires a click with
// detail 0, so keyboard activation keeps the plain navigation.
func clickTab(url, patch string) string {
	return "if (evt.detail === 0) { location.href = '" + jsQuote(url) + "'; return; } " +
		"history.pushState({}, '', '" + jsQuote(url) + "'); " + patch
}

// panelSwapClick swaps a page panel in place: the browser URL is pushed and the
// panel endpoint (which reads the same query) is patched. Links keep their href.
func panelSwapClick(pageURL, endpoint string) string {
	q := pageURL
	if i := strings.IndexByte(q, '#'); i >= 0 {
		q = q[:i]
	}
	if i := strings.IndexByte(q, '?'); i >= 0 {
		q = q[i:]
	} else {
		q = ""
	}
	return clickTab(pageURL, "@get('"+jsQuote(endpoint)+q+"')")
}

// chgPeriodSwapClick changes the charger history period without reloading.
// On a phone the swipe changes the charger without a render, so the tab is read
// from the address bar at click time: the href still carries the one that was
// active when the page was painted.
func chgPeriodSwapClick(base, u string) string {
	pu, err := url.Parse(u)
	if err != nil {
		return panelSwapClick(u, base+"/ui/chg")
	}
	q := pu.Query()
	q.Del("tab")
	prefix := ""
	if enc := q.Encode(); enc != "" {
		prefix = enc + "&"
	}
	prefix += "tab="
	return "var tab = new URLSearchParams(location.search).get('tab') || '';" +
		" history.pushState({}, '', '" + jsQuote(pu.Path+"?"+prefix) + "' + tab);" +
		" @get('" + jsQuote(base) + "/ui/chg?" + jsQuote(prefix) + "' + tab)"
}

func chgTabSwapClick(base, key string) string {
	return clickTab(base+"/charger?tab="+url.QueryEscape(key), "@get('"+jsQuote(base)+"/ui/chg?tab="+jsQuote(key)+"')")
}

func invTabSwapClick(base, key string) string {
	return clickTab(base+"/inverters?inv="+url.QueryEscape(key), "@get('"+base+"/ui/inv?inv="+jsQuote(key)+"')")
}

func noStorePrivate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// hubAllowedPath lists what a hub-only instance may serve. Everything else is
// an installation page and goes back to the board.
func hubAllowedPath(path string) bool {
	switch {
	case path == "/hub", strings.HasPrefix(path, "/hub/"):
		return true
	case path == "/settings", strings.HasPrefix(path, "/settings/"):
		return true
	case path == "/logout":
		return true
	case path == "/ui/nav", path == "/ui/municipios":
		return true
	}
	return false
}

// hubGuard keeps a hub instance from showing (or loading) installation pages.
func (u *UI) hubGuard(next http.Handler) http.Handler {
	if !u.HubMode {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hubAllowedPath(r.URL.Path) {
			http.Redirect(w, r, "/hub", http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (u *UI) Mount(parent chi.Router) {
	parent.Group(func(r chi.Router) {
		r.Use(noStorePrivate)
		u.mount(r)
	})
}

func (u *UI) mount(r chi.Router) {
	r.Get("/assets/*", navLog(http.HandlerFunc(u.handleAssets)).ServeHTTP)

	// Root files come from the embed too: the binary is self-contained.
	for _, name := range []string{
		"/favicon.svg", "/favicon-32.png", "/apple-touch-icon.png", "/helios-icon-dark.svg",
		"/pwa-icon-192.png", "/pwa-icon-512.png",
		"/sw.js", "/empty-solar.svg", "/offline.html",
	} {
		r.Get(name, u.handleRootFile)
	}
	// The manifest is the one root file that depends on the mode: an installed
	// hub must not claim to be the installation app.
	r.Get("/manifest.webmanifest", u.handleManifest)

	r.Get("/login", u.handleLoginPage)
	u.mountLegacySlugs(r)
	r.Post("/login", u.handleLoginSubmit)
	r.Post("/logout", u.handleLogout)
	r.Post("/theme", u.handleTheme)
	r.Post("/appearance", u.handleAppearance)
	r.Post("/sidebar", u.handleSidebarToggle)

	r.Group(func(r chi.Router) {
		r.Use(u.Auth.RequireAuthRedirect)
		r.Use(u.hubGuard)
		r.Get("/", u.handleDashboard)
		r.Get("/ui/stream", u.handleStream)
		r.Get("/ui/chg-curve", u.handleChgCurvePatch)
		r.Get("/ui/bat-charts", u.handleBatChartsPatch)
		r.Get("/ui/inv-charts", u.handleInvChartsPatch)
		r.Get("/ui/day-chart", u.handleDayChartPatch)
		r.Get("/ui/history", u.handleHistoricoPatch)
		r.Get("/ui/chg", u.handleChgPatch)
		r.Get("/ui/inv", u.handleInvPatch)
		r.Get("/ui/inv-historico", u.handleInvHistoryPatch)
		r.Get("/ui/heat", u.handleHeatMetric)
		r.Get("/ui/heat-day", u.handleHeatDay)
		r.Post("/ui/alerts/dismiss", u.handleAlertDismiss)
		r.Get("/ui/nav", navLog(http.HandlerFunc(u.handleNavPatch)).ServeHTTP)
		r.Get("/ui/municipios", u.handleMunicipios)

		r.Get("/inverters", u.handleInversores)
		r.Get("/inverters/history", u.handleInversoresHistorico)
		r.Get("/battery", u.handleBateria)
		r.Get("/history", u.handleHistorico)
		r.Get("/charger", u.handleCargador)
		r.Get("/car", u.handleCoche)
		r.Post("/charger/charger-image", u.handleChargerImageUpload)
		r.Post("/ui/charger/action", u.handleChargerAction)
		r.Get("/settings", u.handleAjustes)

		// Hub: tablero agregado y registro de instalaciones (solo admin).
		r.Get("/hub", u.handleHub)
		r.Get("/hub/ui/board", u.handleHubBoardPatch)
		r.Get("/hub/sites", u.handleHubSites)
		r.Post("/hub/sites", u.handleHubSiteCreate)
		r.Post("/hub/sites/{id}", u.handleHubSiteUpdate)
		r.Post("/hub/sites/{id}/delete", u.handleHubSiteDelete)
		r.Post("/hub/sites/{id}/test", u.handleHubSiteTest)
		r.Post("/hub/sites/{id}/push-token", u.handleHubSitePushToken)

		// One registered installation, shown in full inside the hub. The
		// static /hub/sites routes above win over this parameter, so the
		// management page keeps working.
		r.Get("/hub/{site}", u.handleHubSiteDashboard)
		r.Get("/hub/{site}/stream", u.handleHubSiteStream)
		r.Get("/hub/{site}/ui/day-chart", u.handleHubSiteDashboard)
		r.Get("/hub/{site}/battery", u.handleHubSiteBateria)
		r.Get("/hub/{site}/ui/bat-charts", u.handleHubSiteBateria)
		r.Get("/hub/{site}/history", u.handleHubSiteHistorico)
		r.Get("/hub/{site}/ui/history", u.handleHubSiteHistorico)
		r.Get("/hub/{site}/ui/heat", u.handleHubSiteHeat)
		r.Get("/hub/{site}/ui/heat-day", u.handleHubSiteHeat)
		r.Get("/hub/{site}/inverters", u.handleHubSiteInversores)
		r.Get("/hub/{site}/ui/inv", u.handleHubSiteInversores)
		r.Get("/hub/{site}/ui/inv-charts", u.handleHubSiteInversores)
		r.Get("/hub/{site}/inverters/history", u.handleHubSiteInvHistorico)
		r.Get("/hub/{site}/ui/inv-historico", u.handleHubSiteInvHistorico)
		r.Get("/hub/{site}/charger", u.handleHubSiteCargador)
		r.Get("/hub/{site}/charger/image/{key}", u.handleHubSiteCargadorImagen)
		r.Get("/hub/{site}/ui/charger/state", u.handleHubSiteChargerState)
		r.Post("/hub/{site}/ui/charger/action", u.handleHubSiteChargerAction)
		r.Get("/hub/{site}/ui/chg", u.handleHubSiteChgPatch)
		r.Get("/hub/{site}/ui/chg-curve", u.handleHubSiteChgCurve)
		r.Post("/hub/{site}/charger/charger-image", u.handleHubSiteChargerImageUpload)
		r.Get("/hub/{site}/settings", u.handleHubSiteAjustes)
		r.Post("/hub/{site}/settings/{section}", u.handleHubSiteAjustesPost)

		// Ajustes form wrappers (PRG): llaman a los mismos servicios en
		// proceso que los endpoints JSON (ver ajustes.go).
		r.Post("/settings/topology", u.handleAjustesTopology)
		r.Post("/settings/prices", u.handleAjustesPrices)
		r.Post("/settings/install", u.handleAjustesInstall)
		r.Post("/settings/extensions", u.handleAjustesExtensions)
		r.Post("/settings/push-pref", u.handleAjustesPushPref)
		r.Post("/settings/auto-update", u.handleAjustesAutoUpdate)
		r.Post("/settings/summary-time", u.handleAjustesResumenHora)
		r.With(u.Auth.DemoFrozen).Post("/settings/profile", u.handleAjustesProfile)
		r.With(u.Auth.DemoFrozen).Post("/settings/tokens", u.handleAjustesTokenCreate)
		r.With(u.Auth.DemoFrozen).Post("/settings/tokens/{id}/delete", u.handleAjustesTokenRevoke)
		r.With(u.Auth.DemoFrozen).Post("/settings/password", u.handleAjustesPassword)
		r.Post("/settings/users", u.handleAjustesUserCreate)
		r.Post("/settings/users/{id}", u.handleAjustesUserSave)
		r.Post("/settings/users/{id}/delete", u.handleAjustesUserDelete)

		for _, item := range navItems[1:] {
			if item.Path == "/inverters" || item.Path == "/battery" ||
				item.Path == "/history" || item.Path == "/charger" ||
				item.Path == "/settings" {
				continue // real handlers above
			}
			r.Get(item.Path, u.stubHandler(item))
		}
	})
}

// handleDashboard renders the dashboard (chunk 1: live strip + KPI row).
func (u *UI) handleDashboard(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	p := u.baseProps(r, userID, "/", "")
	p.Title = T(lang, "nav.dashboard")

	pal := newPalette()
	m := u.buildDashboard(pal)
	if k, ok := u.exactDayKpis(m); ok {
		m.Kpis = k
	}

	sunrise, sunset := u.configuredSunTimes(m.Live)
	d := buildDashboardView(lang, p, pal, m, sunrise, sunset)

	_ = DashboardPage(d).Render(r.Context(), w)
}

// buildDashboardView assembles the dashboard page from its model. It is pure on
// purpose: the hub renders a remote installation by feeding it a model read
// over the API, so both paths produce the very same page and cannot drift.
func buildDashboardView(lang string, p pageProps, pal Palette, m dashboardModel, sunrise, sunset int) dashboardView {
	signals, err := json.Marshal(dashboardSignals(lang, m))
	if err != nil {
		signals = []byte("{}")
	}

	invKeys, invNames := chartInvKeys(m)
	live := connectedLive(m.Live)
	flow := buildFlow(lang, live)
	chart, chartBattery := buildDashboardDayCharts(lang, p.SiteBase, m.Series.Points, untilMin(m), invKeys, invNames)
	d := dashboardView{
		pageProps:       p,
		Signals:         string(signals),
		Palette:         pal,
		Chart:           chart,
		ChartBattery:    chartBattery,
		Bars:            buildDashboardBarsChart(lang, m.Series.Points, pal),
		HasBattery:      batteryConfigured(m),
		AtText:          "--:--",
		GridKwText:      "—",
		GridStatus:      "—",
		GridColor:       pal.RedCompra,
		LiveConnected:   live != nil,
		KSocSub:         socSub(lang, m),
		AutoconsumoPct:  m.Kpis.AutoconsumoPct,
		KProdKwh:        m.Kpis.ProductionKwh,
		KConsKwh:        m.Kpis.ConsumptionKwh,
		KBatKwh:         m.Kpis.Soc / 100 * batteryCapacityKwh(m),
		KBatNoData:      liveSocPtr(m.Live) == nil,
		KGridBalanceKwh: m.Kpis.GridExportKwh,
		KGridExportKwh:  m.Kpis.GridExportKwh,
		KGridImportKwh:  m.Kpis.GridImportKwh,
		Flow:            flow,
		Arc:             buildArc(lang, live, m.Kpis, sunrise, sunset),
		Invs:            buildInvCards(lang, m, m.Series.Points, pal),
	}
	if live != nil {
		d.LiveProdKw = live.Production
		d.LiveConsKw = derefKw(live.Consumption)
		d.LiveBatKw = abs(live.BatteryPower)
		if live.Grid != nil {
			d.GridKw = abs(*live.Grid)
		}
		exporting := live.Grid != nil && *live.Grid < -0.05
		gridStatus := T(lang, "live.balanced")
		if live.Grid == nil {
			gridStatus = "—"
		} else if *live.Grid > 0.05 {
			gridStatus = T(lang, "live.buying")
		} else if *live.Grid < -0.05 {
			gridStatus = T(lang, "live.exporting")
		}
		gridColor := pal.RedCompra
		if exporting {
			gridColor = pal.RedVertido
		}
		prodIconColor := pal.Solar
		if live.Production <= 0.1 {
			prodIconColor = ""
		}
		d.AtText = fmtTime(live.At)
		d.Soc = live.Soc
		d.Charging = live.BatteryPower > 0.05
		d.ProdIconColor = prodIconColor
		d.GridKwText = fmtKw(lang, absPtr(live.Grid))
		d.GridStatus = gridStatus
		d.GridColor = gridColor
		d.GridExporting = exporting
		d.ProductionText = fmtKwVal(lang, live.Production)
		d.ConsumptionText = fmtKw(lang, live.Consumption)
		d.BatteryKwText = fmtKwVal(lang, abs(live.BatteryPower))
		d.BatteryStatus = T(lang, "common."+batteryState(live.BatteryPower))
	}
	return d
}

func socSub(lang string, m dashboardModel) string {
	// Gated like the rest of the live block: with Home Assistant down the soc
	// is zero and the flow is nothing, so this used to read "0% · En reposo",
	// which states a battery state nobody measured (#338).
	l := connectedLive(m.Live)
	if l == nil {
		return ""
	}
	return fmtInt(lang, l.Soc) + "% · " + T(lang, "common."+batteryState(l.BatteryPower))
}

// userLang resolves the page language from the user profile.
func (u *UI) userLang(userID string) string {
	if userID != "" {
		if usr, _ := u.DB.GetUserByID(userID); usr != nil && usr.Language != "" {
			return usr.Language
		}
	}
	return langpkg.Default
}

// signalLang is userLang for the stream handler (auth guaranteed).
func (u *UI) signalLang(r *http.Request) string {
	id, _ := auth.UserIDFrom(r.Context())
	return u.userLang(id)
}

// NotFound is the router fallback: an unknown path is a page inside the app
// (redirect to login) or a 404 with the shell, never a SPA fallback.
func (u *UI) NotFound(w http.ResponseWriter, r *http.Request) {
	sess := u.Auth.SessionIDFromCookie(r)
	if sess == nil {
		http.Redirect(w, r, loginURL(r.URL.RequestURI()), http.StatusFound)
		return
	}
	p := u.baseProps(r, sess.UserID, r.URL.Path, "")
	p.Title = T(p.Lang, "stub.title")
	w.WriteHeader(http.StatusNotFound)
	_ = NotFoundPage(p).Render(r.Context(), w)
}

// handleRootFile serves an embedded root file. The service worker must
// revalidate (otherwise a stale one keeps controlling the tab); the icons and
// the favicon can be cached for a day.
func (u *UI) handleRootFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" || name == "." || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(assetsEmbed, "assets/root/"+name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if name == "sw.js" {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// handleManifest serves the PWA manifest. An installation gets the embedded
// file untouched. A hub gets the same icons, scope and colours with its own
// name and description, so installing it does not overwrite, or pretend to be,
// the installation app. The manifest is fetched without a session, so it keeps
// the catalogue's default language, like the embedded file always did.
func (u *UI) handleManifest(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(assetsEmbed, "assets/root/manifest.webmanifest")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if u.HubMode {
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			http.Error(w, "manifest no válido", http.StatusInternalServerError)
			return
		}
		lang := normalizeLang("")
		doc["name"] = T(lang, "common.hubName")
		doc["short_name"] = T(lang, "common.hubName")
		doc["description"] = T(lang, "hub.manifestDescription")
		patched, err := json.Marshal(doc)
		if err != nil {
			http.Error(w, "manifest no válido", http.StatusInternalServerError)
			return
		}
		data = patched
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, "manifest.webmanifest", time.Time{}, bytes.NewReader(data))
}

func (u *UI) handleAssets(w http.ResponseWriter, r *http.Request) {
	// A versioned URL points at immutable content; the bare one revalidates.
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	u.assets.ServeHTTP(w, r)
}

func (u *UI) stubHandler(item navItem) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := u.Auth.SessionIDFromCookie(r)
		if sess == nil {
			http.Redirect(w, r, loginURL(r.URL.RequestURI()), http.StatusFound)
			return
		}
		p := u.baseProps(r, sess.UserID, item.Path, "")
		p.Title = T(p.Lang, item.Key)
		_ = StubPage(p).Render(r.Context(), w)
	}
}

func (u *UI) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if u.Auth.SessionIDFromCookie(r) != nil {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusFound)
		return
	}
	errorKey := ""
	if r.URL.Query().Get("err") != "" {
		errorKey = "login.error"
	}
	u.renderLogin(w, r, loginRender{status: http.StatusOK, errorKey: errorKey})
}

type loginRender struct {
	status   int
	errorKey string
}

func (u *UI) renderLogin(w http.ResponseWriter, r *http.Request, lr loginRender) {
	p := u.baseProps(r, "", "/login", langpkg.Default)
	p.Theme = themeFrom(r)
	// The sign-in page is titled with the product itself, which on a hub is
	// the hub and not the installation app.
	p.Title = p.BrandName()
	p.Next = safeNext(r.URL.Query().Get("next"))
	p.DemoUser, p.DemoPass = u.DemoUser, u.DemoPass
	p.LoginUser, p.LoginPass = u.DemoUser, u.DemoPass
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		p.Next = safeNext(r.PostFormValue("next"))
		// Keep what was typed, exactly as typed (#432).
		p.LoginUser = r.PostFormValue("username")
		p.LoginPass = r.PostFormValue("password")
	}
	if lr.errorKey != "" {
		p.Error = T(p.Lang, lr.errorKey)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(lr.status)
	_ = LoginPage(p).Render(r.Context(), w)
}

func (u *UI) handleLoginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		u.renderLogin(w, r, loginRender{status: http.StatusBadRequest, errorKey: "login.error"})
		return
	}
	if u.Auth.LoginRateLimited(r) {
		u.renderLogin(w, r, loginRender{status: http.StatusTooManyRequests, errorKey: "login.rateLimited"})
		return
	}
	username := r.PostFormValue("username")
	password := r.PostFormValue("password")
	next := safeNext(r.PostFormValue("next"))

	user, err := u.Auth.HandleLogin(w, r, username, password)
	if err != nil || user == nil {
		_ = u.Auth.RegisterLoginFail(r, username)
		// Direct render instead of a redirect: the form keeps the typed
		// username and password and the error is visible (#432).
		u.renderLogin(w, r, loginRender{status: http.StatusUnauthorized, errorKey: "login.error"})
		return
	}
	_ = u.Auth.LoginOk(r, username)
	u.DB.Audit(user.Username, user.ID, "auth.login", nil)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (u *UI) handleLogout(w http.ResponseWriter, r *http.Request) {
	if session := u.Auth.SessionIDFromCookie(r); session != nil {
		if usr, _ := u.DB.GetUserByID(session.UserID); usr != nil {
			u.DB.Audit(usr.Username, usr.ID, "auth.logout", nil)
		}
	}
	_ = u.Auth.HandleLogout(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (u *UI) handleTheme(w http.ResponseWriter, r *http.Request) {
	theme := r.PostFormValue("theme")
	if theme == "" {
		// Datastar manda el estado en la query: el formulario no se envía.
		theme = r.URL.Query().Get("theme")
	}
	if theme != "light" && theme != "dark" && theme != "auto" {
		theme = "auto"
	}
	next := safeNext(r.PostFormValue("next"))
	if n := r.URL.Query().Get("next"); n != "" {
		next = safeNext(n)
	}
	if theme == "auto" {
		// Sin override: borrar la cookie para volver a la preferencia del SO.
		http.SetCookie(w, &http.Cookie{Name: themeCookie, Value: "", Path: "/", MaxAge: -1, SameSite: http.SameSiteLaxMode})
	} else {
		http.SetCookie(w, &http.Cookie{Name: themeCookie, Value: theme, Path: "/", MaxAge: 31536000, SameSite: http.SameSiteLaxMode})
	}
	if isPatchRequest(r) {
		stored := theme
		if theme == "auto" {
			stored = ""
		}
		u.patchShellWithCookie(w, r, next, themeCookie, stored)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// accentRGB maps the accent cookie to the --accent-rgb triplet ("" keeps the
// default brand orange, exactly like the React ACCENTS list).
func accentRGB(name string) string {
	switch name {
	case "verde":
		return "34 197 94"
	case "azul":
		return "59 130 246"
	case "violeta":
		return "139 92 246"
	}
	return ""
}

// appearanceFrom reads the per-device appearance cookies (React stored the
// same knobs in localStorage).
func appearanceFrom(r *http.Request) (name, rgb, density string, reduceMotion bool) {
	name, density = "naranja", "comfortable"
	if c, err := r.Cookie(accentCookie); err == nil {
		if v := accentRGB(c.Value); v != "" || c.Value == "naranja" {
			name, rgb = c.Value, v
		}
	}
	if c, err := r.Cookie(densityCookie); err == nil && c.Value == "compact" {
		density = "compact"
	}
	if c, err := r.Cookie(motionCookie); err == nil && c.Value == "off" {
		reduceMotion = true
	}
	return name, rgb, density, reduceMotion
}

// handleAppearance persists the appearance knobs as cookies (per device).
func (u *UI) handleAppearance(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.PostFormValue("next"))
	set := func(name, value string) {
		http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: 31536000, SameSite: http.SameSiteLaxMode})
	}
	switch r.PostFormValue("accent") {
	case "naranja":
		set(accentCookie, "naranja")
	case "verde", "azul", "violeta":
		set(accentCookie, r.PostFormValue("accent"))
	}
	switch r.PostFormValue("density") {
	case "comfortable", "compact":
		set(densityCookie, r.PostFormValue("density"))
	}
	switch r.PostFormValue("motion") {
	case "on":
		set(motionCookie, "on")
	case "off":
		set(motionCookie, "off")
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// rootStyle renders the html style attr for density + accent overrides.
// El fondo del primer pintado va en un <style> del head (ver layout.templ):
// aqui no se puede expresar prefers-color-scheme.
func rootStyle(p pageProps) string {
	var b strings.Builder
	if p.Density == "compact" {
		b.WriteString("font-size:13.5px;")
	}
	if p.AccentRGB != "" {
		b.WriteString("--accent-rgb:" + p.AccentRGB + ";")
	}
	return b.String()
}

// dayKpisCache keeps the exact day counters (same source as the JSON API) for
// a minute so page renders do not hammer the HA statistics API.
var dayKpisCache struct {
	mu   sync.Mutex
	at   time.Time
	date string
	k    DayKpis
	ok   bool
}

// exactDayKpis prefers the day KPI counters (daily row / HA statistics), which
// is exactly what the React app gets from /api/solar/kpis, so both UIs show
// the same numbers. Falls back to the integrated series without HA.
func (u *UI) exactDayKpis(m dashboardModel) (DayKpis, bool) {
	if u.Solar == nil || u.HA == nil {
		return DayKpis{}, false
	}
	date := solar.TodayStr()
	dayKpisCache.mu.Lock()
	if dayKpisCache.at.After(time.Now().Add(-time.Minute)) && dayKpisCache.date == date && dayKpisCache.ok {
		k := dayKpisCache.k
		dayKpisCache.mu.Unlock()
		k.Soc = m.Kpis.Soc
		return k, true
	}
	dayKpisCache.mu.Unlock()

	sk, err := u.Solar.GetKpis(u.HA, date, u.Prices())
	if err != nil {
		return DayKpis{}, false
	}
	k := DayKpis{
		ProductionKwh:        sk.ProductionKwh,
		ConsumptionKwh:       sk.ConsumptionKwh,
		GridImportKwh:        sk.GridImportKwh,
		GridExportKwh:        sk.GridExportKwh,
		BatteryChargedKwh:    sk.BatteryChargedKwh,
		BatteryDischargedKwh: sk.BatteryDischargedKwh,
		Soc:                  m.Kpis.Soc,
		AutoconsumoPct:       sk.AutoconsumoPct,
		AutosuficienciaPct:   sk.AutosuficienciaPct,
		PeakProductionKw:     sk.PeakProductionKw,
		PeakAt:               sk.PeakAt,
	}
	dayKpisCache.mu.Lock()
	dayKpisCache.at, dayKpisCache.date, dayKpisCache.k, dayKpisCache.ok = time.Now(), date, k, true
	dayKpisCache.mu.Unlock()
	return k, true
}

// baseProps builds the common props: lang from the user profile, theme from
// the cookie, sidebar state from its cookie, user chip data and the date.
func (u *UI) baseProps(r *http.Request, userID, path, lang string) pageProps {
	p := pageProps{
		Lang:      normalizeLang(lang),
		Theme:     themeFrom(r),
		Version:   version.Version,
		Path:      path,
		StreamURL: "/ui/stream",
	}
	p.AccentName, p.AccentRGB, p.Density, p.ReduceMotion = appearanceFrom(r)
	if c, err := r.Cookie("helios_sidebar"); err == nil && c.Value == "1" {
		p.Collapsed = true
	}
	if userID != "" {
		if usr, _ := u.DB.GetUserByID(userID); usr != nil {
			if usr.Language != "" {
				p.Lang = normalizeLang(usr.Language)
			}
			p.Username = usr.Username
			p.IsAdmin = usr.Role == "admin"
		}
	}
	if u.Install != nil {
		inst := u.Install.Get()
		for _, inv := range inst.Inverters {
			p.InvCount = append(p.InvCount, inv.Key)
		}
		batKwh := 0.0
		for _, b := range inst.BatteryList() {
			if b.Enabled {
				batKwh += b.CapacityKwh
			}
		}
		p.BatKwh = batKwh
	}
	if u.ExtStore != nil {
		cfg := u.ExtStore.Get()
		p.ChargerOn = cfg.Enabled && cfg.CarCharger.Enabled
		p.BydOn = extensions.BydActive(cfg)
	}
	p.HubOnly = u.HubMode
	if u.HubSites != nil {
		if n, err := u.HubSites.Count(); err == nil && n > 0 {
			p.HubOn = true
		}
	}
	// A hub always offers the switcher, opening on the global summary; the
	// installation pages overwrite it with their own entry marked.
	if p.HubOnly {
		p.SiteSwitch = u.siteSwitch(hub.Target{}, "")
	}
	p.Alerts, p.AlertLevel = u.liveAlerts(userID)
	p.AlertCount = len(p.Alerts)
	if loc, _ := u.townFromKV(); loc != "" {
		p.Town = loc
	}
	p.AssetVer = assetVersion
	p.DateText = weekdayDate(p.Lang, time.Now())
	p.NavDir = navDirFrom(p, r)
	return p
}

// navDirFrom decides the lateral slide direction on mobile for a full-page
// navigation (#93, #450): it compares the page we come from (Referer) with the
// one being loaded in menu order, and the hub board <-> installation crossing.
// Empty means no directional slide (fade only).
func navDirFrom(p pageProps, r *http.Request) string {
	ref := r.Referer()
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil || u.Host != r.Host {
		return ""
	}
	prev := strings.TrimSuffix(u.Path, "/")
	if prev == "" {
		prev = "/"
	}
	cur := strings.TrimSuffix(p.Path, "/")
	if cur == "" {
		cur = "/"
	}
	if prev == cur {
		return ""
	}
	if p.HubOnly {
		if prev == "/hub" && strings.HasPrefix(cur, "/hub/") {
			return "forward"
		}
		if cur == "/hub" && strings.HasPrefix(prev, "/hub/") {
			return "back"
		}
	}
	idx := func(path string) int {
		for i, e := range navEntriesForProps(p) {
			if navItemActive(path, e) {
				return i
			}
		}
		return -1
	}
	pi, ci := idx(prev), idx(cur)
	if pi < 0 || ci < 0 || pi == ci {
		return ""
	}
	if ci > pi {
		return "forward"
	}
	return "back"
}

// townFromKV is the configured location without the "(Provincia de ...)" part.
func (u *UI) townFromKV() (string, string) {
	if u.DB == nil {
		return "", ""
	}
	loc, _ := u.DB.KVGet("installLocation")
	if loc == "" {
		return "", ""
	}
	if i := strings.Index(loc, " ("); i > 0 {
		return loc[:i], loc
	}
	return loc, loc
}

// configuredSunTimes prefers the configured location (Ajustes -> Ubicación,
// calculated with SunCalc like the React app) and falls back to Home
// Assistant's sun entity.
func (u *UI) configuredSunTimes(live *solar.LiveData) (int, int) {
	if u.DB != nil {
		latS, _ := u.DB.KVGet("installLat")
		lonS, _ := u.DB.KVGet("installLon")
		if latS != "" && lonS != "" {
			lat, e1 := strconv.ParseFloat(latS, 64)
			lon, e2 := strconv.ParseFloat(lonS, 64)
			if e1 == nil && e2 == nil {
				if rise, set, ok := SunTimes(time.Now(), lat, lon); ok {
					return rise, set
				}
			}
		}
	}
	return sunMinutes(live)
}

// installSunTimes returns the sunrise/sunset for Ajustes: configured location
// when set, otherwise Home Assistant's cached sun times.
func (u *UI) installSunTimes() (int, int) {
	if u.DB != nil {
		latS, _ := u.DB.KVGet("installLat")
		lonS, _ := u.DB.KVGet("installLon")
		if latS != "" && lonS != "" {
			lat, e1 := strconv.ParseFloat(latS, 64)
			lon, e2 := strconv.ParseFloat(lonS, 64)
			if e1 == nil && e2 == nil {
				if rise, set, ok := SunTimes(time.Now(), lat, lon); ok {
					return rise, set
				}
			}
		}
	}
	if u.Solar == nil || u.HA == nil {
		return 6*60 + 50, 21*60 + 40
	}
	return u.sunTimesCached()
}

// installSunNote is the "Sol hoy en X" line under the location field.
func (u *UI) installSunNote(lang, location string) string {
	if u.Solar == nil || u.HA == nil {
		return ""
	}
	sr, ss := u.installSunTimes()
	return sunNoteText(lang, location, sr, ss)
}

// sunNoteText renders the "Sol hoy" line from precomputed sunrise/sunset
// minutes, so the local page and the hub (which computes them from the remote
// coordinates) share the exact same string.
func sunNoteText(lang, location string, sr, ss int) string {
	if location != "" {
		return T(lang, "ajustes.install.sunTodayAt", map[string]string{
			"location": location,
			"sunrise":  fmtTime(sr),
			"sunset":   fmtTime(ss),
		})
	}
	return T(lang, "ajustes.install.sunTodayHa", map[string]string{
		"sunrise": fmtTime(sr),
		"sunset":  fmtTime(ss),
	})
}

// alertsSnapshot returns the live alerts (same list the React bell shows) with
// a short cache so every page render does not hit HA again.
var alertsCache struct {
	mu              sync.Mutex
	at              time.Time
	alerts          []solar.LiveAlert
	level           string
	sunrise, sunset int
}

// sunTimesCached returns the sunrise/sunset minutes from the same cached live
// snapshot the alerts use (15 s).
func (u *UI) sunTimesCached() (int, int) {
	u.alertsSnapshot()
	alertsCache.mu.Lock()
	defer alertsCache.mu.Unlock()
	return alertsCache.sunrise, alertsCache.sunset
}

func (u *UI) alertsSnapshot() ([]solar.LiveAlert, string) {
	if u.Solar == nil || u.HA == nil {
		return nil, ""
	}
	alertsCache.mu.Lock()
	if alertsCache.at.After(time.Now().Add(-15 * time.Second)) {
		a, l := alertsCache.alerts, alertsCache.level
		alertsCache.mu.Unlock()
		return a, l
	}
	alertsCache.mu.Unlock()

	live := u.Solar.ComputeLive(u.HA)
	sunrise, sunset := sunMinutes(&live)
	level := ""
	for _, a := range live.Alerts {
		switch a.Severity {
		case "critical":
			level = "critical"
		case "warning":
			if level != "critical" {
				level = "warning"
			}
		default:
			if level == "" {
				level = "info"
			}
		}
	}
	alertsCache.mu.Lock()
	alertsCache.at, alertsCache.alerts, alertsCache.level = time.Now(), live.Alerts, level
	alertsCache.sunrise, alertsCache.sunset = sunrise, sunset
	alertsCache.mu.Unlock()
	return live.Alerts, level
}

// weekdayDate mirrors fmtWeekdayDate in the front (capitalized, localized).
func weekdayDate(lang string, t time.Time) string {
	esDays := []string{"domingo", "lunes", "martes", "miércoles", "jueves", "viernes", "sábado"}
	esMonths := []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}
	enDays := []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	enMonths := []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
	zhDays := []string{"日", "一", "二", "三", "四", "五", "六"}
	d, m := t.Weekday(), int(t.Month())
	switch normalizeLang(lang) {
	case "es":
		s := esDays[d] + ", " + strconv.Itoa(t.Day()) + " de " + esMonths[m-1]
		return strings.ToUpper(s[:1]) + s[1:]
	case "zh-CN":
		return strconv.Itoa(t.Day()) + "月" + strconv.Itoa(m) + "日星期" + zhDays[d]
	default:
		return enDays[d] + ", " + enMonths[m-1] + " " + strconv.Itoa(t.Day())
	}
}

// handleSidebarToggle flips the helios_sidebar cookie and returns to the page.
func (u *UI) handleSidebarToggle(w http.ResponseWriter, r *http.Request) {
	collapsed := false
	if c, err := r.Cookie("helios_sidebar"); err == nil && c.Value == "1" {
		collapsed = true
	}
	// El botón manda el destino en la QUERY (@post('/sidebar?next=' + ...)),
	// no en el cuerpo, igual que hace el de tema. Leyendo solo el cuerpo, next
	// salía siempre vacío y el patch se renderizaba contra "/": en el hub eso
	// no es una página y devolvía 400, así que el menú se quedaba con las
	// etiquetas largas metidas en 64 px; en una instalación normal parcheaba
	// el marco marcando "Hoy" como activa estuvieras donde estuvieras.
	next := safeNext(r.PostFormValue("next"))
	if n := r.URL.Query().Get("next"); n != "" {
		next = safeNext(n)
	}
	value := "1"
	maxAge := 31536000
	if collapsed {
		value = "0"
	}
	http.SetCookie(w, &http.Cookie{
		Name: "helios_sidebar", Value: value, Path: "/",
		MaxAge: maxAge, SameSite: http.SameSiteLaxMode,
	})
	if isPatchRequest(r) {
		u.patchShellWithCookie(w, r, next, "helios_sidebar", value)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func loginURL(next string) string {
	n := safeNext(next)
	if n == "/" {
		return "/login"
	}
	return "/login?next=" + url.QueryEscape(n)
}

// safeNext only allows local paths (no open redirects). The browser decodes
// percent escapes and treats backslashes and control characters as separators,
// so "/%09/evil.com" or "/\\evil.com" can become "//evil.com". Validate both
// the original and decoded forms before returning the original path.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	decoded, err := url.PathUnescape(next)
	if err != nil || strings.HasPrefix(decoded, "//") || strings.Contains(decoded, `\`) {
		return "/"
	}
	for _, r := range decoded {
		if r < 0x20 || r == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil {
		return "/"
	}
	return next
}

// themeFrom returns "dark"/"light" when the cookie pins an explicit choice,
// or "" for auto (no cookie: the CSS media variant follows the OS).
func themeFrom(r *http.Request) string {
	if c, err := r.Cookie(themeCookie); err == nil && (c.Value == "dark" || c.Value == "light") {
		return c.Value
	}
	return ""
}

// themeNext is the toggle cycle: auto -> light -> dark -> auto.
func themeNext(theme string) string {
	switch theme {
	case "light":
		return "dark"
	case "dark":
		return "auto"
	}
	return "light"
}

func themeStateName(theme string) string {
	switch theme {
	case "light":
		return "light"
	case "dark":
		return "dark"
	}
	return "auto"
}

// handleMunicipios patches the location datalist with the matches for ?q.
func (u *UI) handleMunicipios(w http.ResponseWriter, r *http.Request) {
	items := searchMunicipios(r.URL.Query().Get("q"), 8)
	gen := datastar.NewSSE(w, r)
	_ = gen.PatchElementTempl(municipiosPanel(items), datastar.WithSelectorID("municipios-panel"), datastar.WithModeInner())
}
