package web

import (
	"math"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/install"
	"helios-server/internal/solar"
)

func TestDonutArcs(t *testing.T) {
	m := buildDonut("es", []donutSliceIn{
		{Label: "Solis", Value: 10, Color: "#111"},
		{Label: "Fox", Value: 10, Color: "#222"},
	}, 3)
	if len(m.Slices) != 2 {
		t.Fatalf("slices = %d", len(m.Slices))
	}
	if m.Slices[0].Pct != 50 || m.Slices[1].Pct != 50 {
		t.Fatalf("pct = %v / %v (esperado 50/50)", m.Slices[0].Pct, m.Slices[1].Pct)
	}
	if m.Slices[0].Path == "" || strings.Contains(m.Slices[0].Path, "NaN") {
		t.Fatalf("path inválido: %q", m.Slices[0].Path)
	}
	// Cada arco de 180-3 grados usa large=0 (span <= 180).
	if !strings.Contains(m.Slices[0].Path, " 0 1 ") {
		t.Fatalf("arco de medio círculo debería ser large=0: %q", m.Slices[0].Path)
	}
	// Total con formato es.
	if m.TotalText != "20,0" {
		t.Fatalf("total = %q", m.TotalText)
	}
	// Determinista.
	m2 := buildDonut("es", []donutSliceIn{
		{Label: "Solis", Value: 10, Color: "#111"},
		{Label: "Fox", Value: 10, Color: "#222"},
	}, 3)
	if m.Slices[0].Path != m2.Slices[0].Path {
		t.Fatal("paths no deterministas")
	}
}

func TestDonutSingleSliceFullRing(t *testing.T) {
	m := buildDonut("es", []donutSliceIn{{Label: "Solo", Value: 5, Color: "#111"}}, 3)
	if len(m.Slices) != 1 {
		t.Fatalf("slices = %d", len(m.Slices))
	}
	// Un único valor debe cubrir todo el anillo (clamp 359.9) con large=1.
	if !strings.Contains(m.Slices[0].Path, " 1 1 ") {
		t.Fatalf("anillo completo debería ser large=1: %q", m.Slices[0].Path)
	}
	if m.Slices[0].Pct != 100 {
		t.Fatalf("pct = %v", m.Slices[0].Pct)
	}
}

func TestDonutFiltersAndEmpty(t *testing.T) {
	// Valores <= 0.005 se filtran como en el React.
	m := buildDonut("es", []donutSliceIn{
		{Label: "A", Value: 0.001, Color: "#111"},
		{Label: "B", Value: 4, Color: "#222"},
	}, 2)
	if len(m.Slices) != 1 || m.Slices[0].Label != "B" {
		t.Fatalf("filtrado de slices: %+v", m.Slices)
	}
	// Todo vacío: donut sin slices, con total 0,0.
	empty := buildDonut("es", []donutSliceIn{{Label: "A", Value: 0, Color: "#111"}}, 2)
	if len(empty.Slices) != 0 || empty.TotalText != "0,0" {
		t.Fatalf("donut vacío: %+v total %q", empty.Slices, empty.TotalText)
	}
}

func TestDonutPolarAnchors(t *testing.T) {
	// Convención donutPolar (la polar() del React): 0 = 12 en punto,
	// 90 = 3 en punto, creciendo en sentido horario.
	x, y := donutPolar(100, 100, 50, 0)
	if math.Abs(x-100) > 0.01 || math.Abs(y-50) > 0.01 {
		t.Fatalf("polar 0 = (%v, %v)", x, y)
	}
	x, y = donutPolar(100, 100, 50, 90)
	if math.Abs(x-150) > 0.01 || math.Abs(y-100) > 0.01 {
		t.Fatalf("polar 90 = (%v, %v)", x, y)
	}
	x, y = donutPolar(100, 100, 50, 180)
	if math.Abs(x-100) > 0.01 || math.Abs(y-150) > 0.01 {
		t.Fatalf("polar 180 = (%v, %v)", x, y)
	}
}

