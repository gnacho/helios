package web

import (
	"math"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"helios-server/internal/ha"
	"helios-server/internal/install"
	"helios-server/internal/solar"
)

func TestSocGaugeGeometry(t *testing.T) {
	pal := newPalette()
	g := buildSocGauge("es", f64Ptr(84.6), defaultBatteryKwh, pal)
	// Track: arco completo 240 grados desde 150.
	if !strings.HasPrefix(g.TrackPath, "M ") || !strings.Contains(g.TrackPath, "A 100.00 100.00 0 1 1") {
		t.Fatalf("track = %q", g.TrackPath)
	}
	// Valor: arco parcial (240 * 0.846 = 203 < 240), large=1 porque > 180.
	if g.ValuePath == "" || !strings.Contains(g.ValuePath, " 1 1 ") {
		t.Fatalf("value = %q", g.ValuePath)
	}
	// Color por umbral: 84.6 verde batería.
	if g.Color != pal.Bateria {
		t.Fatalf("color = %q", g.Color)
	}
	// Textos.
	if g.SocText != "85" {
		t.Fatalf("socText = %q", g.SocText)
	}
	if !strings.Contains(g.KwhText, "4,2") || !strings.Contains(g.KwhText, "5,0") {
		t.Fatalf("kwhText = %q", g.KwhText)
	}
	if !strings.Contains(g.Aria, "85") {
		t.Fatalf("aria = %q", g.Aria)
	}
	// Marca de reserva al 20 % del arco: ángulo 198.
	rx, ry := donutPolar(gaugeCX, gaugeCY, gaugeR-13, 198)
	if math.Abs(g.TickX1-rx) > 0.01 || math.Abs(g.TickY1-ry) > 0.01 {
		t.Fatalf("tick = (%v,%v) esperado (%v,%v)", g.TickX1, g.TickY1, rx, ry)
	}
	// SOC 0: sin arco de valor.
	g0 := buildSocGauge("es", f64Ptr(0), defaultBatteryKwh, pal)
	if g0.ValuePath != "" || g0.SocText != "0" {
		t.Fatalf("gauge vacío = %q / %q", g0.ValuePath, g0.SocText)
	}
	// SOC 10: arco corto (span 24 < 180 → large=0) y rojo.
	g10 := buildSocGauge("es", f64Ptr(10), defaultBatteryKwh, pal)
	if !strings.Contains(g10.ValuePath, " 0 1 ") || g10.Color != pal.RedCompra {
		t.Fatalf("gauge bajo = %q / %q", g10.ValuePath, g10.Color)
	}
}

func socTestPoints() []solar.DayPoint {
	return []solar.DayPoint{
		{T: 0, Label: "00:00", Soc: 40, BatteryPower: 0},
		{T: 5, Label: "00:05", Soc: 45, BatteryPower: 2},    // inicio de carga
		{T: 10, Label: "00:10", Soc: 99.7, BatteryPower: 2}, // llena
		{T: 15, Label: "00:15", Soc: 80, BatteryPower: -1},  // inicio descarga
		{T: 20, Label: "00:20", Soc: 70, BatteryPower: -1},
		{T: 25, Label: "00:25", Soc: 60, BatteryPower: 0},
	}
}

func TestBuildSocDayChart(t *testing.T) {
	pal := newPalette()
	m := buildSocDayChart("es", socTestPoints(), 12, pal)
	// Dominio fijo 0..100: 6 ticks Y.
	if len(m.TicksY) != 6 || m.TicksY[1].Label != "20" {
		t.Fatalf("ticksY = %+v", m.TicksY)
	}
	// Zona de reserva hasta el 20 %.
	wantReserve := geomBatSoc.y(20, 100)
	if math.Abs(m.ReserveY-wantReserve) > 0.01 {
		t.Fatalf("reserveY = %v", m.ReserveY)
	}
	// Pasado cierra en la baseline; futuro es línea.
	if !strings.HasSuffix(m.PastPath, "Z") || strings.HasSuffix(m.FuturePath, "Z") {
		t.Fatal("past/future mal formados")
	}
	// Tres eventos en orden: carga, llena, descarga.
	if len(m.Events) != 3 {
		t.Fatalf("events = %d: %+v", len(m.Events), m.Events)
	}
	if !strings.Contains(m.Events[0].Label, "00:05") || !strings.Contains(m.Events[1].Label, "00:10") || !strings.Contains(m.Events[2].Label, "00:15") {
		t.Fatalf("labels de eventos: %q / %q / %q", m.Events[0].Label, m.Events[1].Label, m.Events[2].Label)
	}
	// nowMin=12: los dos primeros eventos pasados, el tercero futuro.
	if !m.Events[0].Past || !m.Events[1].Past || m.Events[2].Past {
		t.Fatalf("past flags: %+v", m.Events)
	}
}

