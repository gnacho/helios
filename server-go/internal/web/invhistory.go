package web

import (
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/starfederation/datastar-go/datastar"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/install"
	"helios-server/internal/solar"
)

// Per-inverter history: the whole daily table (daily.inverters_kwh, with the
// legacy solis/fox columns as fallback) rendered with the same card language
// and period selector as /historico. /historico answers "how much did the
// house produce"; this page answers "and how much did each inverter?".
//
// Semana/mes/ano paint stacked columns per inverter plus a dashed line with
// the total production of the daily row. The day view draws one power curve
// per inverter from the day series (the daily row only has the day closed).

const (
	invHistW      = 767.0
	invHistH      = 320.0
	invHistTop    = 12.0
	invHistSideL  = 34.0
	invHistSideR  = 14.0
	invHistBottom = 24.0
)

func invHistX(t float64) float64 {
	return invHistSideL + t/1440*(invHistW-invHistSideL-invHistSideR)
}

// invHistY maps a kWh value into the plot box.
func invHistY(v, max float64) float64 {
	if max <= 0 {
		max = 1
	}
	return invHistTop + (1-v/max)*(invHistH-invHistTop-invHistBottom)
}

// invHistSeries is one inverter of the set: key, display name and color.
type invHistSeries struct {
	Key   string
	Name  string
	Color string
}

// invHistLegItem is one row of the legend/totals strip.
type invHistLegItem struct {
	Key       string
	Name      string
	Color     string
	Kwh       float64
	KwhText   string
	SharePct  float64
	ShareText string
}

// invHistSeg is one stacked piece of a bar.
type invHistSeg struct {
	Key   string
	Color string
	D     string
	Value float64
}

// invHistStackBar is one day (or month) of the stacked chart.
type invHistStackBar struct {
	Label     string
	Href      string
	Title     string
	IsToday   bool
	ShowLabel bool
	Segments  []invHistSeg // bottom-up, last one carries the rounded top
	BarX      float64
	BarW      float64
	TotalY    float64
	HasLine   bool
}

// invHistBarsModel is the stacked bars chart (semana/mes/ano).
type invHistBarsModel struct {
	Lang       string
	Rows       []invHistStackBar
	TicksY     []chartTick
	MaxKw      float64
	TotalPath  string
	HasTotal   bool
	PlotRightX float64
	PlotBottom float64
	ColorTotal string
	Hover      []hoverCol
	// BarsTotal y RawTotal: suma de los segmentos y total de la fila daily del
	// día (vista del día).
	BarsTotal float64
	RawTotal  float64
}

// invHistLine is one inverter curve of the day view.
type invHistLine struct {
	Key    string
	Name   string
	Color  string
	Area   string
	Stroke string
	Kwh    float64
	PeakKw float64
}

// invHistDayModel is the day curves by inverter (from the day series).
type invHistDayModel struct {
	Lang        string
	Lines       []invHistLine
	TicksX      []chartTick
	TicksY      []chartTick
	YMax        float64
	PlotRightX  float64
	PlotBottomY float64
	NowX        float64
	HasNow      bool
	Estimated   bool
	Empty       bool
	Hover       []hoverCol
}

// invHistoryView is the whole inverter-history page body.
type invHistoryView struct {
	pageProps
	Palette     Palette
	Period      Period
	Selector    periodSelectorView
	Subtitle    string
	Invs        []invHistSeries
	FixKey      string
	Legend      []invHistLegItem
	TotalKwh    float64
	TotalText   string
	PeakDay     string
	PeakKwh     float64
	PeakText    string
	Rev         string
	RevClass    string
	IsDay       bool
	Empty       bool
	Bars        invHistBarsModel
	Day         invHistDayModel
	DrillHint   string
	Note        string
	TodayAnchor time.Time
	Donut       donutModel
	DayLines    []invHistLine
	Insight     string
}