func testDailyRows() []db.DailyRow {
	return []db.DailyRow{
		{Date: "2026-10-01", ProductionKwh: f64Ptr(10), BatteryChargedKwh: f64Ptr(2), BatteryDischargedKwh: f64Ptr(1.5), InvertersKwh: jsonPtr(`{"solis":6,"fox":4}`)},
		{Date: "2026-10-02", ProductionKwh: f64Ptr(20), BatteryChargedKwh: f64Ptr(3), BatteryDischargedKwh: f64Ptr(2), InvertersKwh: jsonPtr(`{"solis":12,"fox":8}`)},
		{Date: "2026-10-03", ProductionKwh: f64Ptr(5), InvertersKwh: jsonPtr(`{"solis":3,"fox":2}`)},
	}
}

func TestBuildLast14(t *testing.T) {
	m := buildLast14("es", testDailyRows(), "solis", 0.5, "#F59E0B")
	if len(m.Bars) != 3 {
		t.Fatalf("bars = %d", len(m.Bars))
	}
	// Las filas guardan su reparto, así que la barra es lo que produjo ese
	// inversor ese día (12 kWh), no la producción total por un porcentaje.
	b := m.Bars[1]
	plotH := last14H - last14Top - last14Bottom
	wantH := 12.0 / 16.0 * plotH
	if math.Abs(b.H-wantH) > 0.01 {
		t.Fatalf("h = %v (esperado %v)", b.H, wantH)
	}
	if b.KwhText != "12,0" {
		t.Fatalf("la barra dice %q, esperado 12,0 kWh de Solis", b.KwhText)
	}
	if !m.Bars[2].IsLast || m.Bars[0].IsLast {
		t.Fatal("solo la última barra es destacada")
	}
	// interval=1: impares etiquetadas.
	if m.Bars[0].ShowLabel || !m.Bars[1].ShowLabel {
		t.Fatal("etiquetas cada 2 barras")
	}
	if m.Bars[1].Label != "2" {
		t.Fatalf("label = %q", m.Bars[1].Label)
	}
	// Vacío.
	if e := buildLast14("es", nil, "solis", 1, "#000"); len(e.Bars) != 0 {
		t.Fatal("sin filas no debería haber barras")
	}
	// Una fila sin reparto guardado es el único caso que usa el share, y lo
	// usa como fracción: 20 kWh al 50 % son 10 kWh, no 1000.
	noSplit := []db.DailyRow{{Date: "2026-10-02", ProductionKwh: f64Ptr(20)}}
	if got := buildLast14("es", noSplit, "solis", 0.5, "#000").Bars[0].KwhText; got != "10,0" {
		t.Fatalf("respaldo sin reparto: %q, esperado 10,0", got)
	}
}

func TestTopRoundedBarPath(t *testing.T) {
	p := topRoundedBarPath(10, 20, 30, 40, 4)
	if !strings.HasPrefix(p, "M 10.00 60.00") || !strings.Contains(p, "Q") || strings.HasSuffix(p, "Z") == false {
		t.Fatalf("path de barra: %q", p)
	}
	// Barras imposibles: vacías.
	if topRoundedBarPath(0, 0, 10, 0, 4) != "" {
		t.Fatal("h=0 debería dar path vacío")
	}
	if bottomRoundedBarPath(0, 0, 0, 10, 4) != "" {
		t.Fatal("w=0 debería dar path vacío")
	}
}

func TestBuildInverterDayChart(t *testing.T) {
	m := BuildInverterDayChart("es", testSeries(), "solis", "Solis", "#0EA5E9", 720)
	if m.YMax != 3 { // max solis 2.2 + 0.4 → ceil 3
		t.Fatalf("yMax = %d", m.YMax)
	}
	if !strings.HasSuffix(m.PastPath, "Z") {
		t.Fatal("el pasado debe cerrarse como área")
	}
	if strings.HasSuffix(m.FuturePath, "Z") {
		t.Fatal("el futuro es línea, no área")
	}
	if len(m.TicksX) != 9 || len(m.TicksY) != m.YMax+1 {
		t.Fatalf("ticks %d/%d", len(m.TicksX), len(m.TicksY))
	}
}