func TestBuildBatFlowChart(t *testing.T) {
	pal := newPalette()
	// Una hora de cada flujo: solar + importación apilados arriba, carga y
	// exportación apiladas abajo; la batería descarga en la hora 12.
	points := []solar.DayPoint{
		{T: 10 * 60, Production: 1.2, Grid: f(2.4), BatteryPower: 3},     // 10:00 solar .1, import .2, charge .25
		{T: 11 * 60, Production: 1.2, Grid: f(-1.2), BatteryPower: -1.2}, // 11:00 solar .1, export .1, discharge .1
	}
	m := buildBatFlowChart("es", points, pal)
	if !m.HasData || len(m.Bars) != 6 {
		t.Fatalf("hasData/bars = %v/%d (esperado 6 barras: 3 arriba y 3 abajo)", m.HasData, len(m.Bars))
	}
	if m.TotalText != "0,5" {
		t.Fatalf("total = %q (0,1+0,2+0,1+0,1 = 0,5)", m.TotalText)
	}
	if len(m.Legend) != 5 || len(m.Hover) != 24 || len(m.TicksX) != 6 {
		t.Fatalf("legend/hover/ticksX = %d/%d/%d", len(m.Legend), len(m.Hover), len(m.TicksX))
	}
	if m.Legend[3].Label != "Descarga batería" || m.Legend[3].Color != pal.Bateria {
		t.Fatalf("descarga debe ser verde de batería: %+v", m.Legend[3])
	}
	// Los extremos de arriba y abajo llevan esquina redondeada.
	top, bottom := false, false
	for _, b := range m.Bars {
		top = top || b.RoundedTop
		bottom = bottom || b.RoundedBottom
	}
	if !top || !bottom {
		t.Fatalf("esquinas redondeadas: %+v", m.Bars)
	}
	if m.ZeroY <= plotTop || m.ZeroY >= batFlowGeom.H-plotBottomPad {
		t.Fatalf("cero fuera del plot: %v", m.ZeroY)
	}
	// Sin datos: estado vacío honesto, sin barras.
	empty := buildBatFlowChart("es", []solar.DayPoint{{T: 0, Production: 0}}, pal)
	if empty.HasData || len(empty.Bars) != 0 {
		t.Fatalf("sin datos debería estar vacío: %+v", empty)
	}
}

