package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/hub"
)

func TestSiteSlug(t *testing.T) {
	cases := map[string]string{
		"Casa":             "casa",
		"Montesol":         "montesol",
		"Montesol Ático":   "montesol-atico",
		"  La Casa  Nueva": "la-casa-nueva",
		"Piso 2ª":          "piso-2a",
		"Mañana/Tarde":     "manana-tarde",
		"---":              "",
	}
	for in, want := range cases {
		if got := siteSlug(in); got != want {
			t.Fatalf("siteSlug(%q) = %q, esperado %q", in, got, want)
		}
	}
}

// remoteSite serves the three reads a detail dashboard needs.
func remoteSite(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/solar/live", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"connected":true,"production":3.1,"soc":64,"batteryPower":1.2,"at":720}`))
	})
	mux.HandleFunc("/api/solar/day", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[{"t":480,"solis":0.8,"production":0.8,"consumption":0.5,"grid":-0.3,"soc":40},{"t":720,"solis":3.1,"production":3.1,"consumption":1.2,"grid":-1.9,"soc":64}]}`))
	})
	mux.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"topology":{"inverters":[{"key":"solis","name":"Solis"}],"battery":{"enabled":true,"capacityKwh":10.2}},"priceImportEur":0.21,"priceExportEur":0.07,"co2KgPerKwh":0.25}`))
	})
	mux.HandleFunc("/api/solar/kpis", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","productionKwh":11.4,"consumptionKwh":9.8,"gridImportKwh":2.1,"gridExportKwh":1.3,"batteryChargedKwh":4.2,"batteryDischargedKwh":3.9,"soc":64,"autoconsumoPct":88.6}`))
	})
	// Two days of history, with the camelCase keys the endpoint really uses.
	mux.HandleFunc("/api/solar/history", func(w http.ResponseWriter, r *http.Request) {
		y := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
		t := time.Now().Format("2006-01-02")
		_, _ = w.Write([]byte(`{"from":"","to":"","total":2,"limit":1000,"offset":0,"days":[
			{"date":"` + y + `","productionKwh":18.3,"consumptionKwh":12.1,"gridImportKwh":3.4,"gridExportKwh":7.2,"batteryChargedKwh":5.1,"batteryDischargedKwh":4.8,"solisKwh":18.3,"autoconsumoPct":60.6},
			{"date":"` + t + `","productionKwh":11.4,"consumptionKwh":9.8,"gridImportKwh":2.1,"gridExportKwh":1.3,"batteryChargedKwh":4.2,"batteryDischargedKwh":3.9,"solisKwh":11.4,"autoconsumoPct":88.6}]}`))
	})
	return httptest.NewServer(mux)
}

func TestBuildRemoteDashboard(t *testing.T) {
	srv := remoteSite(t)
	defer srv.Close()

	m, err := buildRemoteDashboard(context.Background(), hub.Target{
		Name: "Montesol", URL: srv.URL, Token: "hx_x_y", Mode: db.ModePull,
	}, newPalette())
	if err != nil {
		t.Fatalf("modelo remoto: %v", err)
	}
	if m.Live == nil || m.Live.Production != 3.1 || m.Live.Soc != 64 {
		t.Fatalf("live remoto mal montado: %+v", m.Live)
	}
	if !m.Online {
		t.Fatal("Online debería seguir a connected")
	}
	if len(m.Series.Points) != 2 {
		t.Fatalf("serie del día: %d puntos", len(m.Series.Points))
	}
	if len(m.Invs) != 1 || m.Invs[0].Key != "solis" {
		t.Fatalf("inversores: %+v", m.Invs)
	}
	if m.BatKwh != 10.2 {
		t.Fatalf("capacidad de batería %v, esperada 10.2", m.BatKwh)
	}
}

// The dashboard is rendered by one single function, whatever the source of the
// model. This locks that in: a remote model must produce a page with the
// remote figures in it.
func TestRemoteModelRendersTheSameDashboard(t *testing.T) {
	srv := remoteSite(t)
	defer srv.Close()

	pal := newPalette()
	m, err := buildRemoteDashboard(context.Background(), hub.Target{
		Name: "Montesol", URL: srv.URL, Token: "t", Mode: db.ModePull,
	}, pal)
	if err != nil {
		t.Fatalf("modelo remoto: %v", err)
	}
	p := pageProps{Lang: "es", StreamURL: "/hub/montesol/stream", SiteName: "Montesol"}
	d := buildDashboardView("es", p, pal, m, 7*60, 21*60)

	if d.ProductionText == "" || d.ProductionText == "—" {
		t.Fatalf("la producción remota no llegó a la vista: %q", d.ProductionText)
	}
	if d.Soc != 64 {
		t.Fatalf("SoC en la vista %v, esperado 64", d.Soc)
	}
	if d.StreamURL != "/hub/montesol/stream" {
		t.Fatalf("la vista debe streamear del sitio: %q", d.StreamURL)
	}
	if len(d.Invs) == 0 {
		t.Fatal("sin tarjetas de inversor")
	}
}

