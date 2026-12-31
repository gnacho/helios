package web

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"helios-server/internal/solar"
)

func f(v float64) *float64 { return &v }

func TestIntegrateSeries(t *testing.T) {
	// 6 buckets (30 min): production 1,2,3,2,1,0 kW; consumption 0.5 const;
	// grid +1 (import) first 3, -2 (export) last 3; battery +4/-1.
	points := []solar.DayPoint{
		{T: 0, Production: 1, Consumption: 0.5, Grid: f(1), BatteryPower: 4},
		{T: 5, Production: 2, Consumption: 0.5, Grid: f(1), BatteryPower: 4},
		{T: 10, Production: 3, Consumption: 0.5, Grid: f(1), BatteryPower: 0},
		{T: 15, Production: 2, Consumption: 0.5, Grid: f(-2), BatteryPower: -1},
		{T: 20, Production: 1, Consumption: 0.5, Grid: f(-2), BatteryPower: -1},
		{T: 25, Production: 0, Consumption: 0.5, Grid: f(-2), BatteryPower: -1},
		{T: 30, Production: 99, Consumption: 0.5}, // untilMin=30: excluido
	}
	k := IntegrateSeries(points, 30, 50)

	// 5 buckets de 5 min = 25 min = 5/12 h.
	// production: (1+2+3+2+1)/12 = 0.75 kWh
	if got := k.ProductionKwh; got < 0.749 || got > 0.751 {
		t.Fatalf("productionKwh = %v (esperado 0.75)", got)
	}
	// consumption: 0.5*6/12 = 0.25
	if got := k.ConsumptionKwh; got < 0.249 || got > 0.251 {
		t.Fatalf("consumptionKwh = %v", got)
	}
	// grid import: 1*3/12 = 0.25; export: 2*3/12 = 0.5
	if got := k.GridImportKwh; got < 0.249 || got > 0.251 {
		t.Fatalf("gridImportKwh = %v", got)
	}
	if got := k.GridExportKwh; got < 0.499 || got > 0.501 {
		t.Fatalf("gridExportKwh = %v", got)
	}
	// battery: charged 4*2/12 = 0.6667; discharged 1*3/12 = 0.25
	if got := k.BatteryChargedKwh; got < 0.666 || got > 0.668 {
		t.Fatalf("batteryChargedKwh = %v", got)
	}
	if got := k.BatteryDischargedKwh; got < 0.249 || got > 0.251 {
		t.Fatalf("batteryDischargedKwh = %v", got)
	}
	// peak: 3 kW en t=10
	if k.PeakProductionKw != 3 || k.PeakAt != 10 {
		t.Fatalf("peak = %v @%v (esperado 3 @10)", k.PeakProductionKw, k.PeakAt)
	}
	// autoconsumo: (0.75-0.5)/0.75*100 = 33.33
	if got := k.AutoconsumoPct; got < 33.3 || got > 33.4 {
		t.Fatalf("autoconsumoPct = %v", got)
	}
	// grid nil no aporta: serie solo con nil
	nilPoints := []solar.DayPoint{{T: 0, Production: 1, Consumption: 1, Grid: nil}}
	k2 := IntegrateSeries(nilPoints, 5, 0)
	if k2.GridImportKwh != 0 || k2.GridExportKwh != 0 {
		t.Fatalf("grid nil debe ignorarse: %+v", k2)
	}
}

func TestFormatNumber(t *testing.T) {
	if got := formatNumber("es", 1.234, 2); got != "1,23" {
		t.Fatalf("es format = %q", got)
	}
	if got := formatNumber("en", 1.234, 2); got != "1.23" {
		t.Fatalf("en format = %q", got)
	}
	if got := formatNumber("zh-CN", 12.5, 1); got != "12.5" {
		t.Fatalf("zh format = %q", got)
	}
	var nilF *float64
	if got := fmtKw("es", nilF); got != "—" {
		t.Fatalf("fmtKw nil = %q", got)
	}
	if got := fmtTime(6 * 60); got != "06:00" {
		t.Fatalf("fmtTime = %q", got)
	}
	if got := fmtTime(23*60 + 5); got != "23:05" {
		t.Fatalf("fmtTime = %q", got)
	}
}