func TestBatFlowDayNavigation(t *testing.T) {
	pal := newPalette()
	today := startOfDay(time.Now())
	yesterday := today.AddDate(0, 0, -1)
	m := buildBatFlowChartForDay("es", nil, pal, yesterday)
	if m.IsToday || !m.CanNext || m.DayISO != yesterday.Format("2006-01-02") || m.NextDay != today.Format("2006-01-02") {
		t.Fatalf("navegación de ayer = today:%v next:%v iso:%q nextDay:%q", m.IsToday, m.CanNext, m.DayISO, m.NextDay)
	}
	m = batFlowWithBase(m, "/hub/casa")
	if !strings.Contains(m.RefreshURL, "day="+yesterday.Format("2006-01-02")) {
		t.Fatalf("el refresco debe conservar el día: %q", m.RefreshURL)
	}
	if m.PrevHref != "/hub/casa/battery?day="+yesterday.AddDate(0, 0, -1).Format("2006-01-02") || !strings.HasPrefix(m.PrevClick, "@get('/hub/casa/ui/bat-charts?day=") {
		t.Fatalf("prev = %q / %q", m.PrevHref, m.PrevClick)
	}
	if m.NextHref != "/hub/casa/battery?day="+today.Format("2006-01-02") || !strings.HasPrefix(m.NextClick, "@get('/hub/casa/ui/bat-charts?day=") {
		t.Fatalf("next = %q / %q", m.NextHref, m.NextClick)
	}

	// Hoy no ofrece día siguiente y mantiene el refresco general.
	todayModel := buildBatFlowChartForDay("es", nil, pal, today)
	if !todayModel.IsToday || todayModel.CanNext || todayModel.NextDay != "" {
		t.Fatalf("hoy no debería tener siguiente: %+v", todayModel)
	}
	if todayModel.RefreshURL != "/ui/bat-charts" {
		t.Fatalf("refresco de hoy = %q", todayModel.RefreshURL)
	}

	// El parámetro ?day= rechaza fechas futuras o malformadas.
	if got := flowDayParam(today.AddDate(0, 0, 1).Format("2006-01-02"), today); !got.Equal(today) {
		t.Fatalf("fecha futura = %v", got)
	}
	if got := flowDayParam("nope", today); !got.Equal(today) {
		t.Fatalf("fecha inválida = %v", got)
	}
	if got := flowDayParam(yesterday.Format("2006-01-02"), today); !got.Equal(yesterday) {
		t.Fatalf("fecha pasada = %v", got)
	}
}

func TestBatFlowScaleElastic(t *testing.T) {
	// El lado positivo y el negativo crecen de forma independiente.
	pos, neg, step, dec := batFlowScale(4.2, 1.3)
	if pos != 5 || neg != 2 || step != 1 || dec != 0 {
		t.Fatalf("escala = %v/%v/%v/%d (esperado 5/2/1/0)", pos, neg, step, dec)
	}
	pos, neg, step, dec = batFlowScale(0.3, 0)
	if math.Abs(pos-0.3) > 1e-9 || neg != 0 || math.Abs(step-0.1) > 1e-9 || dec != 1 {
		t.Fatalf("escala pequeña = %v/%v/%v/%d", pos, neg, step, dec)
	}
	// El techo elástico incluye ticks negativos si hay excedente exportado.
	if pos, neg, _, _ := batFlowScale(0, 2.3); pos != 0 || neg != 2.5 {
		t.Fatalf("solo negativo = %v/%v", pos, neg)
	}
}

func TestBuildWeekBalance(t *testing.T) {
	pal := newPalette()
	rows := testDailyRows() // 3 filas de octubre 2026 (jue, vie, sáb)
	m := buildWeekBalance("es", rows, pal)
	if len(m.Days) != 3 {
		t.Fatalf("days = %d", len(m.Days))
	}
	// Día 1: carga 2 kWh sobre dominio 8.
	d0 := m.Days[0]
	wantH := 2.0 / 8.0 * (weekH - weekTop - weekBottom)
	if math.Abs(d0.CargaH-wantH) > 0.01 {
		t.Fatalf("cargaH = %v (esperado %v)", d0.CargaH, wantH)
	}
	// Letras: 2026-10-01 jueves → J en es.
	if d0.Label != "J" {
		t.Fatalf("label = %q", d0.Label)
	}
	// Día 3 sin batería: barras a cero pero etiqueta presente.
	d2 := m.Days[2]
	if d2.CargaH != 0 || d2.DescargaH != 0 || d2.Label == "" {
		t.Fatalf("día sin batería = %+v", d2)
	}
	if len(m.TicksY) != 5 || m.TicksY[4].Label != "8" {
		t.Fatalf("ticksY = %+v", m.TicksY)
	}
	// Vacío.
	if e := buildWeekBalance("es", nil, pal); len(e.Days) != 0 {
		t.Fatal("sin filas no debería haber días")
	}
}

