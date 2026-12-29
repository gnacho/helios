package web

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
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

// solarSiteMux serves the solar reads a detail page needs from a remote
// installation. The charger tests add the charger endpoints on top of it.
func solarSiteMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/solar/live", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"connected":true,"production":3.1,"soc":64,"batteryPower":1.2,"at":720}`))
	})
	mux.HandleFunc("/api/solar/day", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[{"t":480,"solis":0.5,"inverters":{"solis":0.5,"huawei":0.3},"production":0.8,"consumption":0.5,"grid":-0.3,"soc":40},{"t":720,"solis":2.0,"inverters":{"solis":2.0,"huawei":1.1},"production":3.1,"consumption":1.2,"grid":-1.9,"soc":64}]}`))
	})
	mux.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"topology":{"inverters":[{"key":"solis","name":"Solis"},{"key":"huawei","name":"Huawei"}],"battery":{"enabled":true,"capacityKwh":10.2}},"priceImportEur":0.21,"priceExportEur":0.07,"co2KgPerKwh":0.25}`))
	})
	mux.HandleFunc("/api/solar/kpis", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","productionKwh":11.4,"consumptionKwh":9.8,"gridImportKwh":2.1,"gridExportKwh":1.3,"batteryChargedKwh":4.2,"batteryDischargedKwh":3.9,"soc":64,"autoconsumoPct":88.6}`))
	})
	// History with the camelCase keys the endpoint really answers. The week
	// window ends yesterday (the day in progress is not closed), so the
	// figures to check are D-1..D-3: production 10 + 5 + 3 = 18 kWh, split
	// 6+3+2 = 11 for Solis and 4+2+1 = 7 for Huawei.
	mux.HandleFunc("/api/solar/history", func(w http.ResponseWriter, r *http.Request) {
		day := func(n int) string { return time.Now().AddDate(0, 0, -n).Format("2006-01-02") }
		_, _ = w.Write([]byte(`{"from":"","to":"","total":4,"limit":1000,"offset":0,"days":[
			{"date":"` + day(3) + `","productionKwh":3.0,"consumptionKwh":2.0,"gridImportKwh":1.0,"gridExportKwh":0.5,"batteryChargedKwh":1.0,"batteryDischargedKwh":0.8,"solisKwh":2.0,"invertersKwh":{"solis":2.0,"huawei":1.0},"autoconsumoPct":83.3},
			{"date":"` + day(2) + `","productionKwh":5.0,"consumptionKwh":4.0,"gridImportKwh":1.5,"gridExportKwh":1.0,"batteryChargedKwh":2.0,"batteryDischargedKwh":1.6,"solisKwh":3.0,"invertersKwh":{"solis":3.0,"huawei":2.0},"autoconsumoPct":80.0},
			{"date":"` + day(1) + `","productionKwh":10.0,"consumptionKwh":6.0,"gridImportKwh":2.0,"gridExportKwh":4.0,"batteryChargedKwh":3.0,"batteryDischargedKwh":2.4,"solisKwh":6.0,"invertersKwh":{"solis":6.0,"huawei":4.0},"autoconsumoPct":60.0},
			{"date":"` + day(0) + `","productionKwh":11.4,"consumptionKwh":9.8,"gridImportKwh":2.1,"gridExportKwh":1.3,"batteryChargedKwh":4.2,"batteryDischargedKwh":3.9,"solisKwh":7.4,"invertersKwh":{"solis":7.4,"huawei":4.0},"autoconsumoPct":88.6}]}`))
	})
	return mux
}

// remoteSite serves the three reads a detail dashboard needs.
func remoteSite(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(solarSiteMux())
}

// remoteChargerSite serves the solar reads plus a charger with an active
// state, a day curve and a history, so the read-only hub charger page can be
// exercised end to end.
func remoteChargerSite(t *testing.T) *httptest.Server {
	t.Helper()
	mux := solarSiteMux()
	mux.HandleFunc("/api/charger/state", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"active":true,"chargers":[{"key":"main","name":"Coche","charging":true,"connected":true,"powerKw":2.6,"powerKnown":true}]}`))
	})
	mux.HandleFunc("/api/charger/day", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[{"t":480,"kw":0},{"t":720,"kw":2.6},{"t":840,"kw":2.6},{"t":960,"kw":0}],"day_kwh":5.2,"total_kwh":123.4}`))
	})
	mux.HandleFunc("/api/charger/history", func(w http.ResponseWriter, r *http.Request) {
		day := func(n int) string { return time.Now().AddDate(0, 0, -n).Format("2006-01-02") }
		_, _ = w.Write([]byte(`{"from":"","to":"","days":[{"date":"` + day(1) + `","kwh":5.2,"pvKwh":4.1},{"date":"` + day(2) + `","kwh":3.1,"pvKwh":2.0}],"times":{}}`))
	})
	return httptest.NewServer(mux)
}

