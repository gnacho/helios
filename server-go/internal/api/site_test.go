package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/ha"
	"helios-server/internal/install"
	"helios-server/internal/solar"
	"helios-server/internal/web"
)

func f64(v float64) *float64 { return &v }

func summaryServer(t *testing.T) (*Server, *auth.Auth) {
	t.Helper()
	d := testDB(t)
	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "summary-test-secret"}
	// Sin Home Assistant: el resumen debe salir solo de la base de datos.
	srv := NewServer(a, d, t.TempDir(), solar.New(nil, d), nil, nil, nil, nil, solar.PriceConfig{}, nil)
	return srv, a
}

func getSummary(t *testing.T, srv *Server, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/site/summary", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.handleSiteSummary(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json: %v (body %q)", err, rec.Body.String())
	}
	return rec, body
}

func TestSiteSummaryFromDatabase(t *testing.T) {
	srv, _ := summaryServer(t)
	today := solar.TodayStr()
	if err := srv.DB.KVSet("installName", "Casa"); err != nil {
		t.Fatal(err)
	}
	rows := []db.DailyRow{
		{Date: today, ProductionKwh: f64(10), ConsumptionKwh: f64(20), GridImportKwh: f64(5), GridExportKwh: f64(2)},
		{Date: daysAgo(t, 1), ProductionKwh: f64(6), ConsumptionKwh: f64(9), GridImportKwh: f64(4), GridExportKwh: f64(1)},
		{Date: daysAgo(t, 6), ProductionKwh: f64(4), ConsumptionKwh: f64(8), GridImportKwh: f64(4), GridExportKwh: f64(0)},
		{Date: daysAgo(t, 20), ProductionKwh: f64(100), ConsumptionKwh: f64(50), GridImportKwh: f64(0), GridExportKwh: f64(50)},
	}
	for _, r := range rows {
		if err := srv.DB.UpsertDaily(r); err != nil {
			t.Fatalf("daily %s: %v", r.Date, err)
		}
	}

	rec, body := getSummary(t, srv, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := body["contract"].(float64); got != 1 {
		t.Fatalf("contract = %v", got)
	}
	site := body["site"].(map[string]any)
	if site["name"] != "Casa" || site["version"] == "" {
		t.Fatalf("site = %v", site)
	}

	todayBody := body["today"].(map[string]any)
	if todayBody["date"] != today || todayBody["production_kwh"].(float64) != 10 {
		t.Fatalf("today = %v", todayBody)
	}
	if todayBody["autoconsumo_pct"].(float64) != 80 {
		t.Fatalf("autoconsumo = %v, quiero 80", todayBody["autoconsumo_pct"])
	}
	if todayBody["autosuficiencia_pct"].(float64) != 75 {
		t.Fatalf("autosuficiencia = %v, quiero 75", todayBody["autosuficiencia_pct"])
	}
	if body["live"] != nil {
		t.Fatalf("sin HA, live debe ser null: %v", body["live"])
	}

	// The windows end yesterday (#334), so today's row is deliberately out of
	// them: the figures below are the rows at -1 and -6 for the week, plus -20
	// for the month. Today still has its own section in the contract.
	windows := body["windows"].(map[string]any)
	w7 := windows["7"].(map[string]any)
	if w7["days_with_data"].(float64) != 2 {
		t.Fatalf("días con datos en 7 = %v, quiero 2", w7["days_with_data"])
	}
	if w7["production_kwh"].(float64) != 10 {
		t.Fatalf("producción 7 = %v, quiero 10", w7["production_kwh"])
	}
	if w7["consumption_kwh"].(float64) != 17 {
		t.Fatalf("consumo 7 = %v, quiero 17", w7["consumption_kwh"])
	}
	if len(w7["daily"].([]any)) != 2 {
		t.Fatalf("puntos en 7 = %d, quiero 2", len(w7["daily"].([]any)))
	}
	w30 := windows["30"].(map[string]any)
	if w30["days_with_data"].(float64) != 3 || w30["production_kwh"].(float64) != 110 {
		t.Fatalf("ventana 30 = %v", w30)
	}
}

func TestSiteSummaryWithoutDataIsNullNotZero(t *testing.T) {
	srv, _ := summaryServer(t)
	rec, body := getSummary(t, srv, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if body["today"] != nil {
		t.Fatalf("sin fila ni HA, today debe ser null: %v", body["today"])
	}
	w7 := body["windows"].(map[string]any)["7"].(map[string]any)
	if w7["days_with_data"].(float64) != 0 || w7["production_kwh"].(float64) != 0 {
		t.Fatalf("ventana vacía = %v", w7)
	}
	if daily, ok := w7["daily"].([]any); !ok || len(daily) != 0 {
		t.Fatalf("daily debe ser lista vacía, no null: %v", w7["daily"])
	}
}

func TestSiteSummaryRequiresTokenOrSession(t *testing.T) {
	d := testDB(t)
	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "summary-test-secret"}
	installStore := install.NewStore()
	installStore.Set(install.ResolveInstall(d))
	extStore := extensions.NewStore()
	extStore.Set(extensions.ResolveConfig(d))
	sol := solar.New(nil, d)
	ext := extensions.New(extStore, d, nil)
	srv := NewServer(a, d, t.TempDir(), sol, nil, ext, extStore, nil, solar.PriceConfig{}, installStore)
	srv.SSE = httpNoop()
	srv.UI = web.New(a, d, sol, nil, installStore, extStore, ext, nil, solar.PriceConfig{}, nil)
	router := srv.Routes()

	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"sin credencial", nil, http.StatusUnauthorized},
		{"token basura", map[string]string{"Authorization": "Bearer hx_zz_zz"}, http.StatusUnauthorized},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/api/site/summary", nil)
		for k, v := range tc.headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s: status = %d, quiero %d", tc.name, rec.Code, tc.want)
		}
	}
}