// A push site cannot be queried: saying so is better than rendering an empty
// dashboard that reads as "this house produced nothing".
func TestBuildRemoteDashboardRefusesPushSites(t *testing.T) {
	_, err := buildRemoteDashboard(context.Background(), hub.Target{
		Name: "Oficina", Mode: db.ModePush,
	}, newPalette())
	if !errors.Is(err, errHubSitePushOnly) {
		t.Fatalf("se esperaba errHubSitePushOnly, llegó %v", err)
	}
}

func TestBuildRemoteDashboardFailsWithoutLive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	_, err := buildRemoteDashboard(context.Background(), hub.Target{
		Name: "Casa", URL: srv.URL, Token: "t", Mode: db.ModePull,
	}, newPalette())
	var httpErr *hub.SiteHTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("se esperaba un 503 clasificado, llegó %v", err)
	}
}

// The day series and the topology are decoration: losing them must not blank
// the page when the live figures are there.
func TestBuildRemoteDashboardSurvivesPartialReads(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/solar/live", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"connected":false,"production":1.0,"soc":20,"at":600}`))
	})
	mux.HandleFunc("/api/solar/day", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	m, err := buildRemoteDashboard(context.Background(), hub.Target{
		Name: "Casa", URL: srv.URL, Token: "t", Mode: db.ModePull,
	}, newPalette())
	if err != nil {
		t.Fatalf("con live disponible no debe fallar: %v", err)
	}
	if m.Live == nil || m.Live.Production != 1.0 {
		t.Fatalf("live: %+v", m.Live)
	}
	if len(m.Series.Points) != 0 || len(m.Invs) != 0 {
		t.Fatal("lo que falló debe quedar vacío, no inventado")
	}
	if m.Online {
		t.Fatal("Online debe reflejar connected=false")
	}
}

// The detail page must work through the real router: chi parameters, the hub
// guard and the static /hub/sites route all have a say in that path.
func TestHubSiteDetailRoute(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()

	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "hx_a_b", Color: "#f59e0b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/montesol")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	// The remote figures, the site name and its own stream endpoint.
	for _, want := range []string{"Montesol", "/hub/montesol/stream", "64"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en el detalle", want)
		}
	}

	// The management page is a static route and must still win over {site}.
	rec = ajustesGetPath(t, r, cookie, "/hub/sites")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Montesol") {
		t.Fatalf("/hub/sites roto: status %d", rec.Code)
	}

	// An unknown installation says so instead of rendering an empty dashboard.
	rec = ajustesGetPath(t, r, cookie, "/hub/no-existe")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("instalación desconocida: status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "no está en el hub") {
		t.Fatal("falta la explicación de instalación desconocida")
	}
}

// A site that stops answering must produce an explicit page, not a dashboard
// full of dashes that reads as "this house produced nothing".
func TestHubSiteDetailUnreachable(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer dead.Close()

	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Casa", URL: dead.URL, Token: "hx_viejo", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/casa")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "rechazado el token") {
		t.Fatal("un 401 del sitio debe decir que el token ya no vale")
	}
}

func TestSplitSitePath(t *testing.T) {
	cases := []struct{ in, key, sub string }{
		{"/hub/montesol", "montesol", "/"},
		{"/hub/montesol/bateria", "montesol", "/bateria"},
		{"/hub/montesol/ui/heat-day", "montesol", "/ui/heat-day"},
		{"/hub", "", ""},
		{"/hub/", "", ""},
		{"/bateria", "", ""},
	}
	for _, c := range cases {
		key, sub := splitSitePath(c.in)
		if key != c.key || sub != c.sub {
			t.Fatalf("splitSitePath(%q) = (%q, %q), esperado (%q, %q)", c.in, key, sub, c.key, c.sub)
		}
	}
}

// The menu of a detail view must stay inside the hub, and the installation's
// own dashboard entry must not light up on every page below it.
func TestNavEntriesForSiteView(t *testing.T) {
	items := navEntriesForProps(pageProps{SiteBase: "/hub/montesol", HubOn: true})
	var paths []string
	for _, it := range items {
		paths = append(paths, it.Path)
	}
	want := []string{"/hub/montesol", "/hub/montesol/bateria", "/hub/montesol/historico", "/hub"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("menú del sitio: %v", paths)
	}
	if !navItemActive("/hub/montesol", items[0]) {
		t.Fatal("el panel debe estar activo en su propia ruta")
	}
	if navItemActive("/hub/montesol/bateria", items[0]) {
		t.Fatal("el panel no debe quedar activo en las páginas de debajo")
	}
	if !navItemActive("/hub/montesol/bateria", items[1]) {
		t.Fatal("la batería debe estar activa en su ruta")
	}
}