func TestBatteryCapacityFromTopology(t *testing.T) {
	store := install.NewStore()
	topo := store.Get()
	topo.Batteries = []install.BatteryConfig{{Enabled: true, CapacityKwh: 20, SocID: "sensor.deye_battery"}}
	topo.Battery = topo.Batteries[0]
	store.Set(topo)

	u := &UI{Install: store}
	m := u.buildDashboard(newPalette())
	if m.BatKwh != 20 {
		t.Fatalf("BatKwh = %v, esperado 20", m.BatKwh)
	}
	if got := batteryCapacityKwh(m); got != 20 {
		t.Fatalf("batteryCapacityKwh = %v, esperado 20", got)
	}
	// Sin topología configurada se mantiene el valor por defecto de siempre.
	if got := batteryCapacityKwh(dashboardModel{}); got != defaultBatteryKwh {
		t.Fatalf("fallback = %v, esperado %v", got, defaultBatteryKwh)
	}
	// El gauge usa la capacidad de la topología en el subtítulo.
	g := buildSocGauge("es", f64Ptr(100), 20, newPalette())
	if !strings.Contains(g.KwhText, "20") || !strings.Contains(g.KwhText, "20,0") {
		t.Fatalf("kwhText = %q, esperado 20,0 de 20,0 kWh", g.KwhText)
	}
}

func TestBuildBatStatsNoFabricatedValues(t *testing.T) {
	m := dashboardModel{Kpis: DayKpis{BatteryChargedKwh: 1.2, BatteryDischargedKwh: 0.8}}
	stats := buildBatStats("es", m)
	// Sin HA ni entidades configuradas solo quedan las dos tarjetas reales
	// (cargada/descargada). Nada de ciclos/salud/temperatura/autonomía fabricados.
	if len(stats) != 2 {
		t.Fatalf("stats = %d, esperado 2 (cargada/descargada) sin valores fabricados", len(stats))
	}
	for _, s := range stats {
		switch s.Value {
		case "312", "98 %", "28 °C", "~3 h":
			t.Fatalf("valor fabricado en /battery: %q", s.Value)
		}
	}
	if stats[0].Label != "Cargada hoy" || stats[1].Label != "Descargada hoy" {
		t.Fatalf("labels = %q / %q", stats[0].Label, stats[1].Label)
	}
}

func TestBuildBatStatsReadsConfiguredEntities(t *testing.T) {
	cycles := 412.0
	health := 97.0
	temp := 26.5
	cons := 1.5
	m := dashboardModel{
		Kpis:   DayKpis{BatteryChargedKwh: 1.2, BatteryDischargedKwh: 0.8},
		BatKwh: 10,
		Live: &solar.LiveData{
			Cycles:      &cycles,
			Health:      &health,
			Temperature: &temp,
			Soc:         60,
			Consumption: &cons,
		},
	}
	stats := buildBatStats("es", m)
	vals := map[string]string{}
	for _, s := range stats {
		vals[s.IconKey] = s.Value
	}
	if vals["refresh"] != "412" {
		t.Fatalf("cycles = %q, esperado 412", vals["refresh"])
	}
	if vals["pulse"] != "97 %" {
		t.Fatalf("health = %q, esperado 97 %%", vals["pulse"])
	}
	if vals["thermo"] != "26,5 °C" {
		t.Fatalf("temperature = %q, esperado 26,5 °C", vals["thermo"])
	}
	// Autonomía: (60 % - 20 % de reserva) * 10 kWh / 1,5 kW = 2,7 h (#410).
	if vals["clock"] != "2,7 h" {
		t.Fatalf("autonomy = %q, esperado 2,7 h", vals["clock"])
	}
}

func TestBuildBatStatsHidesUnconfiguredEntities(t *testing.T) {
	cycles := 312.0
	health := 99.0
	m := dashboardModel{
		Kpis:   DayKpis{},
		BatKwh: 10,
		Live: &solar.LiveData{
			Cycles: &cycles, Health: &health,
			Soc:         50, // sin consumo: no hay autonomía
			Consumption: nil,
		},
	}
	stats := buildBatStats("es", m)
	icons := map[string]bool{}
	for _, s := range stats {
		icons[s.IconKey] = true
	}
	if !icons["refresh"] || !icons["pulse"] {
		t.Fatalf("faltan ciclos/salud: %v", icons)
	}
	if icons["thermo"] || icons["clock"] {
		t.Fatalf("temperatura/autonomía no deberían mostrarse: %v", icons)
	}
}