// remoteChargerImageSite is remoteChargerSite plus a charger picture: the
// state reports hasImage and /api/charger/image/{key} serves the bytes with a
// Content-Type and an ETag, revalidating like the real installation does.
func remoteChargerImageSite(t *testing.T) *httptest.Server {
	t.Helper()
	mux := solarSiteMux()
	mux.HandleFunc("/api/charger/state", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"active":true,"chargers":[{"key":"main","name":"Coche","charging":true,"connected":true,"powerKw":2.6,"powerKnown":true,"hasImage":true}]}`))
	})
	mux.HandleFunc("/api/charger/day", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[{"t":480,"kw":0},{"t":720,"kw":2.6},{"t":840,"kw":2.6},{"t":960,"kw":0}],"day_kwh":5.2,"total_kwh":123.4}`))
	})
	mux.HandleFunc("/api/charger/history", func(w http.ResponseWriter, r *http.Request) {
		day := func(n int) string { return time.Now().AddDate(0, 0, -n).Format("2006-01-02") }
		_, _ = w.Write([]byte(`{"from":"","to":"","days":[{"date":"` + day(1) + `","kwh":5.2,"pvKwh":4.1},{"date":"` + day(2) + `","kwh":3.1,"pvKwh":2.0}],"times":{}}`))
	})
	mux.HandleFunc("/api/charger/image/main", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("ETag", `"png-1"`)
		w.Header().Set("Cache-Control", "no-cache")
		if r.Header.Get("If-None-Match") == `"png-1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte("imagen-de-coche"))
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
	if len(m.Series.Points) != 2 {
		t.Fatalf("serie del día: %d puntos", len(m.Series.Points))
	}
	if len(m.Invs) != 2 || m.Invs[0].Key != "solis" || m.Invs[1].Key != "huawei" {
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
	// A connected installation must be marked live: the green dot and the
	// figures, not the degraded "Sin conexión" state (#338).
	if !d.LiveConnected {
		t.Fatal("una instalación conectada debe marcar LiveConnected")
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
		{"/hub/montesol/battery", "montesol", "/battery"},
		{"/hub/montesol/ui/heat-day", "montesol", "/ui/heat-day"},
		{"/hub/montesol/inverters/history", "montesol", "/inverters/history"},
		{"/hub", "", ""},
		{"/hub/", "", ""},
		{"/battery", "", ""},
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
	// Sin entrada al tablero: el selector de la barra superior abre con el
	// resumen global.
	want := []string{"/hub/montesol", "/hub/montesol/inverters", "/hub/montesol/battery", "/hub/montesol/history"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("menú del sitio: %v", paths)
	}
	if !navItemActive("/hub/montesol", items[0]) {
		t.Fatal("el panel debe estar activo en su propia ruta")
	}
	if navItemActive("/hub/montesol/battery", items[0]) {
		t.Fatal("el panel no debe quedar activo en las páginas de debajo")
	}
	if !navItemActive("/hub/montesol/battery", items[2]) {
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

	rec := ajustesGetPath(t, r, cookie, "/hub/montesol/battery")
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

	rec = ajustesGetPath(t, r, cookie, "/hub/montesol/history")
	if rec.Code != http.StatusOK {
		t.Fatalf("histórico: status %d", rec.Code)
	}
	body = rec.Body.String()
	// Every link of the page navigates inside the hub, never to the local
	// routes of the hub itself, which hold no readings.
	if !strings.Contains(body, "/hub/montesol/history?period=") {
		t.Fatal("el selector de periodos debe apuntar dentro del hub")
	}
	if !strings.Contains(body, "/hub/montesol/ui/history?period=") {
		t.Fatal("el parche de periodo debe apuntar dentro del hub")
	}
	if strings.Contains(body, "@get('/ui/history") || strings.Contains(body, `href="/history?period=`) {
		t.Fatal("quedan enlaces a las rutas locales del hub")
	}
	// 10 + 5 + 3 kWh produced and 6 + 4 + 2 consumed over the three closed
	// days: the week comes from the remote history, not from the hub's empty
	// database. The tag delimiters are part of the match on purpose: a bare
	// "18,0" also shows up inside the SVG paths of the page.
	for _, want := range []string{">18,0<", ">12,0<"} {
		if !strings.Contains(body, want) {
			t.Fatalf("el histórico no suma los días remotos: falta %s", want)
		}
	}
}

// The period navigation patch of a detail view must answer with the body
// fragment, like the installation's own /ui/history does.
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

	rec := ajustesGetPath(t, r, cookie, "/hub/casa/ui/history?period=mes&anchor="+time.Now().Format("2006-01-02"))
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
		"/hub/montesol":                   true,
		"/hub/montesol/battery":           true,
		"/hub/montesol/history":           true,
		"/hub/montesol/inverters":         true,
		"/hub/montesol/inverters/history": true,
		"/hub/sites":                      false,
		"/hub/montesol/stream":            false,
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

