package web

import (
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/install"
	"helios-server/internal/solar"
)

func invTestSeries() []invHistSeries {
	return []invHistSeries{
		{Key: "solis", Name: "Solis", Color: "#111"},
		{Key: "fox", Name: "Fox", Color: "#222"},
	}
}

// Las barras apilan los kWh por inversor dentro de la fila del día y el total
// de la fila daily queda arriba (línea discontinua).
func TestInvHistBarsStackAndTotal(t *testing.T) {
	today := time.Date(2026, 12, 5, 0, 0, 0, 0, time.Local)
	var days []db.DailyRow
	for i := 3; i >= 1; i-- {
		d := today.AddDate(0, 0, -i).Format("2006-01-02")
		days = append(days, db.DailyRow{
			Date:          d,
			ProductionKwh: f64Ptr(10),
			InvertersKwh:  jsonPtr(`{"solis":6,"fox":4}`),
		})
	}
	m := buildInvHistBars("es", histNav(""), PeriodSemana, today, days, invTestSeries())
	if len(m.Rows) != 3 {
		t.Fatalf("filas = %d (esperado 3)", len(m.Rows))
	}
	row := m.Rows[0]
	if len(row.Segments) != 2 {
		t.Fatalf("segmentos = %d (esperado 2)", len(row.Segments))
	}
	plotH := invHistH - invHistTop - invHistBottom
	// El segmento de arriba (fox, el último apilado) lleva el redondeo; el de
	// abajo es un rectángulo plano.
	if !strings.Contains(row.Segments[1].D, "Q") {
		t.Fatalf("el segmento superior debería llevar el arco redondeado: %q", row.Segments[1].D)
	}
	if strings.Contains(row.Segments[0].D, "Q") {
		t.Fatalf("el segmento inferior no se redondea: %q", row.Segments[0].D)
	}
	sumH := 10.0 / 10 * plotH
	if math.Abs((m.PlotBottom-row.TotalY)-0) > 0.01 && row.TotalY > m.PlotBottom {
		t.Fatalf("la línea del total no puede quedar por debajo de la base")
	}
	wantTotalY := invHistY(10, 10)
	if math.Abs(row.TotalY-wantTotalY) > 0.01 {
		t.Fatalf("totalY = %v (esperado %v)", row.TotalY, wantTotalY)
	}
	totalTop := m.PlotBottom - sumH
	if math.Abs(totalTop-invHistY(10, 10)) > 0.01 {
		t.Fatalf("apilado = %v (esperado %v)", totalTop, invHistY(10, 10))
	}
	if !m.HasTotal {
		t.Fatal("la producción total debería pintarse como línea")
	}
}

// Los días sin dato de ningún inversor se saltan (el total ya lo explica el
// histórico).
func TestInvHistBarsSkipsEmptyDays(t *testing.T) {
	today := time.Date(2026, 12, 5, 0, 0, 0, 0, time.Local)
	days := []db.DailyRow{
		{Date: "2026-12-01", ProductionKwh: f64Ptr(10), InvertersKwh: jsonPtr(`{"solis":6,"fox":4}`)},
		{Date: "2026-12-02", ProductionKwh: f64Ptr(5)},
		{Date: "2026-12-03", ProductionKwh: f64Ptr(8), InvertersKwh: jsonPtr(`{"solis":8}`)},
	}
	m := buildInvHistBars("es", histNav(""), PeriodSemana, today, days, invTestSeries())
	if len(m.Rows) != 2 {
		t.Fatalf("filas = %d (esperado 2, el día sin datos se salta)", len(m.Rows))
	}
	// El año agrega por mes sin línea de total.
	anual := buildInvHistBars("es", histNav(""), PeriodAno, today, days, invTestSeries())
	if len(anual.Rows) != 1 {
		t.Fatalf("filas del año = %d (esperado 1 mes)", len(anual.Rows))
	}
	if anual.HasTotal {
		t.Fatal("el año no pinta línea de total")
	}
	if math.Abs(anual.Rows[0].Segments[0].Value-14) > 0.001 {
		t.Fatalf("solis del mes = %v (esperado 14)", anual.Rows[0].Segments[0].Value)
	}
}