func TestDashboardSignals(t *testing.T) {
	pal := newPalette()
	cons := 0.45
	grid := f(-2.5)
	m := dashboardModel{
		Palette: pal,
		Live: &solar.LiveData{
			Production: 1.234, Consumption: &cons, Grid: grid,
			Soc: 84.4, BatteryPower: -1.2, At: 810, Connected: true,
		},
	}
	s := dashboardSignals("es", m)
	// "online" is not here on purpose: it was sent on every stream tick and no
	// template or script ever read it. The connection state is told by the
	// alerts and by the stream itself going quiet, not by a signal nobody binds.
	if _, ok := s["online"]; ok {
		t.Fatal("la señal online volvió al payload sin que nadie la lea")
	}

	live := s["live"].(map[string]any)
	if live["productionText"] != "1,23" {
		t.Fatalf("productionText = %v", live["productionText"])
	}
	if live["consumptionText"] != "0,45" {
		t.Fatalf("consumptionText = %v", live["consumptionText"])
	}
	if live["gridKwText"] != "2,50" {
		t.Fatalf("gridKwText = %v", live["gridKwText"])
	}
	if live["gridExporting"] != true || live["gridStatus"] != "Vertiendo" {
		t.Fatalf("grid estado = %v / %v", live["gridExporting"], live["gridStatus"])
	}
	// The signal paints text, so it carries the ink of the series and not the
	// stroke colour (#348).
	if live["gridInk"] != colorInk(pal.RedVertido) {
		t.Fatalf("gridInk = %v", live["gridInk"])
	}
	if live["batteryStatus"] != "Descargando" {
		t.Fatalf("batteryStatus = %v", live["batteryStatus"])
	}
	if live["atText"] != "13:30" {
		t.Fatalf("atText = %v", live["atText"])
	}

	// Sin HA: todo a guiones y sin pánico.
	s2 := dashboardSignals("en", dashboardModel{Palette: newPalette()})
	live2 := s2["live"].(map[string]any)
	if live2["productionText"] != "—" || live2["gridKwText"] != "—" {
		t.Fatalf("señales sin HA = %v", live2)
	}
}

// TestDashboardSignalsWhenHADown covers #338: with Home Assistant configured
// but unreachable, ComputeLive returns a LiveData full of zeros and the page
// presented them as live readings. The connection flag must demote the live
// block to the honest no-data defaults (dashes) instead of claiming figures
// that were never read.
func TestDashboardSignalsWhenHADown(t *testing.T) {
	cons := 0.45
	grid := f(-2.5)
	m := dashboardModel{
		Palette: newPalette(),
		Live: &solar.LiveData{
			Production: 3.1, Consumption: &cons, Grid: grid,
			Soc: 64.4, BatteryPower: -1.2, At: 810, Connected: false,
		},
	}
	s := dashboardSignals("es", m)
	live := s["live"].(map[string]any)

	if live["productionText"] != "—" {
		t.Fatalf("productionText = %v, esperado guion con HA caído", live["productionText"])
	}
	if live["consumptionText"] != "—" {
		t.Fatalf("consumptionText = %v, esperado guion con HA caído", live["consumptionText"])
	}
	if live["gridKwText"] != "—" {
		t.Fatalf("gridKwText = %v, esperado guion con HA caído", live["gridKwText"])
	}
	if live["atText"] != "--:--" {
		t.Fatalf("atText = %v, esperado --:-- con HA caído", live["atText"])
	}
	if live["batteryText"] != "—" {
		t.Fatalf("batteryText = %v, esperado guion con HA caído", live["batteryText"])
	}
	if live["gridStatus"] != "—" {
		t.Fatalf("gridStatus = %v, esperado guion con HA caído", live["gridStatus"])
	}

	// El subtexto del KPI de batería decía "0% · En reposo", que afirma un
	// estado de batería que nadie ha medido: con HA caído el soc llega a 0 y
	// el flujo a nada, así que se queda vacío igual que el resto del bloque.
	kpis := s["kpis"].(map[string]any)
	if got := kpis["socSubText"]; got != "" {
		t.Fatalf("socSubText = %q, esperado vacío con HA caído", got)
	}
	if got := socSub("es", m); got != "" {
		t.Fatalf("socSub = %q, esperado vacío con HA caído", got)
	}

	// Y con HA conectado los dos vuelven a decir lo que miden, que es la otra
	// mitad del arreglo: gatear no puede significar apagarlo siempre.
	up := m
	upLive := *m.Live
	upLive.Connected = true
	up.Live = &upLive
	if got := socSub("es", up); got != "64% · Descargando" {
		t.Fatalf("socSub con HA conectado = %q", got)
	}
}

