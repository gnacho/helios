package web

import (
	"net/http"
	"net/url"
	"time"

	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/solar"
)

// Refresco de las graficas que crecen durante el dia. El trazo se pinta en el
// servidor al cargar y solo los numeros viajan por SSE, asi que la curva se
// quedaba congelada hasta recargar. Cada contenedor pide su fragmento con
// data-on-interval y Datastar reemplaza su contenido interior: mismo patron
// que el polling de Ajustes.

type chartPatch struct {
	sel   string
	comp  templ.Component
	outer bool
}

func patchCharts(w http.ResponseWriter, r *http.Request, patches []chartPatch) {
	gen := datastar.NewSSE(w, r)
	for _, p := range patches {
		mode := datastar.WithModeInner()
		if p.outer {
			mode = datastar.WithModeOuter()
		}
		if err := gen.PatchElementTempl(p.comp, datastar.WithSelectorID(p.sel), mode); err != nil {
			return
		}
	}
}

// handleChgCurvePatch serves GET /ui/chg-curve?key=: curva del dia de un cargador.
func (u *UI) handleChgCurvePatch(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	pal := newPalette()
	key := r.URL.Query().Get("key")
	curve := chgDayCurveChart(lang, nil, pal.Consumo)
	if u.ExtStore != nil && u.Ext != nil && u.ExtHA != nil {
		if ch := extensions.GetChargerByKey(u.ExtStore.Get(), key); ch != nil {
			c := u.Ext.ChargerDayCurve(u.ExtHA, solar.TodayStr(), ch)
			curve = chgDayCurveChart(lang, c.Points, pal.Consumo)
		}
	}
	patchCharts(w, r, []chartPatch{{sel: "chg-curve-" + key, comp: chgCurveSVG(curve)}})
}

// handleDayChartPatch serves GET /ui/day-chart: curva del dia del panel.
func (u *UI) handleDayChartPatch(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	pal := newPalette()
	m := u.buildDashboard(pal)
	ik, in := chartInvKeys(m)
	chart, chartBattery := buildDashboardDayCharts(lang, "", m.Series.Points, untilMin(m), ik, in)
	bars := buildDashboardBarsChart(lang, m.Series.Points, pal)
	d := dashboardView{pageProps: pageProps{Lang: lang}, Chart: chart, ChartBattery: chartBattery, Bars: bars}
	patchCharts(w, r, []chartPatch{{sel: "day-chart", comp: dayChartBody(d)}})
}

// handleBatChartsPatch serves GET /ui/bat-charts: aguja de SOC y graficas del dia.
func (u *UI) handleBatChartsPatch(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	pal := newPalette()
	m := u.buildDashboard(pal)
	now := time.Now()
	day := flowDayParam(r.URL.Query().Get("day"), now)
	if day.Before(startOfDay(now)) {
		flow := batFlowWithBase(buildBatFlowChartForDay(lang, u.flowDayPoints(day), pal, day), "")
		patchCharts(w, r, []chartPatch{{sel: "bat-flow", comp: batFlowBody(flow), outer: true}})
		return
	}
	view := bateriaView{pageProps: pageProps{Lang: lang}, Palette: pal}
	patchCharts(w, r, []chartPatch{
		{sel: "soc-gauge", comp: socGaugeSVG(view, buildSocGauge(lang, liveSocPtr(m.Live), batteryCapacityKwh(m), pal)), outer: true},
		{sel: "bat-flow", comp: batFlowBody(batFlowWithBase(buildBatFlowChartForDay(lang, m.Series.Points, pal, day), "")), outer: true},
		{sel: "soc-day", comp: socDaySVG(buildSocDayChart(lang, m.Series.Points, untilMin(m), pal)), outer: true},
	})
}

// handleInvChartsPatch serves GET /ui/inv-charts?key=: curva del dia de un
// inversor o la comparativa (?key=compare).
func (u *UI) handleInvChartsPatch(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	pal := newPalette()
	patchInvCharts(w, r, lang, "", pal, u.buildDashboard(pal), u.dailyHistory(), r.URL.Query())
}

// patchInvCharts repaints one inverter curve, or the comparison. The base is
// the navigation prefix the repainted fragment keeps refreshing itself with:
// empty on an installation, /hub/{site} when the hub is showing one. Without
// it the first refresh would land back on the hub, which has no curve.
func patchInvCharts(w http.ResponseWriter, r *http.Request, lang, base string, pal Palette, m dashboardModel, hist []db.DailyRow, q url.Values) {
	metas := invMetasOf(m.Invs, hist, time.Now())
	key := q.Get("key")

	if key == "compare" {
		keys, names := invKeysAndNames(m, metas)
		norm := q.Get("norm") == "1"
		cv := buildCompareView(lang, pal, m, metas, keys, names, norm)
		if cv == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		view := inversoresView{pageProps: pageProps{Lang: lang, SiteBase: base}, Palette: pal}
		patchCharts(w, r, []chartPatch{{sel: "inv-compare", comp: invCompareSVG(view, cv.Chart, norm), outer: true}})
		return
	}

	idx := -1
	for i := range metas {
		if metas[i].Key == key {
			idx = i
			break
		}
	}
	if idx < 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	chart := BuildInverterDayChart(lang, m.Series.Points, key, metas[idx].Name, InverterColor(key, pal, idx), untilMin(m))
	patchCharts(w, r, []chartPatch{{sel: "inv-day-" + key, comp: invDaySVG(chartWithBase(chart, base)), outer: true}})
}