func TestBuildCompareChart(t *testing.T) {
	colors := []string{"#0EA5E9", "#8B5CF6"}
	m := BuildCompareChart("es", testSeries(), 720, []string{"solis", "fox"},
		map[string]string{"solis": "Solis", "fox": "Fox"}, colors, nil, false)
	if len(m.InvPaths) != 2 {
		t.Fatalf("paths = %d", len(m.InvPaths))
	}
	if m.InvPaths[0].Var != "#0EA5E9" || m.InvPaths[1].Var != "#8B5CF6" {
		t.Fatalf("colores = %v / %v", m.InvPaths[0].Var, m.InvPaths[1].Var)
	}
	if m.YMax != 3 { // max 2.2 + 0.4 → ceil 3
		t.Fatalf("yMax = %d", m.YMax)
	}
	if strings.Contains(m.InvPaths[0].Path, "Z") {
		t.Fatal("las curvas de comparación son líneas")
	}
}

func TestBestIdx(t *testing.T) {
	if got := bestIdx([]float64{1, 5, 2}); got != 1 {
		t.Fatalf("best = %d", got)
	}
	if got := bestIdx([]float64{3, 3}); got != -1 {
		t.Fatalf("empate = %d", got)
	}
	if got := bestIdx([]float64{7}); got != -1 {
		t.Fatalf("single = %d", got)
	}
}

// TestDailyHistoryPaginates: with more than 1000 daily rows the window must
// still include the most recent days (LIMIT would silently truncate them).
func TestDailyHistoryPaginates(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "hist.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	// La ventana acaba en solar.TodayStr(): ancla el extremo nuevo a HOY.
	today, err := time.ParseInLocation("2006-01-02", solar.TodayStr(), time.Local)
	if err != nil {
		t.Fatalf("today: %v", err)
	}
	base := today
	const n = 2500
	for i := 0; i < n; i++ {
		date := base.AddDate(0, 0, -i).Format("2006-01-02")
		if err := d.UpsertDaily(db.DailyRow{Date: date, ProductionKwh: f64Ptr(float64(i))}); err != nil {
			t.Fatalf("upsert: %v", err)
		}
	}
	u := &UI{DB: d}
	rows := u.dailyHistory()
	if len(rows) != n {
		t.Fatalf("filas = %d (esperado %d)", len(rows), n)
	}
	last := rows[len(rows)-1]
	wantLast := base.Format("2006-01-02")
	if last.Date != wantLast {
		t.Fatalf("última fila = %s (esperado %s)", last.Date, wantLast)
	}
	first := rows[0]
	wantFirst := base.AddDate(0, 0, -(n - 1)).Format("2006-01-02")
	if first.Date != wantFirst {
		t.Fatalf("primera fila = %s (esperado %s)", first.Date, wantFirst)
	}
}

func TestInvMetasOf(t *testing.T) {
	hist := testDailyRows()
	inst := []install.Inverter{
		{Key: "solis", Name: "Solis", Model: "M1", Kwp: 4.4, Panels: "10 × 440 W", HasBattery: true, BatteryKwh: 5},
		{Key: "fox", Name: "Fox", Model: "M2", Kwp: 2.7},
	}
	metas := invMetasOf(inst, hist, time.Date(2026, 10, 5, 0, 0, 0, 0, time.Local))
	if len(metas) != 2 {
		t.Fatalf("metas = %d", len(metas))
	}
	if metas[0].MonthKwh != 21 || metas[0].TotalMwh != 0.021 {
		t.Fatalf("solis month/total = %v / %v", metas[0].MonthKwh, metas[0].TotalMwh)
	}
	if metas[1].MonthKwh != 14 || metas[1].TotalMwh != 0.014 {
		t.Fatalf("fox month/total = %v / %v", metas[1].MonthKwh, metas[1].TotalMwh)
	}
	// Fallback sin topología.
	fb := invMetasOf(nil, nil, time.Now())
	if len(fb) != 2 || fb[0].Key != "solis" || fb[1].Key != "fox" {
		t.Fatalf("fallback = %+v", fb)
	}
}