// Phase 3: the inverters page of an installation, with its tabs, its curves
// and every link kept inside the hub.
func TestHubSiteInversores(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "t", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/montesol/inverters")
	if rec.Code != http.StatusOK {
		t.Fatalf("inversores: status %d", rec.Code)
	}
	body := rec.Body.String()
	// Both inverters of the installation, including the one whose key is
	// neither solis nor fox.
	for _, want := range []string{"Solis", "Huawei", "Montesol"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en la página de inversores", want)
		}
	}
	// Tabs, curve refresh and the per-inverter history all stay in the hub.
	for _, want := range []string{
		"/hub/montesol/inverters?inv=", "/hub/montesol/ui/inv?inv=",
		"/hub/montesol/ui/inv-charts?key=", "/hub/montesol/inverters/history",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta el enlace %q", want)
		}
	}
	for _, leak := range []string{"@get('/ui/inv-charts", "@get('/ui/inv?", `href="/inverters`} {
		if strings.Contains(body, leak) {
			t.Fatalf("fuga a la ruta local del hub: %q", leak)
		}
	}

	// The curve patch must repaint with the prefix too, or its own 60 s
	// refresh would start asking the hub.
	rec = ajustesGetPath(t, r, cookie, "/hub/montesol/ui/inv-charts?key=huawei")
	if rec.Code != http.StatusOK {
		t.Fatalf("parche de curva: status %d", rec.Code)
	}
	if got := rec.Body.String(); !strings.Contains(got, "/hub/montesol/ui/inv-charts?key=huawei") {
		t.Fatalf("el fragmento repintado perdió el prefijo: %q", firstBytes(got))
	}

	// And the tab swap answers the page region.
	rec = ajustesGetPath(t, r, cookie, "/hub/montesol/ui/inv?inv=compare")
	if rec.Code != http.StatusOK {
		t.Fatalf("cambio de pestaña: status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "inv-body") {
		t.Fatal("el cambio de pestaña debe traer la región inv-body")
	}
}

// The per-inverter history of an installation, read over its API. The hub does
// not ask for a month of curves to fill the split: the daily rows now carry
// invertersKwh, which is what the page reads.
func TestHubSiteInvHistorico(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Montesol", URL: site.URL, Token: "t", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/montesol/inverters/history")
	if rec.Code != http.StatusOK {
		t.Fatalf("histórico por inversor: status %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Huawei") {
		t.Fatal("falta el inversor que no es solis ni fox")
	}
	// 4 + 2 + 1 kWh of Huawei in the week: it only adds up because the daily
	// rows carry invertersKwh; solisKwh/foxKwh could never have reported an
	// inverter that is neither of them.
	for _, want := range []string{">11,0 kWh<", ">7,0 kWh<"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta el reparto por inversor %s", want)
		}
	}
	if !strings.Contains(body, "/hub/montesol/inverters/history?period=") {
		t.Fatal("el selector debe navegar dentro del hub")
	}
	if !strings.Contains(body, "/hub/montesol/ui/inv-historico?period=") {
		t.Fatal("el parche debe apuntar dentro del hub")
	}
	if strings.Contains(body, "@get('/ui/inv-historico") {
		t.Fatal("quedan parches a la ruta local del hub")
	}

	rec = ajustesGetPath(t, r, cookie, "/hub/montesol/ui/inv-historico?period=mes&rev=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("parche: status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invh-body") {
		t.Fatal("el parche debe traer la región invh-body")
	}
}