// Phase 2: the battery and histórico pages of a registered installation, with
// its own figures, its own links and its own tariffs.
func TestHubSiteBateriaAndHistorico(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/montesol/bateria")
	if rec.Code != http.StatusOK {
		t.Fatalf("batería: status %d", rec.Code)
	}
	body := rec.Body.String()
	// SoC of the remote live read and the battery figures of its day.
	for _, want := range []string{"Montesol", "/hub/montesol/stream", "64"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en la batería del sitio", want)
		}
	}

	rec = ajustesGetPath(t, r, cookie, "/hub/montesol/historico")
	if rec.Code != http.StatusOK {
		t.Fatalf("histórico: status %d", rec.Code)
	}
	body = rec.Body.String()
	// Every link of the page navigates inside the hub, never to the local
	// routes of the hub itself, which hold no readings.
	if !strings.Contains(body, "/hub/montesol/historico?period=") {
		t.Fatal("el selector de periodos debe apuntar dentro del hub")
	}
	if !strings.Contains(body, "/hub/montesol/ui/historico?period=") {
		t.Fatal("el parche de periodo debe apuntar dentro del hub")
	}
	if strings.Contains(body, "@get('/ui/historico") || strings.Contains(body, `href="/historico?period=`) {
		t.Fatal("quedan enlaces a las rutas locales del hub")
	}
	// 18,3 kWh of yesterday plus 11,4 of today: the week comes from the
	// remote history, not from the hub's empty database.
	if !strings.Contains(body, "29,7") {
		t.Fatal("el histórico no suma los días remotos")
	}
}

// The period navigation patch of a detail view must answer with the body
// fragment, like the installation's own /ui/historico does.
func TestHubSiteHistoricoPatch(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Casa", URL: site.URL, Token: "t", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/casa/ui/historico?period=mes&anchor="+time.Now().Format("2006-01-02"))
	if rec.Code != http.StatusOK {
		t.Fatalf("parche: status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "hist-body") {
		t.Fatal("el parche debe traer la región hist-body")
	}

	// The day chip of the heatmap reads the remote day, not the hub's.
	rec = ajustesGetPath(t, r, cookie, "/hub/casa/ui/heat-day?date="+time.Now().Format("2006-01-02"))
	if rec.Code != http.StatusOK {
		t.Fatalf("heat-day: status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "heat-pop") {
		t.Fatal("el chip del día debe traer su región")
	}
}

// The Datastar menu re-renders through /ui/nav, which clones the request with
// the target path and no route parameters: the detail pages must still resolve.
func TestHubSitePagesResolveThroughNavPatch(t *testing.T) {
	u := hubTestUI(t)
	for path, want := range map[string]bool{
		"/hub/montesol":           true,
		"/hub/montesol/bateria":   true,
		"/hub/montesol/historico": true,
		"/hub/sites":              false,
		"/hub/montesol/stream":    false,
	} {
		if got := u.pageHandler(path) != nil; got != want {
			t.Fatalf("pageHandler(%q) resuelto = %v, esperado %v", path, got, want)
		}
	}
}

// The figures of the day must be the installation's own consolidated KPIs, not
// an integration of its curve: showing a different number in the hub than on
// the installation is the drift this view exists to avoid.
func TestRemoteDashboardUsesTheSiteKpis(t *testing.T) {
	srv := remoteSite(t)
	defer srv.Close()

	m, err := buildRemoteDashboard(context.Background(), hub.Target{
		Name: "Montesol", URL: srv.URL, Token: "t", Mode: db.ModePull,
	}, newPalette())
	if err != nil {
		t.Fatalf("modelo remoto: %v", err)
	}
	if m.Kpis.ProductionKwh != 11.4 || m.Kpis.ConsumptionKwh != 9.8 {
		t.Fatalf("los KPIs no vienen del sitio: %+v", m.Kpis)
	}
	if m.Kpis.BatteryChargedKwh != 4.2 || m.Kpis.BatteryDischargedKwh != 3.9 {
		t.Fatalf("batería del día: %+v", m.Kpis)
	}
	if m.Kpis.AutoconsumoPct != 88.6 {
		t.Fatalf("autoconsumo: %v", m.Kpis.AutoconsumoPct)
	}
	if m.Kpis.Soc != 64 {
		t.Fatalf("el SoC debe seguir al dato en vivo: %v", m.Kpis.Soc)
	}
}

// A site that cannot serve KPIs still gets a page: the curve is integrated as
// an approximation instead of leaving the day empty.
func TestRemoteDashboardFallsBackToTheSeries(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/solar/live", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"connected":true,"production":2.0,"soc":50,"at":720}`))
	})
	mux.HandleFunc("/api/solar/day", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[{"t":600,"production":2.0,"consumption":1.0,"soc":50},{"t":720,"production":2.0,"consumption":1.0,"soc":50}]}`))
	})
	mux.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"topology":{}}`))
	})
	mux.HandleFunc("/api/solar/kpis", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	m, err := buildRemoteDashboard(context.Background(), hub.Target{
		Name: "Casa", URL: srv.URL, Token: "t", Mode: db.ModePull,
	}, newPalette())
	if err != nil {
		t.Fatalf("sin KPIs no debe fallar: %v", err)
	}
	if m.Kpis.ProductionKwh <= 0 {
		t.Fatalf("la integración de respaldo no produjo nada: %+v", m.Kpis)
	}
}
