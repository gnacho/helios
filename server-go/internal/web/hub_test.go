package web

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/hub"
	"helios-server/internal/secrets"
	"helios-server/internal/solar"
)

func hubTestUI(t *testing.T) *UI {
	t.Helper()
	// Las caches del hub son globales y van por URL; los httptest pueden
	// reutilizar un puerto recien liberado por otro test, asi que un sitio con
	// cargador o datos de otro test contaminaria al siguiente.
	hubChargerCache.mu.Lock()
	hubChargerCache.entries = map[string]hubChargerEntry{}
	hubChargerCache.mu.Unlock()
	hubSiteCache.mu.Lock()
	hubSiteCache.entries = map[string]hubSiteSlow{}
	hubSiteCache.mu.Unlock()
	hubDayCache.mu.Lock()
	hubDayCache.entries = map[string]hubDayEntry{}
	hubDayCache.mu.Unlock()
	u, _ := ajustesTestUI(t)
	key := make([]byte, 32)
	cipher, err := secrets.New(key)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	u.HubSites = &hub.Registry{DB: u.DB, Cipher: cipher}
	u.Board = hub.NewBoard()
	return u
}

func hubRouter(u *UI) *chi.Mux {
	r := chi.NewRouter()
	u.Mount(r)
	r.NotFound(u.NotFound)
	return r
}

func sampleSummary() *hub.Summary {
	return &hub.Summary{
		Contract: hub.Contract,
		Site:     hub.SiteInfo{Name: "Casa", Version: "1.4.0"},
		Today: &hub.Day{
			Date: "2026-12-02", ProductionKwh: 7.5, ConsumptionKwh: 9.2,
			GridImportKwh: 3.1, GridExportKwh: 1.4, AutoconsumoPct: 81.3,
		},
		Live: &hub.Live{Soc: 76, HaOnline: true},
		Windows: map[string]hub.Window{
			"7":  {From: "2026-11-26", To: "2026-12-02", ProductionKwh: 52.1, ConsumptionKwh: 64.3, DaysWithData: 7},
			"30": {From: "2026-11-03", To: "2026-12-02", ProductionKwh: 220.5, ConsumptionKwh: 300.2, DaysWithData: 30},
		},
	}
}

func TestHubPageEmptyWithoutRegistry(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	rec := ajustesGetPath(t, r, cookie, "/hub")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "No hay instalaciones registradas") {
		t.Fatal("falta el estado vacío")
	}
	// Sin instalaciones el hub no aparece en la navegación.
	rec = ajustesGetPath(t, r, cookie, "/")
	if strings.Contains(rec.Body.String(), `href="/hub"`) {
		t.Fatal("el hub no debe salir en la navegación sin instalaciones")
	}
}