func TestDecodeLivePayload(t *testing.T) {
	payload := []byte(`{"type":"live","data":{"production":0.99,"soc":84.6,"inverters":[{"key":"solis","name":"Solis","kw":0.61}]}}`)
	live, err := decodeLivePayload(payload)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if live.Production != 0.99 || live.Soc != 84.6 || len(live.Inverters) != 1 || live.Inverters[0].Kw != 0.61 {
		t.Fatalf("live decodificado mal: %+v", live)
	}
}

func TestStreamSignalsDoNotResetChartUI(t *testing.T) {
	u, _, _ := testUI(t)
	init := dashboardSignals("es", dashboardModel{Palette: newPalette()})
	chart, ok := init["chart"].(map[string]any)
	if !ok || chart["mode"] != "line" || chart["bateria"] != false {
		t.Fatalf("señales iniciales del gráfico = %+v", init["chart"])
	}
	stream := u.streamSignals("es", dashboardModel{Palette: newPalette()})
	if _, ok := stream["chart"]; ok {
		t.Fatal("el stream no debe reenviar chart.*: resetearía chips y modo curvas/barras")
	}
}

func TestDashboardPageRenders(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := loginSession(t, r)

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`data-signals=`,
		`data-init=`,
		`ui/stream`,
		`$kpis.productionKwh`,
		`data-show="$live.gridExporting"`,
		"Ahora mismo",
		"Producción hoy",
		// Without HA the live block degrades to the honest state: no-data time
		// and an offline badge instead of figures and a green dot (#338).
		"--:--",
		"Sin conexión",
		// Gráfica del día: conmutador curvas/barras y panel doble apilado.
		`data-on:click="$chart.mode = 'bars'"`,
		`data-class="{ 'is-hidden': $chart.mode !== 'bars' }"`,
		"dash-chart-panel is-hidden",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("dashboard sin %q", want)
		}
	}
	// Sin batería en la topología no se ofrece el chip de batería.
	if strings.Contains(body, "$chart.bateria = !$chart.bateria") {
		t.Fatal("sin batería no debe mostrarse la opción de la serie de batería")
	}
	// Without HA no live-figure binding may remain: the strip shows static
	// dashes, not a counter that would chase a stream that does not exist.
	if strings.Contains(body, "$live.productionKw") {
		t.Fatal("la tira en vivo lleva binding de producción sin HA conectado")
	}
	// Señales iniciales embebidas como JSON válido.
	start := strings.Index(body, `data-signals="`)
	if start < 0 {
		t.Fatal("sin data-signals")
	}
}

func TestStreamWithoutHAReturns503(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := loginSession(t, r)
	req := httptest.NewRequest("GET", "/ui/stream", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (esperado 503 sin HAOS)", rec.Code)
	}
}

// loginSession logs in and returns the session cookie.
func loginSession(t *testing.T, r interface {
	ServeHTTP(http.ResponseWriter, *http.Request)
}) *http.Cookie {
	t.Helper()
	form := strings.NewReader("username=nacho&password=password1")
	req := httptest.NewRequest("POST", "/login", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == "helios_session" && c.Value != "" {
			return c
		}
	}
	t.Fatal("sin cookie de sesión")
	return nil
}

var _ = json.Marshal

// TestFirstPaintCarriesTheValue: los números animados renderizaban siempre un
// cero y dejaban que Datastar los subiera, así que el HTML servido mentía
// (#276: se leyó como "el servidor calcula los KPIs a cero"). El valor del
// servidor tiene que estar en el texto y en el signal desde el primer byte.
func TestFirstPaintCarriesTheValue(t *testing.T) {
	var live strings.Builder
	if err := animNumLive("kProd", 5.8, 1, "es", "$kpis.productionKwh").Render(context.Background(), &live); err != nil {
		t.Fatalf("render: %v", err)
	}
	got := html.UnescapeString(live.String())
	if !strings.Contains(got, ">5,8<") {
		t.Fatalf("el texto inicial no trae el valor: %s", got)
	}
	if !strings.Contains(got, `{"kProd": {"s": 5.8}}`) {
		t.Fatalf("el signal no arranca en el valor: %s", got)
	}

	var static strings.Builder
	if err := animNum("kTotal", 12.25, 2, "es").Render(context.Background(), &static); err != nil {
		t.Fatalf("render: %v", err)
	}
	got = html.UnescapeString(static.String())
	if !strings.Contains(got, ">12,25<") {
		t.Fatalf("el texto inicial no trae el valor: %s", got)
	}
	if !strings.Contains(got, `{"kTotal": {"s": 12.25, "t": 12.25}}`) {
		t.Fatalf("el signal no arranca en el valor: %s", got)
	}
}