func TestSiteSummaryAcceptsReadToken(t *testing.T) {
	d := testDB(t)
	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "summary-test-secret"}
	user, err := a.RegisterUser("hub", "hub-password-1", "es", "user")
	if err != nil {
		t.Fatal(err)
	}
	// Formato válido de token, contenido de mentira y entropía baja.
	prefix, secret := strings.Repeat("ab", 6), strings.Repeat("cd", 12)
	if _, err := d.CreateAPIToken(user.ID, "hub", prefix, auth.HashTokenSecret(secret), "read", 0); err != nil {
		t.Fatalf("token: %v", err)
	}
	installStore := install.NewStore()
	installStore.Set(install.ResolveInstall(d))
	extStore := extensions.NewStore()
	extStore.Set(extensions.ResolveConfig(d))
	sol := solar.New(nil, d)
	ext := extensions.New(extStore, d, nil)
	srv := NewServer(a, d, t.TempDir(), sol, nil, ext, extStore, nil, solar.PriceConfig{}, installStore)
	srv.SSE = httpNoop()
	srv.UI = web.New(a, d, sol, nil, installStore, extStore, ext, nil, solar.PriceConfig{}, nil)
	router := srv.Routes()

	req := httptest.NewRequest(http.MethodGet, "/api/site/summary", nil)
	req.Header.Set("Authorization", "Bearer hx_"+prefix+"_"+secret)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json: %v", err)
	}
	if body["contract"].(float64) != 1 {
		t.Fatalf("contract = %v", body["contract"])
	}
}

func daysAgo(t *testing.T, n int) string {
	t.Helper()
	return time.Now().AddDate(0, 0, -n).Format("2006-01-02")
}

// fakeHA implements solar.HAReader with a fixed set of entity states, so the
// Home Assistant branch of the summary can be exercised without a real HA.
type fakeHA struct {
	connected bool
	states    map[string]ha.EntityState
}