func TestHubPageCardsAndNav(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Casa", URL: "http://casa", Token: "t", Color: "#0af", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}
	u.Board.SetFetch(func(context.Context, *http.Client, string, string) (*hub.Summary, error) {
		return sampleSummary(), nil
	})

	rec := ajustesGetPath(t, r, cookie, "/hub")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	// The card now opens the installation inside the hub instead of sending
	// the browser to its own site: that is the whole point of the detail view.
	for _, want := range []string{"Casa", "En línea", "7,5", "9,2", "Autoconsumo 81", "Abrir instalación", `href="/hub/casa"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en el tablero", want)
		}
	}
	if strings.Contains(body, `href="http://casa"`) {
		t.Fatal("la tarjeta ya no debe saltar fuera del hub")
	}
	// Con una instalación, el hub aparece en la navegación.
	rec = ajustesGetPath(t, r, cookie, "/")
	if !strings.Contains(rec.Body.String(), `href="/hub"`) {
		t.Fatal("el hub debería salir en la navegación")
	}
}

func TestHubPageOfflineIsHonest(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Caída", URL: "http://caida", Token: "t", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	u.Board.SetFetch(func(context.Context, *http.Client, string, string) (*hub.Summary, error) {
		return nil, context.DeadlineExceeded
	})

	rec := ajustesGetPath(t, r, cookie, "/hub")
	body := rec.Body.String()
	if !strings.Contains(body, "Sin conexión") {
		t.Fatal("la tarjeta caída debe decirlo")
	}
	if strings.Contains(body, "0 kWh") {
		t.Fatal("una instalación caída no debe pintar ceros como si fueran datos")
	}
}

func TestHubSitesOnlyAdmin(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "pepe", "password2")

	rec := ajustesGetPath(t, r, cookie, "/hub/sites")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("un usuario normal debería ser redirigido: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	rec = ajustesPostForm(t, r, cookie, "/hub/sites", url.Values{"name": {"X"}, "url": {"http://x"}, "token": {"t"}})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("un usuario normal no debe dar de alta: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if n, _ := u.HubSites.Count(); n != 0 {
		t.Fatalf("se ha colado una instalación: %d", n)
	}
}

func TestHubSiteCreateUpdateDelete(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	rec := ajustesPostForm(t, r, cookie, "/hub/sites", url.Values{
		"name": {"Casa"}, "url": {"http://casa"}, "token": {"hx_abc_def"}, "color": {"#0af"}, "enabled": {"on"},
	})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/hub/sites?saved=1" {
		t.Fatalf("create = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	sites, _ := u.HubSites.List()
	if len(sites) != 1 || !sites[0].HasToken || !sites[0].Enabled {
		t.Fatalf("registro = %+v", sites)
	}

	rec = ajustesPostForm(t, r, cookie, "/hub/sites/"+sites[0].ID, url.Values{
		"name": {"Vivienda"}, "url": {"http://casa:8080"},
	})
	if rec.Code != http.StatusFound {
		t.Fatalf("update = %d", rec.Code)
	}
	got, _ := u.HubSites.Get(sites[0].ID)
	if got.Name != "Vivienda" || got.URL != "http://casa:8080" || got.Enabled || !got.HasToken {
		t.Fatalf("tras editar = %+v", got)
	}

	rec = ajustesPostForm(t, r, cookie, "/hub/sites/"+sites[0].ID+"/delete", nil)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/hub/sites?deleted=1" {
		t.Fatalf("delete = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if n, _ := u.HubSites.Count(); n != 0 {
		t.Fatalf("quedan %d", n)
	}
}

func TestHubSiteCreateRejectsBadURL(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	rec := ajustesPostForm(t, r, cookie, "/hub/sites", url.Values{
		"name": {"Mala"}, "url": {"no-es-una-url"}, "token": {"t"},
	})
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.HasPrefix(loc, "/hub/sites?test=fail") {
		t.Fatalf("create malo = %d %s", rec.Code, loc)
	}
	if n, _ := u.HubSites.Count(); n != 0 {
		t.Fatalf("se ha guardado: %d", n)
	}
}

func TestHubSiteTestReportsResult(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"contract":1,"site":{"name":"Casa","version":"1.4.0"},"today":null,"live":null,"windows":{}}`))
	}))
	defer fake.Close()

	site, err := u.HubSites.Create(hub.SaveInput{Name: "Casa", URL: fake.URL, Token: "t", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	rec := ajustesPostForm(t, r, cookie, "/hub/sites/"+site.ID+"/test", nil)
	loc := rec.Header().Get("Location")
	decoded, err := url.QueryUnescape(loc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(loc, "test=ok") || !strings.Contains(decoded, "Casa") {
		t.Fatalf("test = %s", decoded)
	}
	// La página pinta el resultado.
	rec = ajustesGetPath(t, r, cookie, loc)
	if !strings.Contains(rec.Body.String(), "Conexión correcta") {
		t.Fatal("falta el mensaje de conexión correcta")
	}
}

func TestHubModeHidesInstallation(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	// La raíz es el resumen.
	rec := ajustesGetPath(t, r, cookie, "/")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/hub" {
		t.Fatalf("raíz = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	for _, path := range []string{"/inverters", "/battery", "/history", "/charger", "/car"} {
		rec = ajustesGetPath(t, r, cookie, path)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/hub" {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Header().Get("Location"))
		}
	}

	// El tablero no ofrece las páginas de la instalación.
	rec = ajustesGetPath(t, r, cookie, "/hub")
	body := rec.Body.String()
	for _, hidden := range []string{`href="/inverters"`, `href="/battery"`, `href="/history"`, `href="/charger"`} {
		if strings.Contains(body, hidden) {
			t.Fatalf("el hub no debe enlazar %s", hidden)
		}
	}
	if !strings.Contains(body, `href="/hub"`) {
		t.Fatal("falta la entrada del hub en la navegación")
	}

	// Los ajustes no muestran topología, conexión, extensiones ni precios.
	rec = ajustesGetPath(t, r, cookie, "/settings")
	if rec.Code != http.StatusOK {
		t.Fatalf("ajustes = %d", rec.Code)
	}
	ajustes := rec.Body.String()
	if !strings.Contains(ajustes, "Instalaciones del hub") {
		t.Fatal("los ajustes del hub deben ofrecer el registro de instalaciones")
	}
	for _, hidden := range []string{"Topología", "Conexión con Home Assistant", "Extensiones", "Precios"} {
		if strings.Contains(ajustes, hidden) {
			t.Fatalf("los ajustes del hub no deben mostrar %q", hidden)
		}
	}
}

func TestInstallationModeKeepsPages(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")
	rec := ajustesGetPath(t, r, cookie, "/battery")
	if rec.Code != http.StatusOK {
		t.Fatalf("una instalación debe seguir sirviendo /battery: %d", rec.Code)
	}
}

// TestHubBoardLabelsFollowTheLanguage: hubMetric pintaba sus etiquetas con
// T("es", ...) en duro, así que la producción, el consumo y los totales del
// tablero salían en castellano en un hub en inglés.
func TestHubBoardLabelsFollowTheLanguage(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	if rec := ajustesPostForm(t, r, cookie, "/settings/profile", url.Values{
		"display_name": {"Nacho"},
		"email":        {"nacho@example.com"},
		"language":     {"en"},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("perfil: status = %d", rec.Code)
	}

	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Casa", URL: "http://casa", Token: "t", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}
	u.Board.SetFetch(func(context.Context, *http.Client, string, string) (*hub.Summary, error) {
		return sampleSummary(), nil
	})

	body := ajustesGetPath(t, r, cookie, "/hub").Body.String()
	for _, key := range []string{"hub.production", "hub.consumption", "hub.days7", "hub.days30"} {
		want := T("en", key)
		if !strings.Contains(body, want) {
			t.Fatalf("falta la etiqueta en inglés %q (%s)", want, key)
		}
		if es := T("es", key); es != want && strings.Contains(body, es) {
			t.Fatalf("la etiqueta %s sale en castellano (%q) con el hub en inglés", key, es)
		}
	}
}

// TestHubSparkSharesTheScale: the two curves of a card are only comparable if
// they are drawn against the same top. Normalising each one to its own maximum
// would paint an installation that produces a tenth of what it spends exactly
// like one that covers everything.
func TestHubSparkSharesTheScale(t *testing.T) {
	w := hub.Window{Daily: []hub.Point{
		{Date: "2026-12-20", ProductionKwh: 2, ConsumptionKwh: 10},
		{Date: "2026-12-21", ProductionKwh: 1, ConsumptionKwh: 10},
	}}
	s := buildHubSpark(w)
	if !s.Has || s.Days != 2 {
		t.Fatalf("spark = %+v", s)
	}
	if s.PeakKwh != 10 {
		t.Fatalf("el techo debería ser el máximo de las dos series, no %v", s.PeakKwh)
	}
	// Un path de solo MoveTo se sirve sin un solo error y no dibuja nada: es
	// lo que pasó al usar monotonePath, que parte el trazo cuando dos puntos
	// distan más que una muestra de cinco minutos, y los días distan mucho.
	for name, d := range map[string]string{"producción": s.ProdPath, "consumo": s.ConsPath} {
		if !strings.ContainsAny(d, "CL") {
			t.Errorf("la curva de %s no tiene ni un trazo, solo saltos: %q", name, d)
		}
	}
	// Con el techo compartido, consumo (10) va arriba del todo y producción
	// (2 y 1) se queda abajo: su primera Y tiene que ser mayor, que en SVG es
	// más abajo.
	prodY, consY := firstY(t, s.ProdPath), firstY(t, s.ConsPath)
	if !(prodY > consY+20) {
		t.Errorf("producción a y=%.1f y consumo a y=%.1f: no comparten escala", prodY, consY)
	}
}

// TestHubSparkSkipsFlatZero: a run of zeroed days is information, and drawing
// it as two lines glued to the floor reads as a broken chart. The card says
// there is nothing to draw instead.
func TestHubSparkSkipsFlatZero(t *testing.T) {
	w := hub.Window{Daily: []hub.Point{{Date: "2026-12-20"}, {Date: "2026-12-21"}}}
	if s := buildHubSpark(w); s.Has {
		t.Errorf("días a cero no deberían pintar gráfica: %+v", s)
	}
	one := hub.Window{Daily: []hub.Point{{Date: "2026-12-21", ProductionKwh: 3}}}
	if s := buildHubSpark(one); s.Has {
		t.Errorf("un solo día no es una curva: %+v", s)
	}
}

// firstY reads the Y of the first point of an SVG path ("M x y ...").
func firstY(t *testing.T, d string) float64 {
	t.Helper()
	var x, y float64
	if _, err := fmt.Sscanf(strings.TrimPrefix(d, "M "), "%f %f", &x, &y); err != nil {
		t.Fatalf("path ilegible %q: %v", d, err)
	}
	return y
}

// TestBoardDrawsTheDayChartOfEachSite: the board shows each installation the
// same chart its own panel draws, with the same geometry. Two of them on one
// page is where it breaks: the gradients are referenced by id, so without a
// per-card suffix every card would paint itself with the first card's
// gradients and a repeated id would be served as valid HTML.
func TestBoardDrawsTheDayChartOfEachSite(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	fake := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasPrefix(req.URL.Path, "/api/solar/day") {
				fmt.Fprintf(w, `{"date":%q,"points":[{"t":0,"production":0,"consumption":0.4},{"t":360,"production":1.5,"consumption":0.8},{"t":720,"production":4.2,"consumption":1.1}],"estimated":false}`, solar.TodayStr())
				return
			}
			fmt.Fprintf(w, `{"contract":1,"site":{"name":%q,"version":"1.9.0"},"today":{"date":%q,"production_kwh":9,"consumption_kwh":7},"live":null,"windows":{}}`, name, solar.TodayStr())
		}))
	}
	a, b := fake("Casa"), fake("Montesol")
	defer a.Close()
	defer b.Close()
	for _, s := range []struct{ name, url string }{{"Casa", a.URL}, {"Montesol", b.URL}} {
		if _, err := u.HubSites.Create(hub.SaveInput{Name: s.name, URL: s.url, Token: "t", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}

	body := ajustesGetPath(t, r, cookie, "/hub").Body.String()

	// La gráfica del panel, en la geometría apaisada de la tarjeta.
	if n := strings.Count(body, `viewBox="0 0 1100 290"`); n != 2 {
		t.Errorf("gráficas del día con la geometría de tarjeta = %d, esperadas 2", n)
	}
	// Ni un id repetido: con dos tarjetas, dos degradados distintos.
	ids := regexp.MustCompile(`id="(grad-prod[^"]*)"`).FindAllStringSubmatch(body, -1)
	if len(ids) != 2 {
		t.Fatalf("degradados de producción = %d, esperados 2", len(ids))
	}
	if ids[0][1] == ids[1][1] {
		t.Errorf("las dos tarjetas comparten el id %q: la segunda se pintaría con el degradado de la primera", ids[0][1])
	}
	// Las series se enlazan a $chart.*, que en una instalación vienen con las
	// señales del panel: el tablero tiene que declararlas o no hay gráfica.
	// El atributo viaja escapado (&#34;), como el del panel: se compara sobre
	// el HTML tal y como lo lee el navegador.
	if !strings.Contains(html.UnescapeString(body), `"chart":{"total":true,"consumo":true,"bateria":false}`) {
		t.Error("el tablero no declara las señales de las series")
	}
	// Y cada curva apunta a SU degradado.
	for _, m := range ids {
		if !strings.Contains(body, `fill="url(#`+m[1]+`)"`) {
			t.Errorf("ninguna curva usa el degradado %q", m[1])
		}
	}
}

// TestBoardDrawsTheLiveFlowOfEachSite: every card carries its installation's
// energy flow, the panel's own diagram, fed from the live block of its summary
// (#370). Two traps: the dots follow paths by id, so two sites with the same
// flow active must not share one; and the panel binds the battery and grid
// texts to $live signals the board does not have.
func TestBoardDrawsTheLiveFlowOfEachSite(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	fake := func(name, live string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasPrefix(req.URL.Path, "/api/solar/day") {
				http.NotFound(w, req)
				return
			}
			fmt.Fprintf(w, `{"contract":1,"site":{"name":%q,"version":"1.11.0"},"today":{"date":%q,"production_kwh":9,"consumption_kwh":7},"live":%s,"windows":{}}`, name, solar.TodayStr(), live)
		}))
	}
	// Casa exporta y carga la batería; Montesol también exporta, así que las
	// dos tienen activos fv-home y fv-grid; Ciudadela tiene HA caído.
	a := fake("Casa", `{"production_kw":4.2,"consumption_kw":1.1,"grid_kw":-2,"battery_kw":1.1,"soc":80,"ha_online":true}`)
	b := fake("Montesol", `{"production_kw":2,"consumption_kw":1,"grid_kw":-1,"battery_kw":0,"soc":55,"ha_online":true}`)
	c := fake("Ciudadela", `{"production_kw":0,"consumption_kw":0,"grid_kw":0,"battery_kw":0,"soc":0,"ha_online":false}`)
	defer a.Close()
	defer b.Close()
	defer c.Close()
	for _, s := range []struct{ name, url string }{{"Casa", a.URL}, {"Montesol", b.URL}, {"Ciudadela", c.URL}} {
		if _, err := u.HubSites.Create(hub.SaveInput{Name: s.name, URL: s.url, Token: "t", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}

	body := ajustesGetPath(t, r, cookie, "/hub").Body.String()

	if n := strings.Count(body, `viewBox="0 0 340 345"`); n != 3 {
		t.Errorf("diagramas de flujo con la geometría del panel = %d, esperados 3", n)
	}
	if strings.Contains(body, "$live.") {
		t.Error("el tablero enlaza textos a señales $live que no existen en el hub")
	}
	// Casa: fv-home, fv-battery, fv-grid. Montesol: fv-home, fv-grid.
	ids := regexp.MustCompile(`<path id="(flow-[^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(ids) != 5 {
		t.Fatalf("trayectos animados = %d, esperados 5", len(ids))
	}
	seen := map[string]bool{}
	for _, m := range ids {
		if seen[m[1]] {
			t.Errorf("id %q repetido: los puntos de una tarjeta seguirían el trayecto de otra", m[1])
		}
		seen[m[1]] = true
		if !strings.Contains(body, `href="#`+m[1]+`"`) {
			t.Errorf("ningún punto sigue el trayecto %q", m[1])
		}
	}
	// El nodo FV de Casa con su lectura, como en su panel.
	if want := flowValueText(fmtKwVal("es", 4.2), "kW"); !strings.Contains(body, want) {
		t.Errorf("falta la producción en vivo de Casa (%q)", want)
	}
	// HA caído: el diagrama dice que no hay lectura, no pinta un cero medido.
	if !strings.Contains(body, T("es", "dashboard.offline")) {
		t.Error("la instalación con HA caído no marca el flujo como sin conexión")
	}
}

// TestAWindowWithoutDaysIsNotZero: a site set up today has no consolidated day
// yet, and printing 0,0 for its week says the roof produces nothing, right
// beside a live chart showing it producing. The payload already tells the two
// apart with days_with_data, so the card has to as well.
func TestAWindowWithoutDaysIsNotZero(t *testing.T) {
	empty := hub.Window{From: "2026-12-16", To: "2026-12-22", ProductionKwh: 0, DaysWithData: 0}
	if got := fmtWindowEnergy("es", empty); got != "-" {
		t.Errorf("ventana sin días = %q, esperado un guión", got)
	}
	// A window that really did produce nothing over days it has on record is a
	// different fact and keeps its zero.
	zero := hub.Window{From: "2026-12-16", To: "2026-12-22", ProductionKwh: 0, DaysWithData: 6}
	if got := fmtWindowEnergy("es", zero); got != "0,0" {
		t.Errorf("ventana con días a cero = %q, esperado 0,0", got)
	}
	if got := fmtWindowEnergy("es", hub.Window{ProductionKwh: 22.91, DaysWithData: 6}); got != "22,9" {
		t.Errorf("ventana con datos = %q", got)
	}
}

// TestBoardTotalsAddTheWindows: the Total block summed the kWh of the 7 and
// 30 day windows but not their days on record, so fmtWindowEnergy saw a window
// with no days and printed a dash however much the sites had produced (#372).
func TestBoardTotalsAddTheWindows(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")
	for _, n := range []string{"Casa", "Montesol"} {
		if _, err := u.HubSites.Create(hub.SaveInput{Name: n, URL: "http://" + strings.ToLower(n), Token: "t", Color: "#0af", Enabled: true}); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	u.Board.SetFetch(func(context.Context, *http.Client, string, string) (*hub.Summary, error) {
		return sampleSummary(), nil
	})
	body := ajustesGetPath(t, r, cookie, "/hub").Body.String()
	i := strings.LastIndex(body, ">"+T("es", "hub.totals")+"</h2>")
	if i < 0 {
		t.Fatal("no aparece el bloque Total")
	}
	totals := body[i:]
	totals = totals[:strings.Index(totals, "</section>")]
	for _, want := range []string{fmtEnergy("es", 104.2), fmtEnergy("es", 441)} {
		if !strings.Contains(totals, want) {
			t.Errorf("el total debería mostrar %q (suma de las dos instalaciones)", want)
		}
	}
}