func TestBatteryAutonomyHours(t *testing.T) {
	if h := batteryAutonomyHours(dashboardModel{}); h != nil {
		t.Fatalf("sin live/consumo: %v", *h)
	}
	cons := 2.0
	if h := batteryAutonomyHours(dashboardModel{BatKwh: 10, Live: &solar.LiveData{Soc: 60, Consumption: &cons}}); h == nil || math.Abs(*h-2.0) > 1e-9 {
		t.Fatalf("autonomía = %v, esperado 2.0 (60 %% - 20 %% de reserva de 10 kWh a 2 kW)", h)
	}
	// At or under the reserve nothing is delivered: no card (#410).
	for _, soc := range []float64{14, BatteryReservePct} {
		if h := batteryAutonomyHours(dashboardModel{BatKwh: 5.12, Live: &solar.LiveData{Soc: soc, Consumption: &cons}}); h != nil {
			t.Fatalf("SOC %v %% en reserva: autonomía %v, esperado oculta", soc, *h)
		}
	}
	zero := 0.0
	if h := batteryAutonomyHours(dashboardModel{BatKwh: 10, Live: &solar.LiveData{Soc: 60, Consumption: &zero}}); h != nil {
		t.Fatalf("consumo cero debería ocultar autonomía: %v", *h)
	}
	if h := batteryAutonomyHours(dashboardModel{Live: &solar.LiveData{Soc: 60, Consumption: &cons}}); h != nil {
		t.Fatalf("sin capacidad no hay autonomía: %v", *h)
	}
}

// fakeHAReader es un Home Assistant de prueba que solo devuelve los estados que
// se le dan, para comprobar la página de batería de extremo a extremo.
type fakeHAReader struct {
	states map[string]ha.EntityState
}

func (f *fakeHAReader) GetState(id string) (ha.EntityState, bool) {
	st, ok := f.states[id]
	return st, ok
}

func (f *fakeHAReader) IsConnected() bool { return true }

func (f *fakeHAReader) StatisticsDuringPeriod(startTime, endTime string, statisticIDs []string, period string, types []string) (ha.Stats, error) {
	return nil, nil
}

// TestBateriaPageShowsConfiguredEntityValues cierra el caso contrario: con las
// tres entidades configuradas y legibles, las tarjetas aparecen con su valor.
func TestBateriaPageShowsConfiguredEntityValues(t *testing.T) {
	u, r, _ := testUI(t)
	store := install.NewStore()
	topo := store.Get()
	topo.Battery.CyclesID = "sensor.bat_cycles"
	topo.Battery.HealthID = "sensor.bat_soh"
	topo.Battery.TemperatureID = "sensor.bat_temp"
	topo.Battery.VoltageID = "sensor.bat_volt"
	topo.Batteries = []install.BatteryConfig{topo.Battery}
	store.Set(topo)

	u.Install = store
	u.Solar = solar.New(store, u.DB)
	u.HA = &fakeHAReader{states: map[string]ha.EntityState{
		"sensor.bat_cycles": {State: "412"},
		"sensor.bat_soh":    {State: "97"},
		"sensor.bat_temp":   {State: "26.5"},
		"sensor.bat_volt":   {State: "52.3"},
	}}

	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))
	req := httptest.NewRequest("GET", "/battery", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Ciclos", "412", "Salud", "97 %", "Temperatura", "26,5 °C", "Tensión", "52,3 V"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en /battery con entidades configuradas", want)
		}
	}
	if strings.Contains(body, "~3 h") {
		t.Fatal("no debe aparecer autonomía fabricada (~3 h)")
	}
	// Evidencia legible del caso contrario: las tarjetas renderizadas.
	cards := extractBatStatCards(body)
	t.Logf("tarjetas de /battery con entidades configuradas: %v", cards)
}