// With more than one installation registered, every detail page carries a
// switcher that jumps to the same page of the other installation: reading the
// histórico of two houses should not go through the board.
func TestHubSiteSwitcher(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	other := remoteSite(t)
	defer other.Close()
	for name, url := range map[string]string{"Montesol": site.URL, "Casa": other.URL} {
		if _, err := u.HubSites.Create(hub.SaveInput{Name: name, URL: url, Token: "t", Enabled: true}); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}

	body := ajustesGetPath(t, r, cookie, "/hub/montesol/history").Body.String()
	// The other installation, on the page the reader is already on.
	if !strings.Contains(body, `href="/hub/casa/history"`) {
		t.Fatal("el selector debe llevar al histórico de la otra instalación")
	}
	// And itself, marked as the current one.
	if !strings.Contains(body, `href="/hub/montesol/history"`) {
		t.Fatal("el selector debe listar la instalación actual")
	}
	if !strings.Contains(body, `aria-current="page"`) {
		t.Fatal("la instalación actual debe estar marcada")
	}
	if !strings.Contains(body, "Cambiar de instalación") {
		t.Fatal("el selector no se pinta")
	}

	// A single installation still gets it: it is the way back to the global
	// summary, now that the side menu has no board entry.
	u2 := hubTestUI(t)
	u2.HubMode = true
	r2 := hubRouter(u2)
	cookie2 := doLoginAs(t, r2, "nacho", "password1")
	if _, err := u2.HubSites.Create(hub.SaveInput{Name: "Montesol", URL: site.URL, Token: "t", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}
	one := ajustesGetPath(t, r2, cookie2, "/hub/montesol").Body.String()
	if !strings.Contains(one, "Cambiar de instalación") || !strings.Contains(one, `href="/hub"`) {
		t.Fatal("con una sola instalación el selector sigue siendo el camino al resumen global")
	}
}

// TestHubSwitcherInSidebarBeforeMenu (#444): el selector vive debajo del logo
// y antes del menu en la barra lateral; el tablero comparte shell y cambiar
// de instalacion es un patch con view transition, no una recarga.
func TestHubSwitcherStaysInTheHeader(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	other := remoteSite(t)
	defer other.Close()
	for name, url := range map[string]string{"Montesol": site.URL, "Casa": other.URL} {
		if _, err := u.HubSites.Create(hub.SaveInput{Name: name, URL: url, Token: "t", Enabled: true}); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}

	// El tablero sigue a ancho completo, sin sidebar; lleva el selector en la
	// barra superior y cruzar a una instalacion es navegacion completa.
	board := ajustesGetPath(t, r, cookie, "/hub").Body.String()
	if strings.Contains(board, `id="nav-primary"`) {
		t.Fatal("el tablero debe seguir a ancho completo sin sidebar")
	}
	head := betweenMarkers(board, "page-head")
	if !strings.Contains(head, "Cambiar de instalación") || !strings.Contains(head, ">Resumen<") {
		t.Fatal("el tablero debe llevar el selector en la barra superior")
	}
	if strings.Contains(head, "ui/nav?path=%2Fhub%2Fmontesol") {
		t.Fatal("cruzar del tablero a una instalación es navegación completa, no patch")
	}
	if !strings.Contains(board, "@view-transition") {
		t.Fatal("el hub debe activar la view transition cross-document")
	}
	if !strings.Contains(board, `data-hub="1"`) {
		t.Fatal("el body del hub debe llevar data-hub para el fallback de animación")
	}

	// En una instalacion el desplegable vive en la cabecera, junto al titulo
	// (mismo sitio que en el resumen); la barra lateral lleva el nombre de la
	// instalacion como texto plano, sin otro desplegable.
	sitePage := ajustesGetPath(t, r, cookie, "/hub/montesol").Body.String()
	head = betweenMarkers(sitePage, "page-head")
	if !strings.Contains(head, "Cambiar de instalación") || !strings.Contains(head, ">Montesol<") {
		t.Fatal("la cabecera de la instalación debe llevar el selector junto al título")
	}
	if !strings.Contains(head, `href="/hub/casa"`) || !strings.Contains(head, "ui/nav?path=%2Fhub%2Fcasa") {
		t.Fatal("cambiar entre instalaciones debe ser un patch")
	}
	if !strings.Contains(head, `<a href="/hub" class=`) {
		t.Fatal("la vuelta al resumen cruza de marco y debe ser navegación completa")
	}
	nav := betweenMarkers(sitePage, "nav-primary")
	if strings.Contains(nav, "Cambiar de instalación") || strings.Contains(nav, "<details") {
		t.Fatal("la barra lateral no debe llevar desplegable de instalaciones")
	}
	sw := strings.Index(nav, `title="Montesol"`)
	menu := strings.Index(nav, `<nav data-sb="side"`)
	if sw < 0 || menu < 0 || sw > menu {
		t.Fatalf("el nombre de la instalación debe ir bajo el logo y antes del menu (nombre=%d menu=%d)", sw, menu)
	}

	var b strings.Builder
	pp := pageProps{Lang: "es", HubOnly: true, Path: "/hub/montesol", SiteName: "Montesol", SiteSwitch: []siteSwitchItem{{Name: "Montesol", Href: "/hub/montesol"}}}
	if err := sidebar(pp, true).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	rail := b.String()
	if !strings.Contains(rail, `title="Montesol"`) || strings.Contains(rail, "Cambiar de instalación") || strings.Contains(rail, "<details") {
		t.Fatal("el rail colapsado debe llevar el nombre de la instalación sin desplegable")
	}

	patch := ajustesGetPath(t, r, cookie, "/ui/nav?path=/settings").Body.String()
	if !strings.Contains(patch, "useViewTransition true") {
		t.Fatal("el parche de navegación debe animar el contenido con view transition")
	}
}

// An installation that cannot be opened still has a story to tell: the hub
// shows when it last read it and what it said. A push installation is the
// clearest case, because its detail can never be read but its figures arrive
// anyway.
func TestHubSiteErrorShowsLastKnown(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site, err := u.HubSites.Create(hub.SaveInput{Name: "Montesol", Mode: "push", Enabled: true})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	u.Board.Accept(site.ID, sampleSummary(), time.Now().Add(-7*time.Minute))

	rec := ajustesGetPath(t, r, cookie, "/hub/montesol")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, esperado 409 de instalación que solo envía", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Última lectura conocida") {
		t.Fatal("falta la última lectura conocida")
	}
	if !strings.Contains(body, "hace 7 min") {
		t.Fatalf("la antigüedad de la lectura no se dice")
	}
	// The figures of that reading, not of the hub's own empty database.
	for _, want := range []string{"7,5 kWh", "9,2 kWh"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta la cifra %s de la última lectura", want)
		}
	}
	if !strings.Contains(body, `href="/hub/montesol"`) {
		t.Fatal("falta el botón de reintentar sobre la misma página")
	}

	// Without any previous reading the page claims nothing.
	u2 := hubTestUI(t)
	u2.HubMode = true
	r2 := hubRouter(u2)
	cookie2 := doLoginAs(t, r2, "nacho", "password1")
	if _, err := u2.HubSites.Create(hub.SaveInput{Name: "Montesol", Mode: "push", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if strings.Contains(ajustesGetPath(t, r2, cookie2, "/hub/montesol").Body.String(), "Última lectura conocida") {
		t.Fatal("sin lectura previa no se puede afirmar una")
	}
}

// Two things that made the frame of a detail view read wrong, both reported
// from the real hub: the heading said "Hub" on every page of every
// installation, and the switcher survived navigation because it sat outside
// the regions the nav patch repaints.
func TestHubSiteFrameTravelsWithThePage(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	other := remoteSite(t)
	defer other.Close()
	for name, url := range map[string]string{"Montesol": site.URL, "Casa": other.URL} {
		if _, err := u.HubSites.Create(hub.SaveInput{Name: name, URL: url, Token: "t", Enabled: true}); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}

	// The heading of each page of an installation is that page, not "Hub".
	for path, want := range map[string]string{
		"/hub/montesol":           "Hoy",
		"/hub/montesol/history":   "Histórico",
		"/hub/montesol/inverters": "Inversor",
		"/hub":                    "Hub",
	} {
		body := ajustesGetPath(t, r, cookie, path).Body.String()
		head := betweenMarkers(body, "page-head")
		if head == "" {
			t.Fatalf("%s: no se encuentra la región page-head", path)
		}
		if !strings.Contains(head, want) {
			t.Fatalf("%s: el encabezado no dice %q", path, want)
		}
		if path != "/hub" && strings.Contains(head, ">Hub<") {
			t.Fatalf("%s: el encabezado sigue diciendo Hub", path)
		}
	}

	// El selector vive en la cabecera junto al título (page-head) y la barra
	// lateral muestra el nombre en texto plano; un patch repinta las dos (#444).
	page := ajustesGetPath(t, r, cookie, "/hub/montesol").Body.String()
	if !strings.Contains(betweenMarkers(page, "page-head"), "Cambiar de instalación") {
		t.Fatal("el selector debe viajar dentro de page-head")
	}
	if strings.Contains(betweenMarkers(page, "nav-primary"), "Cambiar de instalación") {
		t.Fatal("la barra lateral no debe llevar el selector")
	}

	// And the patch itself proves it: going to the hub's own settings from an
	// installation must repaint a sidebar whose switcher no longer names it.
	rec := ajustesGetPath(t, r, cookie, "/ui/nav?path=/settings")
	if rec.Code != http.StatusOK {
		t.Fatalf("parche de navegación: status %d", rec.Code)
	}
	patch := rec.Body.String()
	if !strings.Contains(patch, "selector #page-head") {
		t.Fatal("el parche de navegación debe traer page-head")
	}
	if strings.Contains(patch, `aria-current="page"`) || !strings.Contains(patch, ">"+T("es", "hub.siteBoard")+"<") {
		t.Fatal("en los ajustes del hub el selector no puede seguir marcando la instalación anterior")
	}
	// Going the other way it must appear.
	patch = ajustesGetPath(t, r, cookie, "/ui/nav?path=/hub/montesol").Body.String()
	if !strings.Contains(patch, "Cambiar de instalación") {
		t.Fatal("al entrar en una instalación el selector debe llegar en el parche")
	}
}

// betweenMarkers returns what a page put inside one of the regions the nav
// patch replaces.
func betweenMarkers(body, region string) string {
	start := strings.Index(body, "<!--#"+region+"-->")
	end := strings.Index(body, "<!--/#"+region+"-->")
	if start < 0 || end < 0 || end < start {
		return ""
	}
	return body[start:end]
}

// A hub has no dashboard of its own, and the route guard that says so lives on
// the routes, not on the handlers. The menu patches through /ui/nav, which
// calls the handler directly, so the logo used to paint the hub's own empty
// dashboard (asking /ui/stream, which a hub answers with 503) inside whatever
// frame you were on. Reported from the real hub as "it does odd things".
func TestHubNavPatchRefusesLocalPages(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	for _, path := range []string{"/", "/inverters", "/battery", "/history", "/charger"} {
		rec := ajustesGetPath(t, r, cookie, "/ui/nav?path="+path)
		if rec.Code == http.StatusOK {
			t.Fatalf("%s: el hub no debe renderizar una página de instalación (status %d)", path, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "/ui/stream") {
			t.Fatalf("%s: el parche trae el stream local, que en el hub da 503", path)
		}
	}
	// What it must keep serving.
	for _, path := range []string{"/hub", "/settings"} {
		if rec := ajustesGetPath(t, r, cookie, "/ui/nav?path="+path); rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
	}
	// And the logo goes to the global board, not to a dashboard that is not there.
	body := ajustesGetPath(t, r, cookie, "/hub").Body.String()
	if !strings.Contains(body, `<a href="/hub"`) || strings.Contains(body, `href="/" `) {
		t.Fatal("el logo del hub debe llevar al resumen global")
	}
}

// The day curve and the battery charts repaint themselves every minute. Inside
// the hub they used to ask the hub's own /ui/day-chart and /ui/bat-charts,
// which the route guard answers with a redirect to the board: the fragment
// never came back. They must carry the site prefix and be served there.
func TestHubSiteChartFragmentsKeepThePrefix(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Montesol", URL: site.URL, Token: "t", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}

	for path, want := range map[string]string{
		"/hub/montesol":         "@get('/hub/montesol/ui/day-chart')",
		"/hub/montesol/battery": "@get('/hub/montesol/ui/bat-charts')",
	} {
		// templ escapes the quotes of the attribute, so read it as a browser would.
		body := html.UnescapeString(ajustesGetPath(t, r, cookie, path).Body.String())
		if !strings.Contains(body, want) {
			t.Fatalf("%s: no refresca con %s", path, want)
		}
		if strings.Contains(body, `@get('/ui/day-chart')`) || strings.Contains(body, `@get('/ui/bat-charts')`) {
			t.Fatalf("%s: sigue pidiendo el fragmento local del hub", path)
		}
	}

	// And those paths answer with the fragment, not with the whole page.
	for path, sel := range map[string]string{
		"/hub/montesol/ui/day-chart":  "day-chart",
		"/hub/montesol/ui/bat-charts": "bat-power",
	} {
		rec := ajustesGetPath(t, r, cookie, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "selector #"+sel) {
			t.Fatalf("%s: el parche no trae #%s", path, sel)
		}
		if strings.Contains(body, "<!--#nav-primary-->") {
			t.Fatalf("%s: devolvió la página entera en lugar del fragmento", path)
		}
	}
}

// Every link of a detail view has to stay inside the installation. A link to
// /battery or /inverters works on an installation and, inside the hub, is
// answered by the route guard with a redirect to the board: clicking a card of
// a house threw you out of it. Found by reading the real hub.
func TestHubSitePagesLeakNoLocalLinks(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Montesol", URL: site.URL, Token: "t", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}

	// The hub's own pages, the session and the static assets are not leaks.
	allowed := func(href string) bool {
		switch {
		case strings.HasPrefix(href, "/hub"), href == "/settings", href == "/logout":
			return true
		case strings.HasPrefix(href, "/assets"), strings.HasPrefix(href, "/icons"):
			return true
		case strings.HasSuffix(href, ".png"), strings.HasSuffix(href, ".svg"), strings.HasSuffix(href, ".webmanifest"):
			return true
		}
		return false
	}
	hrefs := regexp.MustCompile(`href="(/[^"#]*)"`)
	for _, path := range []string{
		"/hub/montesol",
		"/hub/montesol/battery",
		"/hub/montesol/history",
		"/hub/montesol/inverters",
		"/hub/montesol/inverters/history",
	} {
		body := html.UnescapeString(ajustesGetPath(t, r, cookie, path).Body.String())
		var leaks []string
		for _, m := range hrefs.FindAllStringSubmatch(body, -1) {
			if !allowed(m[1]) {
				leaks = append(leaks, m[1])
			}
		}
		if len(leaks) > 0 {
			t.Fatalf("%s: enlaces que sacan de la instalación: %v", path, leaks)
		}
	}
}

// The charger page of a remote installation shows its figures, read-only, and
// the menu of the site offers it because that site has an active charger.
func TestHubSiteCargador(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteChargerSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/montesol/charger")
	if rec.Code != http.StatusOK {
		t.Fatalf("cargador: status %d", rec.Code)
	}
	body := rec.Body.String()
	// The charger name, its current power, today's energy and the lifetime
	// total, all reported by the remote installation. The tag delimiters are
	// part of the match on purpose: a bare "5,2" would also match inside a
	// larger number or an SVG path.
	for _, want := range []string{">Coche<", ">2,60 kW<", ">5,2 kWh<", ">123,4 kWh<"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en la página del cargador", want)
		}
	}
	// The menu carries the charger entry, pointing inside the hub.
	if !strings.Contains(body, "/hub/montesol/charger") {
		t.Fatal("el menú no ofrece la página del cargador")
	}
}

// An installation that does not report its charger controls (a version older
// than the hub control) keeps the read-only page, even for a hub admin: the
// action endpoint, the image upload, the amps and the power button are absent.
func TestHubSiteCargadorReadOnly(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteChargerSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	body := ajustesGetPath(t, r, cookie, "/hub/montesol/charger").Body.String()
	// charger/action is the post that drives the charger and charger-image the
	// photo upload: without controls in the state neither may exist here.
	for _, want := range []string{"charger/action", "charger-image"} {
		if strings.Contains(body, want) {
			t.Fatalf("la página de solo lectura contiene un control de escritura: %q", want)
		}
	}
}

// A site without a charger neither offers the menu entry nor renders the page:
// the direct URL explains why instead of returning a mute 404.
func TestHubSiteCargadorWithoutCharger(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	mux := solarSiteMux()
	mux.HandleFunc("/api/charger/state", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"active":false,"chargers":[]}`))
	})
	site := httptest.NewServer(mux)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	// The dashboard menu must not offer the charger entry.
	if strings.Contains(ajustesGetPath(t, r, cookie, "/hub/montesol").Body.String(), "/hub/montesol/charger") {
		t.Fatal("un sitio sin cargador no debe ofrecer la página del cargador en el menú")
	}

	// The direct URL explains why instead of a mute 404.
	rec := ajustesGetPath(t, r, cookie, "/hub/montesol/charger")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cargador sin cargador: status %d, esperado 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "no tiene cargador") {
		t.Fatal("falta la explicación de que el sitio no tiene cargador")
	}
}

// TestHubSiteCargadorOffersEveryCharger: the house that prompted this has two
// chargers, and the real installation answers with both. The page builds both
// panels so the mobile pager can swipe between them (#434), the second charger
// is reachable by clicking, and inside the hub its link carries the site
// prefix or it lands on the hub's own /charger, which does not exist.
func TestHubSiteCargadorOffersEveryCharger(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	mux := solarSiteMux()
	mux.HandleFunc("/api/charger/state", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"active":true,"chargers":[` +
			`{"key":"main","name":"Cargador de pared","charging":true,"connected":true,"powerKw":2.6,"powerKnown":true},` +
			`{"key":"c2","name":"Cargador portatil","charging":false,"connected":false}]}`))
	})
	mux.HandleFunc("/api/charger/day", func(w http.ResponseWriter, req *http.Request) {
		// Each charger reports its own figures, so the page proves it read the
		// one the tab asked for and not always the first.
		if req.URL.Query().Get("charger") == "c2" {
			_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[],"day_kwh":20.6,"total_kwh":248.1}`))
			return
		}
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[],"day_kwh":0,"total_kwh":504.7}`))
	})
	mux.HandleFunc("/api/charger/history", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"from":"","to":"","days":[],"times":{}}`))
	})
	site := httptest.NewServer(mux)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Casa", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/casa/charger")
	if rec.Code != http.StatusOK {
		t.Fatalf("cargador: status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Cargador de pared</span>", "Cargador portatil</span>"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta la pestaña %q: el segundo cargador no se puede alcanzar", want)
		}
	}
	if !strings.Contains(body, "/hub/casa/charger?tab=c2") {
		t.Errorf("el enlace del segundo cargador no lleva el prefijo del sitio")
	}
	if !strings.Contains(body, ">504,7 kWh<") {
		t.Errorf("la pestaña por defecto no muestra las cifras de su cargador")
	}
	// Both chargers are already painted in the pager track, so the swipe works
	// on a phone (#434).
	for _, want := range []string{"data-pager", `data-panel="main"`, `data-panel="c2"`, `data-active="0"`} {
		if !strings.Contains(body, want) {
			t.Errorf("el track del hub no tiene %q: no se puede deslizar", want)
		}
	}
	if !strings.Contains(body, ">248,1 kWh<") {
		t.Errorf("la vecina del track no trae las cifras del segundo cargador")
	}

	// And asking for the second one reads the second one, with the track on
	// its panel.
	rec = ajustesGetPath(t, r, cookie, "/hub/casa/charger?tab=c2")
	if rec.Code != http.StatusOK {
		t.Fatalf("cargador c2: status %d", rec.Code)
	}
	body = rec.Body.String()
	for _, want := range []string{">248,1 kWh<", "data-pager", `data-panel="main"`, `data-active="1"`} {
		if !strings.Contains(body, want) {
			t.Errorf("la página de c2 no tiene %q", want)
		}
	}

	// The in-place tab patch keeps both panels in the track too.
	patch := ajustesGetPath(t, r, cookie, "/hub/casa/ui/chg?tab=c2").Body.String()
	for _, want := range []string{"data-pager", `data-panel="main"`, `data-panel="c2"`, `data-active="1"`} {
		if !strings.Contains(patch, want) {
			t.Errorf("el parche del hub no tiene %q", want)
		}
	}
}

// TestHubSiteCargadorSecondaryFailureKeepsActivePanel: when a secondary
// charger cannot be read, the page degrades to the old single panel instead of
// failing the whole view (#434).
func TestHubSiteCargadorSecondaryFailureKeepsActivePanel(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	mux := solarSiteMux()
	mux.HandleFunc("/api/charger/state", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"active":true,"chargers":[` +
			`{"key":"main","name":"Cargador de pared","charging":false,"connected":true},` +
			`{"key":"c2","name":"Cargador portatil","charging":false,"connected":false}]}`))
	})
	mux.HandleFunc("/api/charger/day", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("charger") == "c2" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[],"day_kwh":0,"total_kwh":504.7}`))
	})
	mux.HandleFunc("/api/charger/history", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"from":"","to":"","days":[],"times":{}}`))
	})
	site := httptest.NewServer(mux)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Casa", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/casa/charger")
	if rec.Code != http.StatusOK {
		t.Fatalf("la página debía degradar, status %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "data-pager") {
		t.Fatal("con un solo panel no debe montarse el pager")
	}
	if !strings.Contains(body, ">504,7 kWh<") {
		t.Fatal("falta el panel del cargador activo")
	}
}

