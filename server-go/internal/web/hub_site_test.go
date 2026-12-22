package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[{"min":480,"solis":0.8},{"min":720,"solis":3.1}]}`))
	})
	mux.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"topology":{"inverters":[{"key":"solis","name":"Solis"}],"battery":{"enabled":true,"capacityKwh":10.2}}}`))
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