// La curva del día sale de la serie (kW por inversor) y usa el fallback
// Solis/Fox de los puntos antiguos.
func TestInvHistDayCurves(t *testing.T) {
	points := []solar.DayPoint{
		{T: 0, Solis: 0, Fox: 0},
		{T: 600, Solis: 1.5, Fox: 0.5},
		{T: 720, Inverters: map[string]float64{"solis": 2.5, "fox": 1.0}},
		{T: 840, Inverters: map[string]float64{"solis": 1.0, "fox": 0.5}},
	}
	m := buildInvHistDay("es", points, invTestSeries(), 720, true, false)
	if m.Empty {
		t.Fatal("con puntos no puede estar vacío")
	}
	if len(m.Lines) != 2 {
		t.Fatalf("líneas = %d", len(m.Lines))
	}
	// Pico de la curva de solis: 2,5 kW -> dominio 2,5.
	if math.Abs(m.YMax-2.5) > 0.001 {
		t.Fatalf("yMax = %v (esperado 2,5)", m.YMax)
	}
	if m.Lines[0].PeakKw < 2.49 {
		t.Fatalf("pico solis = %v", m.Lines[0].PeakKw)
	}
	// kWh integrado con el paso de la serie (5 min): (0+1,5+2,5+1,0) * 5/60.
	want := (0 + 1.5 + 2.5 + 1.0) * stepMin / 60
	if math.Abs(m.Lines[0].Kwh-want) > 0.01 {
		t.Fatalf("kWh solis = %v (esperado %v)", m.Lines[0].Kwh, want)
	}
	if !m.HasNow {
		t.Fatal("el día de hoy pinta la línea AHORA")
	}
	if len(m.Hover) == 0 {
		t.Fatal("faltan las columnas de hover")
	}
	// Sin puntos: modelo vacío, sin líneas.
	empty := buildInvHistDay("es", nil, invTestSeries(), 0, false, false)
	if !empty.Empty || len(empty.Lines) != 0 {
		t.Fatal("sin serie el modelo debe salir vacío")
	}
}

// El conjunto de inversores cae a Solis/Fox solo si hay datos de ellos.
func TestInvHistSeriesFallback(t *testing.T) {
	pal := newPalette()
	hist := []db.DailyRow{{Date: "2026-12-01", InvertersKwh: jsonPtr(`{"solis":6}`)}}
	list := invHistSeriesOf(nil, hist, pal)
	if len(list) != 1 || list[0].Key != "solis" {
		t.Fatalf("con solo solis: %+v", list)
	}
	// Con topología manda la topología.
	topo := []install.Inverter{{Key: "a", Name: "A"}, {Key: "b", Name: "B"}, {Key: "c", Name: "C"}}
	list = invHistSeriesOf(topo, hist, pal)
	if len(list) != 3 || list[2].Key != "c" {
		t.Fatalf("con topología: %+v", list)
	}
	// Sin datos ni topología: par clásico para no dejar la página muda.
	list = invHistSeriesOf(nil, nil, pal)
	if len(list) != 2 {
		t.Fatalf("sin datos: %+v", list)
	}
}

// La página responde 200 con datos, pinta las dos series, las tarjetas de
// resumen y enlaces de navegación que conservan el inversor.
func TestInvHistoricoPageWithData(t *testing.T) {
	_, r := historicoTestUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/inversores/historico", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Reparto entre inversores",
		"Reparto entre inversores",
		"Producción total",
		"Día", "Semana", "Mes", "Año",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en la página", want)
		}
	}
	// Fijar un inversor deja solo su serie en la leyenda.
	req2 := httptest.NewRequest("GET", "/inversores/historico?inv=solis", nil)
	req2.AddCookie(cookie)
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != 200 {
		t.Fatalf("status con inv = %d", rec2.Code)
	}
	if !strings.Contains(rec2.Body.String(), "&amp;inv=solis") && !strings.Contains(rec2.Body.String(), "&inv=solis") {
		t.Fatal("los enlaces de periodo deberían conservar el inversor")
	}
	// Fijado un inversor, el reparto tiene una sola serie (no hay donut vacío).
	if !strings.Contains(rec2.Body.String(), "Reparto entre inversores") {
		t.Fatal("falta la tarjeta de reparto con el inversor fijado")
	}
}

// La página entra en la navegación sin recargar (el handler pinta el bloque
// "page" que /ui/nav parchea).
func TestInvHistoricoInSpaNav(t *testing.T) {
	_, r := historicoTestUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))
	req := httptest.NewRequest("GET", "/ui/nav?path=%2Finversores%2Fhistorico", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"invh-body", "Producción por inversor"} {
		if !strings.Contains(body, want) {
			t.Fatalf("la navegación sin recargar no trae %q", want)
		}
	}
}

// El parche Datastar devuelve el cuerpo sin el shell.
func TestInvHistoryPatchBody(t *testing.T) {
	_, r := historicoTestUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/ui/inv-historico?period=mes", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "invh-body") {
		t.Fatal("el parche debe traer el bloque invh-body")
	}
	if strings.Contains(body, "<html") || strings.Contains(body, "data-on:click=\"location.href='/login'") {
		t.Fatal("el parche no debe incluir el documento completo")
	}
}