// Con foto, la página del cargador la pinta apuntando a la ruta del hub y esa
// ruta devuelve los bytes con el Content-Type y el ETag del origen, reenviando
// el 304 cuando el navegador revalida con el ETag que ya tiene.
func TestHubSiteCargadorImageWithPhoto(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteChargerImageSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	// La página pinta la foto en su ruta del hub.
	rec := ajustesGetPath(t, r, cookie, "/hub/montesol/charger")
	if rec.Code != http.StatusOK {
		t.Fatalf("cargador: status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "/hub/montesol/charger/image/main") {
		t.Fatal("la página no pinta la foto del cargador en su ruta del hub")
	}

	// La ruta devuelve los bytes con el Content-Type y el ETag del origen.
	rec = ajustesGetPath(t, r, cookie, "/hub/montesol/charger/image/main")
	if rec.Code != http.StatusOK {
		t.Fatalf("imagen: status %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, esperado image/png", got)
	}
	if got := rec.Header().Get("ETag"); got != `"png-1"` {
		t.Fatalf("ETag = %q, esperado \"png-1\"", got)
	}
	if got := rec.Body.String(); got != "imagen-de-coche" {
		t.Fatalf("cuerpo = %q, esperado imagen-de-coche", got)
	}

	// El 304 se reenvía cuando el navegador revalida con el ETag del origen.
	req := httptest.NewRequest("GET", "/hub/montesol/charger/image/main", nil)
	req.AddCookie(cookie)
	req.Header.Set("If-None-Match", `"png-1"`)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("imagen con If-None-Match: status %d, esperado 304", rec.Code)
	}
}