func TestInvSingleDayChartKeepsSingleIDAndGridSlot(t *testing.T) {
	view := inversoresView{pageProps: pageProps{Lang: "es"}, Palette: newPalette()}
	s := &invSingleView{
		Hero: invHeroModel{
			Name: "Deye", ModelText: "SUN-10K", Color: "#0EA5E9", NowText: "0,00",
			NowSignal: "$inv.deye.nowText", Panels: "14 × 450 W + 10 × 550 W",
			HasBattery: true, BatteryKwhText: "20", BatteryHref: "/battery",
			TempText: "41", Chip: invChip{Text: "Online", Dot: invDotOnline, Live: true}, ProducingText: "Produciendo ahora",
		},
		Kpis: []invKpiView{
			{Label: "Hoy", Num: 7, Dec: 1, Unit: "kWh"},
			{Label: "Este mes", Num: 85, Dec: 0, Unit: "kWh"},
			{Label: "Total acumulado", Sub: "desde la puesta en marcha", Num: 0.08, Dec: 2, Unit: "MWh"},
			{Label: "Rendimiento hoy", Num: 0.59, Dec: 2, Unit: "kWh/kWp"},
		},
		Chart:  chartWithBase(BuildInverterDayChart("es", testSeries(), "deye", "Deye", "#0EA5E9", 720), ""),
		Last14: buildLast14("es", testDailyRows(), "deye", 1, "#0EA5E9"),
	}
	var b strings.Builder
	if err := invSingle(view, s).Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	// The refresh patch targets #inv-day-<key>: only the inner wrapper may
	// carry that id, or the outer patch replaces the grid cell itself.
	if got := strings.Count(html, `id="inv-day-deye"`); got != 1 {
		t.Fatalf("id inv-day-deye aparece %d veces (esperado 1)", got)
	}
	if !strings.Contains(html, `id="inv-day-slot-deye"`) {
		t.Fatal("falta el slot de rejilla inv-day-slot-deye")
	}
	if !strings.Contains(html, `href="/battery"`) {
		t.Fatal("la batería debe enlazar a /battery")
	}
	if !strings.Contains(html, "14 × 450 W + 10 × 550 W") || !strings.Contains(html, "20 kWh") {
		t.Fatal("faltan los datos de placas o capacidad de batería")
	}
	if !strings.Contains(html, "Total acumulado") || !strings.Contains(html, "desde la puesta en marcha") {
		t.Fatal("el total debe explicar qué es")
	}
	if strings.Contains(html, "border-t border-app pt-4") {
		t.Fatal("la línea divisoria del hero debe desaparecer")
	}
	if !strings.Contains(html, "sm:border-l sm:border-app") {
		t.Fatal("los valores deben ir en una fila con separadores verticales")
	}
	if !strings.Contains(html, `title="Online"`) || !strings.Contains(html, `aria-label="Online"`) {
		t.Fatal("el estado debe ser un punto con tooltip Online")
	}
	if strings.Contains(html, "rounded-full px-2.5 py-1 text-[11px] font-semibold") {
		t.Fatal("el chip de estado no debe volver")
	}

	// Without a battery neither the capacity nor the battery link is painted.
	s.Hero.HasBattery = false
	var nb strings.Builder
	if err := invSingle(view, s).Render(t.Context(), &nb); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(nb.String(), `href="/battery"`) || strings.Contains(nb.String(), "20 kWh") {
		t.Fatal("un inversor sin batería no debe pintar la batería")
	}
}