// invHistURL is the period navigation of the inverter page; the inverter key
// (?inv=) travels with every link so changing the period keeps the choice.
func invHistURL(nav histNav, p Period, anchor time.Time, fixKey string) string {
	u := string(nav) + "/inversores/historico?period=" + string(p) + "&anchor=" + anchor.Format("2006-01-02")
	if fixKey != "" {
		u += "&inv=" + fixKey
	}
	return u + "#grafico"
}

func invHistPatch(nav histNav, p Period, a time.Time, rev int, fixKey string) string {
	u := string(nav) + "/ui/inv-historico?period=" + string(p) + "&anchor=" + a.Format("2006-01-02") + "&rev=" + strconv.Itoa(rev)
	if fixKey != "" {
		u += "&inv=" + fixKey
	}
	return "@get('" + u + "')"
}

// buildInvHistSelector reuses the histórico selector (same tabs/arrows/labels)
// with the inverter-page URLs and patches so the anchors behave identically.
func buildInvHistSelector(lang string, nav histNav, period Period, anchor, today time.Time, rev int, fixKey string) periodSelectorView {
	v := buildPeriodSelector(lang, nav, period, anchor, today, rev)
	v.PrevURL = invHistURL(nav, period, shiftAnchor(period, anchor, -1), fixKey)
	v.NextURL = invHistURL(nav, period, shiftAnchor(period, anchor, 1), fixKey)
	v.TodayURL = invHistURL(nav, period, initialAnchor(period, today), fixKey)
	for i := range v.Tabs {
		p, _ := periodOf(v.Tabs[i].Key)
		a := initialAnchor(p, today)
		v.Tabs[i].URL = invHistURL(nav, p, a, fixKey)
		v.Tabs[i].Patch = invHistPatch(nav, p, a, rev+1, fixKey)
	}
	v.PatchPrev = invHistPatch(nav, period, shiftAnchor(period, anchor, -1), rev+1, fixKey)
	v.PatchNext = invHistPatch(nav, period, shiftAnchor(period, anchor, 1), rev+1, fixKey)
	v.PatchToday = invHistPatch(nav, period, initialAnchor(period, today), rev+1, fixKey)
	return v
}

// invHistSeriesOf lists the inverters to paint: the topology when it has
// entries, else the classic Solis/Fox pair. A fallback inverter only shows up
// when the daily table has data for it, so a single-inverter install does not
// paint an empty Fox column.
func invHistSeriesOf(inst []install.Inverter, hist []db.DailyRow, pal Palette) []invHistSeries {
	var list []invHistSeries
	if len(inst) > 0 {
		for i, inv := range inst {
			list = append(list, invHistSeries{Key: inv.Key, Name: inv.Name, Color: InverterColor(inv.Key, pal, i)})
		}
		return list
	}
	fallback := []invHistSeries{
		{Key: "solis", Name: "Solis"},
		{Key: "fox", Name: "Fox"},
	}
	for _, s := range fallback {
		if kwhSum(hist, s.Key) > 0 {
			list = append(list, invHistSeries{Key: s.Key, Name: s.Name, Color: InverterColor(s.Key, pal, len(list))})
		}
	}
	if len(list) == 0 {
		for i, s := range fallback {
			list = append(list, invHistSeries{Key: s.Key, Name: s.Name, Color: InverterColor(s.Key, pal, i)})
		}
	}
	return list
}

// invHistGroup is one bar of the stacked chart.
type invHistGroup struct {
	date    time.Time
	label   string
	title   string
	href    string
	kwh     map[string]float64
	total   float64
	hasLine bool
}

// buildInvHistBars builds the stacked bars for semana/mes/ano. Only days with
// data for any inverter are painted.
func buildInvHistBars(lang string, nav histNav, p Period, today time.Time, days []db.DailyRow, invs []invHistSeries) invHistBarsModel {
	return buildInvHistBarsOpt(lang, nav, p, today, days, invs, nil)
}