// Sin foto, la página no pinta ningún <img> del cargador y la ruta responde
// 404 sin cuerpo (el origen tampoco la tiene).
func TestHubSiteCargadorImageWithoutPhoto(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	// remoteChargerSite no marca hasImage y no registra /api/charger/image:
	// la petición al origen responde 404 por el propio mux.
	site := remoteChargerSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	body := ajustesGetPath(t, r, cookie, "/hub/montesol/charger").Body.String()
	if strings.Contains(body, "cargador/imagen") {
		t.Fatal("sin foto no debe haber ninguna ruta de imagen del cargador")
	}
	if strings.Contains(body, "chg-photo") {
		t.Fatal("sin foto no debe pintarse el <img> del cargador")
	}

	rec := ajustesGetPath(t, r, cookie, "/hub/montesol/charger/image/main")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("imagen sin foto: status %d, esperado 404", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("el 404 de la imagen debe ir sin cuerpo, llegaron %d bytes", rec.Body.Len())
	}
}

// Con foto, la página del hub sigue siendo una ventana: ni el endpoint de
// acción ni el formulario de subida de foto existen, aunque haya foto que ver.
func TestHubSiteCargadorImageKeepsReadOnly(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	site := remoteChargerImageSite(t)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Montesol", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	body := ajustesGetPath(t, r, cookie, "/hub/montesol/charger").Body.String()
	for _, want := range []string{
		"charger/action",
		"charger-image",
		`enctype="multipart/form-data"`,
		`type="file"`,
	} {
		if strings.Contains(body, want) {
			t.Fatalf("la página de solo lectura contiene un control de escritura: %q", want)
		}
	}
}

