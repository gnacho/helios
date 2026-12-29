package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"helios-server/internal/hub"
)

// TestHubUserChipOpensSettings (#381): in the hub the user chip is a plain
// link to the settings page. The installations list and the logout live in
// Settings, so the top bar carries neither.
func TestHubUserChipOpensSettings(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")
	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Casa", URL: "http://casa", Token: "t", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	u.Board.SetFetch(func(context.Context, *http.Client, string, string) (*hub.Summary, error) {
		return sampleSummary(), nil
	})
	body := ajustesGetPath(t, r, cookie, "/hub").Body.String()
	main := strings.Index(body, `id="page"`)
	if main < 0 {
		t.Fatal("no hay #page")
	}
	chrome := body[:main]
	if !strings.Contains(chrome, `<a href="/settings"`) {
		t.Error("el chip del usuario debe enlazar a /settings")
	}
	for _, gone := range []string{`href="/hub/sites"`, `action="/logout"`} {
		if strings.Contains(chrome, gone) {
			t.Errorf("la barra superior ya no debe llevar %s", gone)
		}
	}

	ajustes := ajustesGetPath(t, r, cookie, "/settings").Body.String()
	for _, want := range []string{`href="/hub/sites"`, `action="/logout"`} {
		if !strings.Contains(ajustes, want) {
			t.Errorf("Ajustes del hub debe llevar %s", want)
		}
	}
	// A user who is not an admin cannot manage the installations, so the
	// section that sends there is not offered.
	user := doLoginAs(t, r, "pepe", "password2")
	if strings.Contains(ajustesGetPath(t, r, user, "/settings").Body.String(), `href="/hub/sites"`) {
		t.Error("un usuario sin rol admin no debe ver la gestión de instalaciones")
	}
}

// TestHubBoardRefreshesItself (#436): el tablero se pintaba una vez y las
// cifras se quedaban congeladas hasta recargar. Ahora un intervalo pide su
// fragmento y el fragmento parchea el contenedor, no la pagina entera.
func TestHubBoardRefreshesItself(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")
	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Casa", URL: "http://casa", Token: "t", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	u.Board.SetFetch(func(context.Context, *http.Client, string, string) (*hub.Summary, error) {
		return sampleSummary(), nil
	})
	body := ajustesGetPath(t, r, cookie, "/hub").Body.String()
	if !strings.Contains(body, `id="hub-board"`) {
		t.Fatal("el tablero debe llevar su contenedor #hub-board")
	}
	if !strings.Contains(body, "data-on-interval__duration.30s") || !strings.Contains(body, "/hub/ui/board") {
		t.Fatal("el tablero debe pedir su fragmento periodicamente")
	}
	rec := ajustesGetPath(t, r, cookie, "/hub/ui/board")
	if rec.Code != http.StatusOK {
		t.Fatalf("parche del tablero: %d", rec.Code)
	}
	patch := rec.Body.String()
	for _, want := range []string{"datastar-patch-elements", "selector #hub-board", "mode inner", "Casa"} {
		if !strings.Contains(patch, want) {
			t.Errorf("el parche del tablero debe llevar %q", want)
		}
	}
	if strings.Contains(patch, "<html") || strings.Contains(patch, `id="page"`) {
		t.Error("el parche debe llevar solo el fragmento del tablero, no la pagina entera")
	}
}

// TestBuildHubGlobal (#382): ratios come from the summed energy, live power
// only from the sites that answer, and the share bar splits today's
// production.
func TestBuildHubGlobal(t *testing.T) {
	c1, c2 := 1.5, 2.0
	v := hubView{
		pageProps: pageProps{Lang: "es"},
		Cards: []hubCardView{
			{Name: "Casa", Color: "#0af", State: hub.StateOK, Live: &hub.Live{ProductionKw: 3, ConsumptionKw: &c1, HaOnline: true},
				HasToday: true, Today: hub.Day{ProductionKwh: 30, AutoconsumoPct: 20, ConsumptionKwh: 15, AutosuficienciaPct: 80}},
			{Name: "Montesol", State: hub.StateOK, Live: &hub.Live{ProductionKw: 1, ConsumptionKw: &c2, HaOnline: true},
				HasToday: true, Today: hub.Day{ProductionKwh: 10, AutoconsumoPct: 40, ConsumptionKwh: 5, AutosuficienciaPct: 60}},
			{Name: "Caida", State: hub.StateOffline, Live: &hub.Live{ProductionKw: 9, HaOnline: false}},
		},
		HasToday: 2,
		Totals:   hub.Day{ProductionKwh: 40, ConsumptionKwh: 20, GridImportKwh: 0, GridExportKwh: 0},
	}
	g := buildHubGlobal(v)
	if g.Online != 2 || g.Total != 3 {
		t.Fatalf("online %d/%d", g.Online, g.Total)
	}
	if g.LiveN != 2 || g.LiveProdKw != 4 || !g.LiveConsKnown || g.LiveConsKw != 3.5 {
		t.Fatalf("vivo mal sumado: %+v", g)
	}
	// (20*30 + 40*10)/40 = 25 % y (80*15 + 60*5)/20 = 75 %. Las cifras de red
	// sumadas darían otra cosa: los porcentajes no se recalculan con ellas.
	if g.Autoconsumo != "25" || g.Autosuf != "75" {
		t.Fatalf("autoconsumo %q autosuficiencia %q", g.Autoconsumo, g.Autosuf)
	}
	if len(g.Shares) != 2 || g.Shares[0].Pct != 75 || g.Shares[1].Pct != 25 {
		t.Fatalf("reparto: %+v", g.Shares)
	}
	if !strings.Contains(g.Shares[1].Style(), "background:#3b82f6") {
		t.Fatalf("sin color debe tomar el siguiente de la paleta: %s", g.Shares[1].Style())
	}
}