// buildInvHistBarsOpt is buildInvHistBars with a switch for the raw daily view:
// with raw the value comes from each row of the daily window (the "Producción
// por inversor" card with the Day tab, which must agree with the summary
// cards), without it from the day series, bucket by bucket.
func buildInvHistBarsOpt(lang string, nav histNav, p Period, today time.Time, days []db.DailyRow, invs []invHistSeries, series map[string][]solar.DayPoint) invHistBarsModel {
	m := invHistBarsModel{
		Lang:       lang,
		PlotRightX: invHistW - invHistSideR,
		PlotBottom: invHistH - invHistBottom,
		ColorTotal: "var(--text-faint)",
	}
	var groups []invHistGroup
	if p == PeriodAno {
		byMonth := map[time.Time]map[string]float64{}
		var order []time.Time
		for _, d := range days {
			dt, ok := parseDayDate(d.Date)
			if !ok {
				continue
			}
			first := time.Date(dt.Year(), dt.Month(), 1, 0, 0, 0, 0, time.Local)
			a := byMonth[first]
			if a == nil {
				a = map[string]float64{}
				byMonth[first] = a
				order = append(order, first)
			}
			for _, inv := range invs {
				a[inv.Key] += dailyInvKwh(d, inv.Key)
			}
		}
		sort.Slice(order, func(i, j int) bool { return order[i].Before(order[j]) })
		for _, first := range order {
			groups = append(groups, invHistGroup{
				date:  first,
				label: monthName(lang, first.Month(), true),
				title: monthName(lang, first.Month(), false) + " " + strconv.Itoa(first.Year()),
				href:  invHistURL(nav, PeriodMes, first, ""),
				kwh:   byMonth[first],
			})
		}
	} else {
		for _, d := range days {
			dt, ok := parseDayDate(d.Date)
			if !ok {
				continue
			}
			g := invHistGroup{
				date:  dt,
				label: weekdayNarrow(lang, dt.Weekday()) + " " + strconv.Itoa(dt.Day()),
				title: fmtDayMonthLong(lang, dt),
				href:  nav.url(PeriodDia, dt),
				kwh:   map[string]float64{},
			}
			any := false
			for _, inv := range invs {
				// Con serie se usa la integral de potencia del día (coincide
				// con la curva del dashboard y no depende de qué columnas
				// guardó la consolidación); sin ella, la fila daily.
				var v float64
				if pts, ok := series[d.Date]; ok && len(pts) > 0 {
					for _, pt := range pts {
						v += seriesInvValue(pt, inv.Key)
					}
					v *= float64(stepMin) / 60
				} else {
					v = dailyInvKwh(d, inv.Key)
				}
				g.kwh[inv.Key] = v
				if v > 0 {
					any = true
				}
			}
			if !any {
				continue
			}
			g.total = derefF(d.ProductionKwh)
			g.hasLine = g.total > 0
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		return m
	}

	peak := 0.0
	for _, g := range groups {
		var sum float64
		for _, inv := range invs {
			sum += g.kwh[inv.Key]
		}
		if sum > peak {
			peak = sum
		}
		if g.total > peak {
			peak = g.total
		}
	}
	if peak <= 0 {
		return m
	}
	yMax := math.Ceil(peak)
	tickStep := math.Max(1, math.Ceil(yMax/5))
	for v := 0.0; v <= yMax; v += tickStep {
		m.TicksY = append(m.TicksY, chartTick{X: invHistSideL - 6, Y: invHistY(v, yMax) + 4, Label: strconv.Itoa(int(v))})
	}

	plotW := invHistW - invHistSideL - invHistSideR
	slot := plotW / float64(len(groups))
	barW := slot * 0.58
	if p == PeriodMes {
		barW = slot * 0.72
	}
	if barW < 3 {
		barW = 3
	}
	plotH := invHistH - invHistTop - invHistBottom
	radius := math.Min(4, barW/2)
	var totalPts []cpoint
	for i, g := range groups {
		x := invHistSideL + float64(i)*slot + (slot-barW)/2
		row := invHistStackBar{
			Label:     g.label,
			Title:     g.title,
			Href:      g.href,
			IsToday:   sameDay(g.date, today),
			ShowLabel: p != PeriodMes || i%3 == 0,
			BarX:      x,
			BarW:      barW,
		}
		last := ""
		for _, inv := range invs {
			if g.kwh[inv.Key] > 0 {
				last = inv.Key
			}
		}
		top := m.PlotBottom
		for _, inv := range invs {
			v := g.kwh[inv.Key]
			if v <= 0 {
				continue
			}
			h := v / yMax * plotH
			y := top - h
			var d string
			if inv.Key == last {
				d = topRoundedBarPath(x, y, barW, h, radius)
			} else {
				d = rectPath(x, y, barW, h)
			}
			row.Segments = append(row.Segments, invHistSeg{Key: inv.Key, Color: inv.Color, D: d, Value: v})
			top = y
		}
		if g.hasLine && p != PeriodAno {
			row.TotalY = invHistY(g.total, yMax)
			row.HasLine = true
			totalPts = append(totalPts, cpoint{x + barW/2, row.TotalY})
		}
		m.Rows = append(m.Rows, row)
	}
	m.MaxKw = yMax
	var barsSum, rawSum float64
	for _, g := range groups {
		for _, inv := range invs {
			barsSum += g.kwh[inv.Key]
		}
		rawSum += g.total
	}
	m.BarsTotal = barsSum
	m.RawTotal = rawSum
	if len(totalPts) > 1 {
		m.TotalPath = monotoneLine(totalPts)
		m.HasTotal = true
	}

	var samples []hoverSample
	for i, g := range groups {
		if i >= len(m.Rows) {
			break
		}
		var rows []hoverRow
		for _, inv := range invs {
			v := g.kwh[inv.Key]
			if v <= 0 {
				continue
			}
			rows = append(rows, hoverRow{Color: inv.Color, Label: inv.Name, Value: fmtEnergy(lang, v) + " kWh"})
		}
		if g.hasLine {
			rows = append(rows, hoverRow{Color: "var(--text-faint)", Label: T(lang, "common.production"), Value: fmtEnergy(lang, g.total) + " kWh"})
		}
		samples = append(samples, hoverSample{X: m.Rows[i].BarX + barW/2, W: slot, Title: g.title, Rows: rows})
	}
	m.Hover = buildHoverCols(samples, hoverBox{invHistSideL, invHistW - invHistSideR, invHistTop, m.PlotBottom})
	for i := range m.Hover {
		if i < len(m.Rows) {
			m.Hover[i].Href = m.Rows[i].Href
		}
	}
	return m
}

// rectPath is the plain piece between two stacked segments.
func rectPath(x, y, w, h float64) string {
	return "M" + r2s(x) + " " + r2s(y) + "H" + r2s(x+w) + "V" + r2s(y+h) + "H" + r2s(x) + "Z"
}

// invHistDayTicks is the 3-hour X axis of the day view.
func invHistDayTicks() []chartTick {
	var ticks []chartTick
	for _, t := range axisTicksX {
		ticks = append(ticks, chartTick{X: invHistX(float64(t)), Y: invHistH - 6, Label: fmtTime(t)})
	}
	return ticks
}

// buildInvHistDay draws one power curve per inverter from the day series
// (DayPoint.Inverters, with the Solis/Fox fallback), plus the AHORA line when
// the day is today.
func buildInvHistDay(lang string, points []solar.DayPoint, invs []invHistSeries, nowMin int, isToday bool, estimated bool) invHistDayModel {
	m := invHistDayModel{
		Lang:        lang,
		TicksX:      invHistDayTicks(),
		PlotRightX:  invHistW - invHistSideR,
		PlotBottomY: invHistH - invHistBottom,
		HasNow:      isToday,
		NowX:        invHistX(float64(roundStep(nowMin))),
		Estimated:   estimated,
	}
	if len(points) == 0 {
		m.Empty = true
		return m
	}
	// Domain: a round ceiling of the peak inverter power (min 1 kW).
	peak := 0.0
	for _, p := range points {
		for _, inv := range invs {
			if v := seriesInvValue(p, inv.Key); v > peak {
				peak = v
			}
		}
	}
	yMax := math.Max(1, math.Ceil(peak))
	if yMax > 2 {
		// Redondeo a 0.5 kW para que los ticks no salgan con decimales raros.
		yMax = math.Ceil(peak*2) / 2
	}
	m.YMax = yMax
	step := yMax
	if yMax > 5 {
		step = math.Ceil(yMax / 4)
	} else if yMax > 2 {
		step = 1
	} else {
		step = 0.5
	}
	for v := 0.0; v <= yMax+0.001; v += step {
		m.TicksY = append(m.TicksY, chartTick{X: invHistSideL - 6, Y: invHistY(v, yMax) + 4, Label: formatNumber(lang, v, 1)})
	}
	baseline := invHistY(0, yMax)
	for _, inv := range invs {
		var pts []cpoint
		var kwh, pk float64
		for _, p := range points {
			v := seriesInvValue(p, inv.Key)
			pts = append(pts, cpoint{invHistX(float64(p.T)), invHistY(v, yMax)})
			kwh += v * (float64(stepMin) / 60)
			if v > pk {
				pk = v
			}
		}
		m.Lines = append(m.Lines, invHistLine{
			Key: inv.Key, Name: inv.Name, Color: inv.Color,
			Area:   areaPath(pts, baseline),
			Stroke: monotoneLine(pts),
			Kwh:    kwh,
			PeakKw: pk,
		})
	}
	m.Hover = dayHoverColumns(points, func(t float64) float64 { return invHistX(t) },
		hoverBox{invHistSideL, invHistW - invHistSideR, invHistTop, invHistH - invHistBottom},
		func(p solar.DayPoint) []hoverRow {
			var rows []hoverRow
			for _, inv := range invs {
				v := seriesInvValue(p, inv.Key)
				if v <= 0.001 {
					continue
				}
				rows = append(rows, hoverRow{Color: inv.Color, Label: inv.Name, Value: fmtKwVal(lang, v) + " kW"})
			}
			if len(rows) == 0 {
				rows = append(rows, hoverRow{Color: "var(--text-faint)", Label: T(lang, "common.production"), Value: fmtKwVal(lang, p.Production) + " kW"})
			}
			return rows
		})
	return m
}

// invHistTotals sums each inverter over the visible window and builds the
// legend strip (kWh + share) with the peak day of the window.
func invHistTotals(lang string, days []db.DailyRow, invs []invHistSeries) ([]invHistLegItem, float64, string, float64) {
	sums := map[string]float64{}
	var total float64
	for _, d := range days {
		for _, inv := range invs {
			// Sin reparto en la fila, el inversor no aporta (nunca a medias:
			// la fila daily guarda el reparto completo o ninguno).
			if d.InvertersKwh == nil && derefF(d.SolisKwh) == 0 && derefF(d.FoxKwh) == 0 {
				continue
			}
			v := dailyInvKwh(d, inv.Key)
			sums[inv.Key] += v
			total += v
		}
	}
	items := make([]invHistLegItem, 0, len(invs))
	for _, inv := range invs {
		v := sums[inv.Key]
		pct := 0.0
		if total > 0 {
			pct = v / total * 100
		}
		items = append(items, invHistLegItem{
			Key:       inv.Key,
			Name:      inv.Name,
			Color:     inv.Color,
			Kwh:       v,
			KwhText:   fmtEnergy(lang, v),
			SharePct:  pct,
			ShareText: fmtInt(lang, pct),
		})
	}
	// Mejor día (producción total de la fila daily) dentro de la ventana.
	bestDate, bestKwh := "", 0.0
	for _, d := range days {
		if v := derefF(d.ProductionKwh); v > bestKwh {
			bestKwh = v
			bestDate = d.Date
		}
	}
	return items, total, bestDate, bestKwh
}

// invHistInsight is the sentence under the share card: which inverter leads
// the window and by how much, or that there is no split to compare.
func invHistInsight(lang string, legend []invHistLegItem) string {
	best := invHistLegItem{}
	for _, it := range legend {
		if it.Kwh > best.Kwh {
			best = it
		}
	}
	if best.Kwh <= 0 {
		if len(legend) > 1 {
			return T(lang, "invhistorico.shareNoSplit")
		}
		return T(lang, "invhistorico.shareEmpty")
	}
	return T(lang, "invhistorico.lead", map[string]string{
		"name": best.Name,
		"pct":  best.ShareText,
		"kwh":  best.KwhText,
	})
}

func (u *UI) handleInversoresHistorico(w http.ResponseWriter, r *http.Request) {
	v := u.buildInvHistoryView(r)
	_ = InvHistoryPage(v).Render(r.Context(), w)
}

// handleInvHistoryPatch answers the Datastar period navigation: it swaps
// #invh-body in place, like the histórico page does with #hist-body.
func (u *UI) handleInvHistoryPatch(w http.ResponseWriter, r *http.Request) {
	v := u.buildInvHistoryView(r)
	gen := datastar.NewSSE(w, r)
	_ = gen.PatchElementTempl(invHistoryBody(v), datastar.WithSelectorID("invh-body"), datastar.WithModeOuter())
}

// invHistSource is where the per-inverter history comes from: an installation
// fills it from its database and Home Assistant, the hub from the API of the
// installation it is showing.
type invHistSource struct {
	Hist      []db.DailyRow
	Inverters []install.Inverter
	// DaySeries is the power curve of one day, for the day view.
	DaySeries func(date string) (solar.DaySeries, bool)
	// SeriesCache is the per-day split fallback for rows without an
	// inverters_kwh column. A hub leaves it nil: asking a remote installation
	// for a whole month of curves to fill in a gap is not worth the wait.
	SeriesCache func(days []db.DailyRow, today time.Time) map[string][]solar.DayPoint
}

// buildInvHistoryView gathers everything the page needs.
func (u *UI) buildInvHistoryView(r *http.Request) invHistoryView {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	p := u.baseProps(r, userID, "/inversores", "")
	p.Title = T(lang, "invhistorico.title")
	return buildInvHistory(lang, p, newPalette(), r.URL.Query(), u.localInvHistSource())
}

// localInvHistSource reads the per-inverter history of this installation.
func (u *UI) localInvHistSource() invHistSource {
	src := invHistSource{SeriesCache: u.invHistSeriesCache}
	if u.DB != nil {
		src.Hist = u.dailyHistory()
	}
	if u.Install != nil {
		src.Inverters = u.Install.Get().Inverters
	}
	if u.Solar != nil && u.HA != nil {
		src.DaySeries = func(date string) (solar.DaySeries, bool) {
			s, err := u.Solar.GetDaySeries(u.HA, date)
			if err != nil {
				return solar.DaySeries{}, false
			}
			return s, true
		}
	}
	return src
}

func buildInvHistory(lang string, p pageProps, pal Palette, q url.Values, src invHistSource) invHistoryView {
	// Links hang off the frame: empty on an installation, /hub/{site} when
	// the hub is showing one.
	nav := histNav(p.SiteBase)
	today := startOfDay(time.Now())
	period := PeriodSemana
	if ps, ok := periodOf(q.Get("period")); ok {
		period = ps
	}
	revNum, _ := strconv.Atoi(q.Get("rev"))
	anchor := initialAnchor(period, today)
	if a, err := time.ParseInLocation("2006-01-02", q.Get("anchor"), time.Local); err == nil {
		anchor = startOfDay(a)
	}

	v := invHistoryView{
		pageProps: p,
		Palette:   pal,
		Period:    period,
		Rev:       string(period) + "-" + anchor.Format("2006-01-02"),
		RevClass:  revClass(revNum),
		IsDay:     period == PeriodDia,
		Note:      T(lang, "inversores.localData"),
	}
	fixKey := q.Get("inv")

	hist := src.Hist
	invs := invHistSeriesOf(src.Inverters, hist, pal)
	if fixKey != "" {
		var kept []invHistSeries
		for _, s := range invs {
			if s.Key == fixKey {
				kept = append(kept, s)
			}
		}
		if len(kept) > 0 {
			invs = kept
		} else {
			fixKey = ""
		}
	}
	v.Invs = invs
	v.FixKey = fixKey
	v.Selector = buildInvHistSelector(lang, nav, period, anchor, today, revNum, fixKey)
	v.TodayAnchor = initialAnchor(period, today)

	days := rowsInWindow(period, anchor, hist)
	var legend []invHistLegItem
	var total float64
	var peakDate string
	var peakKwh float64
	if period == PeriodDia {
		// Dos fuentes que no miden lo mismo: la fila daily (día cerrado, con
		// el reparto tal cual se guardó) y la serie del día (curva de potencia
		// con la resolución del recorder). Las tarjetas y las barras usan la
		// fila; la curva se pinta aparte y sin cifras para no mezclar las dos.
		if src.DaySeries != nil {
			if s, ok := src.DaySeries(anchor.Format("2006-01-02")); ok {
				v.Day = buildInvHistDay(lang, s.Points, invs, time.Now().Hour()*60+time.Now().Minute(), sameDay(anchor, today), s.Estimated)
				v.DayLines = append(v.DayLines, v.Day.Lines...)
			}
		}
		legend, total, peakDate, peakKwh = invHistTotals(lang, days, invs)
		v.Bars = buildInvHistBars(lang, nav, PeriodDia, today, days, invs)
	} else {
		var series map[string][]solar.DayPoint
		if src.SeriesCache != nil {
			series = src.SeriesCache(days, today)
		}
		v.Bars = buildInvHistBarsOpt(lang, nav, period, today, days, invs, series)
		legend, total, peakDate, peakKwh = invHistTotals(lang, days, invs)
		v.DrillHint = T(lang, "historico.drillDay")
		if period == PeriodAno {
			v.DrillHint = T(lang, "historico.drillMonth")
		}
	}
	v.Legend = legend
	v.TotalKwh = total
	v.TotalText = fmtEnergy(lang, total)
	v.PeakKwh = peakKwh
	if peakKwh > 0 {
		if dt, ok := parseDayDate(peakDate); ok {
			v.PeakDay = fmtDayMonthLong(lang, dt)
		}
		v.PeakText = fmtEnergy(lang, peakKwh)
	}
	// Solo se declara vacío el periodo sin filas daily. Una fila sin reparto
	// por inversor (instalaciones antiguas) deja las barras a cero, pero la
	// tarjeta sigue enseñando la producción total del periodo.
	if len(days) == 0 {
		v.Empty = true
	}
	slices := make([]donutSliceIn, 0, len(legend))
	for _, it := range legend {
		slices = append(slices, donutSliceIn{Label: it.Name, Value: it.Kwh, Color: it.Color})
	}
	if len(slices) > 0 {
		v.Donut = buildDonut(lang, slices, 2)
		v.Donut.CenterSub = T(lang, "invhistorico.produced")
	}
	v.Insight = invHistInsight(lang, legend)
	return v
}

// invHistSeriesCache loads the day series of the visible days (skipping today,
// which is not closed yet) so the stacked bars show the per-inverter split
// even when the daily row has no inverters_kwh column. Past days are cached by
// solar.GetDaySeries (6 h TTL), so a week is cheap and a month is bounded; a
// year only reads the cached rows and stops after a share of the deadline.
func (u *UI) invHistSeriesCache(days []db.DailyRow, today time.Time) map[string][]solar.DayPoint {
	if u.Solar == nil || u.HA == nil {
		return nil
	}
	out := make(map[string][]solar.DayPoint, len(days))
	deadline := time.Now().Add(2 * time.Second)
	for i := len(days) - 1; i >= 0; i-- {
		d := days[i]
		if d.Date == today.Format("2006-01-02") {
			continue
		}
		if time.Now().After(deadline) && !u.Solar.CachedDaySeries(d.Date) {
			break
		}
		if s, err := u.Solar.GetDaySeries(u.HA, d.Date); err == nil && len(s.Points) > 0 {
			out[d.Date] = s.Points
		}
	}
	return out
}