// TestChargerHistoryTellsEmptyApartFromZero: the house has months of charger
// rows and a week where the car was never plugged in. Saying "no history yet,
// it builds up day by day" there is wrong twice: the history exists, and the
// sentence promises something that already happened.
func TestChargerHistoryTellsEmptyApartFromZero(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	day := func(n int) string { return time.Now().AddDate(0, 0, -n).Format("2006-01-02") }
	mux := solarSiteMux()
	mux.HandleFunc("/api/charger/state", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"active":true,"chargers":[{"key":"main","name":"Coche","charging":false,"connected":false}]}`))
	})
	mux.HandleFunc("/api/charger/day", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[],"day_kwh":0,"total_kwh":504.7}`))
	})
	// Days on record for the whole week, every one of them at zero.
	rows := ""
	for i := 1; i <= 6; i++ {
		if rows != "" {
			rows += ","
		}
		rows += `{"date":"` + day(i) + `","kwh":0,"pvKwh":0}`
	}
	mux.HandleFunc("/api/charger/history", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"from":"","to":"","days":[` + rows + `],"times":{}}`))
	})
	site := httptest.NewServer(mux)
	defer site.Close()
	if _, err := u.HubSites.Create(hub.SaveInput{
		Name: "Casa", URL: site.URL, Token: "hx_a_b", Enabled: true,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	rec := ajustesGetPath(t, r, cookie, "/hub/casa/charger")
	if rec.Code != http.StatusOK {
		t.Fatalf("cargador: status %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "No hubo cargas en este periodo") {
		t.Errorf("una semana con días a cero debería decir que no hubo cargas")
	}
	if strings.Contains(body, "Sin histórico todavía") {
		t.Errorf("hay días registrados: no puede decir que no hay histórico")
	}
}