func TestInvYesterdayDelta(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	hist := []db.DailyRow{{Date: "2026-12-30", InvertersKwh: jsonPtr(`{"deye":10}`)}}
	up, good, text, ok := invYesterdayDelta("es", "deye", 12, hist, now)
	if !ok || !up || !good || text != "20 % vs ayer" {
		t.Fatalf("subida = %v/%v/%q/%v", up, good, text, ok)
	}
	up, good, text, ok = invYesterdayDelta("es", "deye", 8, hist, now)
	if !ok || up || good || text != "20 % vs ayer" {
		t.Fatalf("bajada = %v/%v/%q/%v", up, good, text, ok)
	}
	if _, _, _, ok := invYesterdayDelta("es", "deye", 3, nil, now); ok {
		t.Fatal("sin fila de ayer no hay delta")
	}
	zero := []db.DailyRow{{Date: "2026-12-30", InvertersKwh: jsonPtr(`{"deye":0}`)}}
	if _, _, _, ok := invYesterdayDelta("es", "deye", 3, zero, now); ok {
		t.Fatal("ayer a cero no da porcentaje")
	}
}

func TestInvDayKwhAndPeaks(t *testing.T) {
	points := []solar.DayPoint{
		{T: 0, Solis: 1, Fox: 0.5},
		{T: 5, Solis: 2, Fox: 1},
		{T: 10, Solis: 0.5, Fox: 2},
	}
	kwhs, peaks := invDayKwhAndPeaks(points, []string{"solis", "fox"})
	// 5 min = 1/12 h: solis (1+2+0.5)/12; fox (0.5+1+2)/12.
	if math.Abs(kwhs[0]-3.5/12) > 1e-9 || math.Abs(kwhs[1]-3.5/12) > 1e-9 {
		t.Fatalf("kwh = %v / %v", kwhs[0], kwhs[1])
	}
	if peaks[0].V != 2 || peaks[0].T != 5 {
		t.Fatalf("peak solis = %+v", peaks[0])
	}
	if peaks[1].V != 2 || peaks[1].T != 10 {
		t.Fatalf("peak fox = %+v", peaks[1])
	}
}

func TestTotalShareOf(t *testing.T) {
	if got := totalShareOf([]float64{3, 1}, 0); math.Abs(got-75) > 1e-9 {
		t.Fatalf("share 0 = %v", got)
	}
	// Sin totales: todo al primero.
	if got := totalShareOf([]float64{0, 0}, 0); got != 100 {
		t.Fatalf("share vacío 0 = %v", got)
	}
	if got := totalShareOf([]float64{0, 0}, 1); got != 0 {
		t.Fatalf("share vacío 1 = %v", got)
	}
}

func TestInvSignalsOf(t *testing.T) {
	m := dashboardModel{
		Live:   &solar.LiveData{Solis: 1.5, Fox: 0.5, At: 721},
		Series: solar.DaySeries{Points: testSeries()},
	}
	sig := invSignalsOf("es", m, []string{"solis", "fox"})
	inv := sig["inv"].(map[string]any)
	s := inv["solis"].(map[string]any)
	if s["nowText"] != "1,50" {
		t.Fatalf("nowText = %v", s["nowText"])
	}
	// kWh hasta untilMin=721 (incluye T=720): solis 3.7/12; fox 2.28/12 → 62/38.
	if s["shareText"] != "62" {
		t.Fatalf("shareText = %v (esperado 62)", s["shareText"])
	}
	f := inv["fox"].(map[string]any)
	if f["shareText"] != "38" {
		t.Fatalf("shareText fox = %v (esperado 38)", f["shareText"])
	}
}