func (f fakeHA) GetState(id string) (ha.EntityState, bool) {
	s, ok := f.states[id]
	return s, ok
}

func (f fakeHA) IsConnected() bool { return f.connected }

func (f fakeHA) StatisticsDuringPeriod(string, string, []string, string, []string) (ha.Stats, error) {
	return ha.Stats{}, nil
}

func TestSiteSummaryLiveBranchWithoutTopology(t *testing.T) {
	d := testDB(t)
	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "summary-test-secret"}
	haReader := fakeHA{connected: true, states: map[string]ha.EntityState{}}
	store := install.NewStore()
	store.Set(install.ResolveInstall(d))
	srv := NewServer(a, d, t.TempDir(), solar.New(store, d), haReader, nil, nil, nil, solar.PriceConfig{}, nil)

	payload := srv.buildLive()
	if payload == nil {
		t.Fatal("con HA conectado, live no debe ser null")
	}
	if !payload.HaOnline || payload.Soc != 0 {
		t.Fatalf("live = %+v", payload)
	}
	// Sin topología no hay cifras, pero la rama responde y no se cuelga.
	today := srv.buildToday(solar.TodayStr())
	if today == nil {
		t.Fatal("la rama de HA debe devolver un día, no nil")
	}
}

// TestSiteSummaryWindowsEndYesterday covers #334: the hub board read 22,9 kWh
// for the week where the history page of the same installation said 28,7,
// because the windows of the contract ended today and so always carried a day
// with no consolidated row yet. The rest of the app states the rule at
// history_stats.go: full days and weeks end yesterday.
func TestSiteSummaryWindowsEndYesterday(t *testing.T) {
	srv, _ := summaryServer(t)
	today := solar.TodayStr()

	// A deliberately huge row for today: if it leaks into a window, the
	// figures below cannot possibly match.
	rows := []db.DailyRow{
		{Date: today, ProductionKwh: f64(1000), ConsumptionKwh: f64(1000)},
		{Date: daysAgo(t, 1), ProductionKwh: f64(7), ConsumptionKwh: f64(11)},
		{Date: daysAgo(t, 7), ProductionKwh: f64(5), ConsumptionKwh: f64(9)},
	}
	for _, r := range rows {
		if err := srv.DB.UpsertDaily(r); err != nil {
			t.Fatalf("daily %s: %v", r.Date, err)
		}
	}

	rec, body := getSummary(t, srv, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	yesterday := daysAgo(t, 1)
	windows := body["windows"].(map[string]any)

	for _, c := range []struct {
		key  string
		span int
	}{{"7", 7}, {"30", 30}} {
		w := windows[c.key].(map[string]any)
		if w["to"] != yesterday {
			t.Fatalf("ventana %s acaba en %v, debe acabar ayer (%s)", c.key, w["to"], yesterday)
		}
		wantFrom := daysAgo(t, c.span)
		if w["from"] != wantFrom {
			t.Fatalf("ventana %s empieza en %v, quiero %s", c.key, w["from"], wantFrom)
		}
		if got := w["production_kwh"].(float64); got >= 1000 {
			t.Fatalf("ventana %s = %v kWh: el día en curso se ha colado dentro", c.key, got)
		}
	}

	// Ending yesterday, the week spans -1 to -7, so it keeps both seeded rows
	// and none of today: 7 + 5, not 1000 + 7.
	w7 := windows["7"].(map[string]any)
	if got := w7["production_kwh"].(float64); got != 12 {
		t.Fatalf("producción de la semana = %v, quiero 12", got)
	}
	if got := w7["days_with_data"].(float64); got != 2 {
		t.Fatalf("días con datos en la semana = %v, quiero 2", got)
	}

	// Today is still reported, in its own section, so nothing is lost.
	todayBody := body["today"].(map[string]any)
	if todayBody["date"] != today || todayBody["production_kwh"].(float64) != 1000 {
		t.Fatalf("la sección de hoy ya no refleja el día en curso: %v", todayBody)
	}
}