// extractBatStatCards extrae las parejas etiqueta=valor de la tarjeta hero de
// /battery (misma extracción que la verificación runtime sobre la base real).
func extractBatStatCards(html string) []string {
	re := regexp.MustCompile(`text-muted">([^<]+)</span>\s*<span class="ml-auto[^"]*"[^>]*>([^<]+)</span>`)
	seen := map[string]bool{}
	var out []string
	for _, m := range re.FindAllStringSubmatch(html, -1) {
		label := strings.TrimSpace(m[1])
		if seen[label] {
			continue
		}
		seen[label] = true
		out = append(out, label+" = "+strings.TrimSpace(m[2]))
	}
	return out
}

// TestSocGaugeNoReading pins the second half of #346: an empty battery and an
// unreachable one rendered identically, a needle at 0 % under "0,0 de 10,0
// kWh". State of charge is instantaneous, so a missing reading is not zero.
func TestSocGaugeNoReading(t *testing.T) {
	pal := newPalette()
	g := buildSocGauge("es", nil, 10, pal)
	if g.HasSoc {
		t.Fatal("sin lectura no hay SOC medido")
	}
	if g.SocText != noValue {
		t.Fatalf("socText = %q (esperado el guion)", g.SocText)
	}
	if g.ValuePath != "" {
		t.Fatalf("un arco de valor dibujado es una afirmación: %q", g.ValuePath)
	}
	// La capacidad es configuración, no lectura, así que se queda.
	if !strings.Contains(g.KwhText, "10,0") {
		t.Fatalf("kwhText = %q (la capacidad total sí se sabe)", g.KwhText)
	}
	// Y no puede colar una carga de 0,0: el formato con lectura es
	// "{kwh} de {total} kWh", así que un "0,0 de" sería la vieja mentira.
	if strings.Contains(g.KwhText, "0,0 de") {
		t.Fatalf("kwhText = %q (dice que hay 0,0 kWh cargados)", g.KwhText)
	}
	if g.TrackPath == "" {
		t.Fatal("la pista del dial sigue dibujándose: el hueco es el valor, no el marco")
	}

	// Una lectura de cero SÍ es un dato: batería vacía de verdad.
	zero := buildSocGauge("es", f64Ptr(0), 10, pal)
	if !zero.HasSoc || zero.SocText != "0" {
		t.Fatalf("un cero medido es un dato: hasSoc=%v socText=%q", zero.HasSoc, zero.SocText)
	}
}

// TestLiveSocPtrNeedsConnection checks the source of that nil: HA down means no
// reading, however many zeros the live payload carries.
func TestLiveSocPtrNeedsConnection(t *testing.T) {
	if liveSocPtr(nil) != nil {
		t.Fatal("sin payload no hay SOC")
	}
	if liveSocPtr(&solar.LiveData{Connected: false, Soc: 0}) != nil {
		t.Fatal("HA caído: el 0 del payload no es una lectura")
	}
	if liveSocPtr(&solar.LiveData{Connected: false, Soc: 55}) != nil {
		t.Fatal("HA caído: ni siquiera un valor residual cuenta como lectura")
	}
	got := liveSocPtr(&solar.LiveData{Connected: true, Soc: 55})
	if got == nil || *got != 55 {
		t.Fatalf("conectado: tiene que pasar la lectura, got=%v", got)
	}
	if z := liveSocPtr(&solar.LiveData{Connected: true, Soc: 0}); z == nil || *z != 0 {
		t.Fatalf("conectado con 0 %%: es una lectura de batería vacía, got=%v", z)
	}
}

// Without a voltage sensor the card is not there: no made-up reading (#408).
func TestBateriaPageHidesVoltageWithoutSensor(t *testing.T) {
	u, r, _ := testUI(t)
	store := install.NewStore()
	topo := store.Get()
	topo.Battery.VoltageID = ""
	topo.Batteries = []install.BatteryConfig{topo.Battery}
	store.Set(topo)
	u.Install = store
	u.Solar = solar.New(store, u.DB)
	u.HA = &fakeHAReader{states: map[string]ha.EntityState{"sensor.bat_volt": {State: "52.3"}}}

	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))
	req := httptest.NewRequest("GET", "/battery", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "Tensión") {
		t.Fatal("la tarjeta de tensión aparece sin sensor configurado")
	}
}