func TestBuildCompareChartNormalized(t *testing.T) {
	colors := []string{"#0EA5E9", "#8B5CF6"}
	kwps := []float64{4.4, 2.7}
	m := BuildCompareChart("es", testSeries(), 720, []string{"solis", "fox"},
		map[string]string{"solis": "Solis", "fox": "Fox"}, colors, kwps, true)
	if m.YMax != 1 {
		t.Fatalf("yMax normalizado = %d (esperado 1)", m.YMax)
	}
	// Ticks decimales 0..1 (recharts toFixed(1)).
	if len(m.TicksY) != 5 || m.TicksY[2].Label != "0.5" || m.TicksY[4].Label != "1.0" {
		t.Fatalf("ticks normalizados = %+v", m.TicksY)
	}
	if m.W != geomCompare.W || m.H != geomCompare.H {
		t.Fatalf("viewBox = %v x %v", m.W, m.H)
	}
}

// Con un solo inversor no hay nada que comparar ni histórico que consultar por
// inversor: la pestaña de comparativa y el botón de histórico no se pintan.
func TestInversoresSingleHidesCompareAndHistory(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "single.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.UpsertDaily(db.DailyRow{Date: solar.TodayStr(), ProductionKwh: f64Ptr(5)}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	if _, err := a.RegisterUser("nacho", "password1", "es", "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}
	store := install.NewStore()
	topo := store.Get()
	topo.Inverters = []install.Inverter{{Key: "solis", Name: "Solis", Kwp: 4.4}}
	store.Set(topo)

	u := New(a, d, nil, nil, store, extensions.NewStore(), nil, nil, solar.PriceConfig{}, nil)
	r := chi.NewRouter()
	u.Mount(r)
	r.NotFound(u.NotFound)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/inverters", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "/inverters/history") {
		t.Fatal("con un solo inversor no debería ofrecerse el histórico por inversor")
	}
	if strings.Contains(body, "Comparativa") {
		t.Fatal("con un solo inversor no debería haber pestaña de comparativa")
	}

	// Con dos inversores aparecen las dos cosas.
	topo.Inverters = append(topo.Inverters, install.Inverter{Key: "fox", Name: "Fox", Kwp: 2.7})
	store.Set(topo)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("GET", "/inverters", nil)
	req2.AddCookie(cookie)
	r.ServeHTTP(rec2, req2)
	body2 := rec2.Body.String()
	if !strings.Contains(body2, "/inverters/history") || !strings.Contains(body2, "Comparativa") {
		t.Fatal("con dos inversores deberían aparecer la comparativa y el histórico")
	}
}

// The last-14-days bars of one inverter must show the kWh that inverter
// produced, not its production times the share percentage. A 60 % inverter on a
// 10 kWh day produces 6 kWh, and that is what the bar and its tooltip must say.
func TestSingleViewLast14UsesAFraction(t *testing.T) {
	kwh := func(v float64) *float64 { return &v }
	hist := []db.DailyRow{{
		Date: "2026-12-21", ProductionKwh: kwh(10), SolisKwh: kwh(6), FoxKwh: kwh(4),
	}}
	pal := newPalette()
	m := dashboardModel{Invs: []install.Inverter{
		{Key: "solis", Name: "Solis"},
		{Key: "fox", Name: "Fox"},
	}}
	metas := invMetasOf(m.Invs, hist, time.Now())
	keys, _ := invKeysAndNames(m, metas)

	v := buildSingleView("es", "", pal, m, metas, keys, "solis", hist)
	if v == nil || len(v.Last14.Bars) == 0 {
		t.Fatal("sin barras que comprobar")
	}
	last := v.Last14.Bars[len(v.Last14.Bars)-1]
	if last.KwhText != "6,0" {
		t.Fatalf("la barra del día dice %q, esperado 6,0 kWh (60 %% de 10)", last.KwhText)
	}
	// And the tooltip of that bar carries the same figure.
	if len(v.Last14.Hover) == 0 || len(v.Last14.Hover[len(v.Last14.Hover)-1].Rows) == 0 {
		t.Fatal("la barra no tiene bocadillo")
	}
	if got := v.Last14.Hover[len(v.Last14.Hover)-1].Rows[0].Value; got != "6,0 kWh" {
		t.Fatalf("el bocadillo dice %q, esperado 6,0 kWh", got)
	}
}
