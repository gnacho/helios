package web

import (
	"math"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/starfederation/datastar-go/datastar"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/solar"
)

// /history page (port of app/src/pages/Historico.tsx plus HistoryChart and
// YearHeatmap). Period and anchor travel as query params (?period=&anchor=):
// every navigation is a full server render, no client state. Hover tooltips,
// the export dropdown (a stub that only fires a toast in React) and the GSAP
// animations are not ported.

const (
	histW       = 767.0 // HistoryChart card is lg:col-span-8
	histH       = 320.0
	histTop     = 12.0
	histSideL   = 34.0
	histSideR   = 34.0 // right axis (autoconsumo %)
	histBottom  = 24.0
	histDayYMin = 7.0 // the day axis never ends below this

	heatCellPx = 12.0
	heatGap    = 3.0
	heatPitch  = heatCellPx + heatGap
	heatLeft   = 22.0
	heatTop    = 18.0
	heatCols   = 53
	heatDays   = 365 // heatmap window: last 365 days ending today
	// Bocadillo de hover: alto del pill y estimación de ancho del texto a 11 px.
	heatTipH     = 18.0
	heatTipPad   = 14.0
	heatTipCharW = 6.1 // ancho medio por carácter latino a 11 px
	heatTipCJKW  = 11.0
)

// histTicksX is the 3-hour X axis using the history box (its own side pads).
func histTicksX() []chartTick {
	var ticks []chartTick
	for _, t := range axisTicksX {
		ticks = append(ticks, chartTick{X: histX(float64(t)), Y: histH - 6, Label: fmtTime(t)})
	}
	return ticks
}

func histX(t float64) float64 {
	return histSideL + t/1440*(histW-histSideL-histSideR)
}

func histY(v, yMax float64) float64 {
	return histTop + (1-v/yMax)*(histH-histTop-histBottom)
}

// ── Day curves (period = dia) ───────────────────────────────────────────

// histDayChartModel is the day-curves chart: production and consumption
// areas on a 0..7 domain that grows with the peak, AHORA line when the day is today.
type histDayChartModel struct {
	Lang        string
	ProdPath    string
	ProdLine    string
	ConsPath    string
	ConsLine    string
	TicksX      []chartTick
	TicksY      []chartTick
	PlotRightX  float64
	PlotBottomY float64
	NowX        float64
	HasNow      bool
	ColorProd   string
	ColorCons   string
	Hover       []hoverCol
}

func buildHistoryDayChart(lang string, points []solar.DayPoint, nowMin int, hasNow bool, pal Palette) histDayChartModel {
	m := histDayChartModel{
		Lang:        lang,
		TicksX:      histTicksX(),
		PlotRightX:  histW - histSideR,
		PlotBottomY: histH - histBottom,
		HasNow:      hasNow,
		NowX:        histX(float64(roundStep(nowMin))),
		ColorProd:   pal.Solar,
		ColorCons:   pal.Consumo,
	}
	peak := histDayYMin
	for _, p := range points {
		peak = math.Max(peak, math.Max(p.Production, p.Consumption))
	}
	tick := math.Ceil(peak / histDayYMin)
	yMax := math.Ceil(peak/tick) * tick
	for v := 0.0; v <= yMax; v += tick {
		m.TicksY = append(m.TicksY, chartTick{X: histSideL - 6, Y: histY(v, yMax) + 4, Label: strconv.Itoa(int(v))})
	}
	var prod, cons []cpoint
	for _, p := range points {
		x := histX(float64(p.T))
		prod = append(prod, cpoint{x, histY(p.Production, yMax)})
		cons = append(cons, cpoint{x, histY(p.Consumption, yMax)})
	}
	baseline := histY(0, yMax)
	m.ProdPath = areaPath(prod, baseline)
	m.ProdLine = monotoneLine(prod)
	m.ConsPath = areaPath(cons, baseline)
	m.ConsLine = monotoneLine(cons)
	m.Hover = dayHoverColumns(points, histX, hoverBox{histSideL, histW - histSideR, histTop, histH - histBottom}, func(p solar.DayPoint) []hoverRow {
		return []hoverRow{
			{Color: pal.Solar, Label: T(lang, "common.production"), Value: fmtKwVal(lang, p.Production) + " kW"},
			{Color: pal.Consumo, Label: T(lang, "common.consumption"), Value: fmtKwVal(lang, p.Consumption) + " kW"},
		}
	})
	return m
}

// ── Bars (period = semana / mes / ano) ──────────────────────────────────

// histBarRow is one bar group: production + consumption bars and the point
// of the dotted autoconsumo line.
type histBarRow struct {
	Label                      string
	XProd, XCons, BarW         float64
	ProdY, ProdH, ConsY, ConsH float64
	AutoX, AutoY               float64
	IsToday                    bool
	ShowLabel                  bool
	Href                       string
}

// histBarsModel is the grouped bars chart (semana/mes: per recorded day;
// ano: aggregated per month with data), autoconsumo line on the right 0..100
// axis and drill-down links on every bar group.
type histBarsModel struct {
	Lang        string
	YMax        int
	Rows        []histBarRow
	TicksYLeft  []chartTick // left axis, kWh
	TicksY      []chartTick // right axis, %
	AutoPath    string
	HasAuto     bool
	PlotRightX  float64
	PlotBottomY float64
	ColorProd   string
	ColorCons   string
	ColorAuto   string
	Hover       []hoverCol
}

func histBarY(v, max float64) float64 {
	return histTop + (1-v/max)*(histH-histTop-histBottom)
}

func histURL(p Period, anchor time.Time) string {
	return histNav("").url(p, anchor)
}

// histNav prefixes the histórico navigation. Empty is an installation looking
// at itself; a hub detail view sets it to /hub/{site}, so clicking a period, a
// bar or a heatmap cell keeps reading that same installation instead of falling
// back to the hub's own (empty) data.
type histNav string

func (n histNav) url(p Period, anchor time.Time) string {
	// #grafico: al cambiar de periodo la página no salta arriba, aterriza en
	// la tarjeta que cambia (el navegador hace scroll al ancla).
	return string(n) + "/history?period=" + string(p) + "&anchor=" + anchor.Format("2006-01-02") + "#grafico"
}

func (n histNav) patch(p Period, a time.Time, cur string) string {
	return "@get('" + string(n) + "/ui/history?period=" + string(p) +
		"&anchor=" + a.Format("2006-01-02") + cur + "')"
}

func (n histNav) heatDay(date string) string {
	return "@get('" + string(n) + "/ui/heat-day?date=" + date + "')"
}

// buildHistoryBars ports the HistoryChart branches for semana/mes/ano.
func buildHistoryBars(lang string, nav histNav, p Period, today time.Time, days []db.DailyRow, pal Palette) histBarsModel {
	m := histBarsModel{
		Lang:        lang,
		PlotRightX:  histW - histSideR,
		PlotBottomY: histH - histBottom,
		ColorProd:   pal.Solar,
		ColorCons:   pal.Consumo,
		ColorAuto:   pal.Bateria,
	}
	for _, v := range []int{0, 50, 100} {
		m.TicksY = append(m.TicksY, chartTick{X: histW - histSideR + 6, Y: histBarY(float64(v), 100) + 4, Label: strconv.Itoa(v) + "%"})
	}
	if len(days) == 0 {
		return m
	}

	type group struct {
		date    time.Time
		label   string
		href    string
		prod    float64
		cons    float64
		autoSum float64 // autoconsumoPct weighted by production
		// autoProd is the production of the days that actually have an
		// autoconsumo figure, which is the only honest denominator: days with
		// no export source used to count as 100 % (#351).
		autoProd float64
	}
	var groups []group
	if p == PeriodAno {
		byMonth := map[time.Time]*group{}
		for _, d := range days {
			dt, ok := parseDayDate(d.Date)
			if !ok {
				continue
			}
			first := time.Date(dt.Year(), dt.Month(), 1, 0, 0, 0, 0, time.Local)
			g := byMonth[first]
			if g == nil {
				g = &group{date: first, label: monthName(lang, dt.Month(), true), href: nav.url(PeriodMes, first)}
				byMonth[first] = g
			}
			g.prod += derefF(d.ProductionKwh)
			g.cons += derefF(d.ConsumptionKwh)
			if pct, ok := dailyAutoconsumo(d); ok {
				g.autoSum += pct * derefF(d.ProductionKwh)
				g.autoProd += derefF(d.ProductionKwh)
			}
		}
		for _, g := range byMonth {
			groups = append(groups, *g)
		}
		sort.Slice(groups, func(i, j int) bool { return groups[i].date.Before(groups[j].date) })
	} else {
		for _, d := range days {
			dt, ok := parseDayDate(d.Date)
			if !ok {
				continue
			}
			prod := derefF(d.ProductionKwh)
			autoPct, autoOK := dailyAutoconsumo(d)
			autoProd := 0.0
			if autoOK {
				autoProd = prod
			}
			groups = append(groups, group{
				date:     dt,
				label:    weekdayNarrow(lang, dt.Weekday()) + " " + strconv.Itoa(dt.Day()),
				href:     nav.url(PeriodDia, dt),
				prod:     prod,
				cons:     derefF(d.ConsumptionKwh),
				autoSum:  autoPct * prod,
				autoProd: autoProd,
			})
		}
	}

	yMaxF := 1.0
	for _, g := range groups {
		if g.prod > yMaxF {
			yMaxF = g.prod
		}
		if g.cons > yMaxF {
			yMaxF = g.cons
		}
	}
	yMax := math.Ceil(yMaxF)
	m.YMax = int(yMax)
	// Recharts-style ~5 ticks: multiples of a round step instead of 1-by-1.
	tickStep := math.Max(1, math.Ceil(yMax/5))
	for v := 0.0; v <= yMax; v += tickStep {
		m.TicksYLeft = append(m.TicksYLeft, chartTick{X: histSideL - 6, Y: histBarY(v, yMax) + 4, Label: strconv.Itoa(int(v))})
	}

	plotW := histW - histSideL - histSideR
	slot := plotW / float64(len(groups))
	barW := (slot*0.82 - 3) / 2
	if barW < 2 {
		barW = 2
	}
	var autoPts []cpoint
	for i, g := range groups {
		x0 := histSideL + float64(i)*slot + (slot-(barW*2+3))/2
		row := histBarRow{
			Label:   g.label,
			XProd:   x0,
			XCons:   x0 + barW + 3,
			BarW:    barW,
			IsToday: sameDay(g.date, today),
			Href:    g.href,
			// Like the React interval: all labels on semana, 1 of 3 on mes.
			ShowLabel: p != PeriodMes || i%3 == 0,
		}
		if h := g.prod / yMax * (histH - histTop - histBottom); h > 0.5 {
			row.ProdH = h
			row.ProdY = m.PlotBottomY - h
		}
		if h := g.cons / yMax * (histH - histTop - histBottom); h > 0.5 {
			row.ConsH = h
			row.ConsY = m.PlotBottomY - h
		}
		auto := 0.0
		if g.autoProd > 0 {
			auto = g.autoSum / g.autoProd
		}
		row.AutoX = x0 + barW + 1.5
		row.AutoY = histBarY(auto, 100)
		// A group with no figure contributes no point: drawing it at 0 % would
		// read as a month that self-consumed nothing.
		if g.autoProd > 0 {
			autoPts = append(autoPts, cpoint{row.AutoX, row.AutoY})
		}
		m.Rows = append(m.Rows, row)
	}
	if len(autoPts) > 1 {
		m.AutoPath = monotoneLine(autoPts)
		m.HasAuto = true
	}
	// Hover: una columna por grupo con producción, consumo y autoconsumo. La
	// banda lleva el enlace del grupo, así el drill-down sigue funcionando.
	var samplesB []hoverSample
	for i, g := range groups {
		if i >= len(m.Rows) {
			break
		}
		auto := 0.0
		if g.autoProd > 0 {
			auto = g.autoSum / g.autoProd
		}
		rowsB := []hoverRow{
			{Color: m.ColorProd, Label: T(lang, "common.production"), Value: fmtEnergy(lang, g.prod) + " kWh"},
			{Color: m.ColorCons, Label: T(lang, "common.consumption"), Value: fmtEnergy(lang, g.cons) + " kWh"},
		}
		if auto > 0 {
			rowsB = append(rowsB, hoverRow{Color: m.ColorAuto, Label: T(lang, "common.autoconsumo"), Value: fmtInt(lang, auto) + " %"})
		}
		samplesB = append(samplesB, hoverSample{X: m.Rows[i].AutoX, W: slot, Title: g.label, Rows: rowsB})
	}
	m.Hover = buildHoverCols(samplesB, hoverBox{histSideL, histW - histSideR, histTop, m.PlotBottomY})
	for i := range m.Hover {
		if i < len(m.Rows) {
			m.Hover[i].Href = m.Rows[i].Href
		}
	}
	return m
}

// ── Year heatmap (YearHeatmap.tsx) ──────────────────────────────────────

type heatCell struct {
	Date string // YYYY-MM-DD, for the day chip
	// Click is the Datastar expression that opens the day popover. It is
	// precomputed because it carries the navigation prefix: inside the hub
	// the popover must ask the installation being shown, not the hub.
	Click   string
	X, Y    float64
	Level   int // 0..4
	IsToday bool
	Href    string
	Aria    string
	// Bocadillo de hover: texto y geometría (banda bajo la rejilla).
	Tip      string
	TipX     float64
	TipW     float64
	TipTextX float64
}

type heatMonthLabel struct {
	X     float64
	Label string
}

type heatRowLabel struct {
	Y     float64
	Label string
}

type heatModel struct {
	Cells   []heatCell
	Months  []heatMonthLabel
	Rows    []heatRowLabel
	Width   float64
	Height  float64
	Color   string
	Metric  heatMetric
	LevelOp [5]float64
	// Banda del bocadillo bajo la rejilla (0 = sin bocadillo).
	TipY     float64
	TipH     float64
	TipTextY float64
}

// buildYearHeatmap ports YearHeatmap.tsx: GitHub-style 53x7 grid of the last
// 365 days. Level = min(4, max(1, ceil(kwh/max*4))), like the TS: zero days
// render at the faintest amber, never empty.
func buildYearHeatmap(lang string, nav histNav, rows []db.DailyRow, today time.Time, pal Palette, metric heatMetric) heatModel {
	m := heatModel{
		Width:   heatLeft + heatCols*heatPitch,
		Height:  heatTop + 7*heatPitch - heatGap + 4 + heatTipH + 2,
		Color:   metric.color(pal),
		Metric:  metric,
		LevelOp: [5]float64{0, 0.28, 0.48, 0.72, 1},
		// Banda de 22 px bajo la rejilla para el bocadillo de hover: ahí no
		// hay celdas, así que nada lo tapa (en SVG pinta antes quien va antes).
		TipH:     heatTipH,
		TipY:     heatTop + 7*heatPitch - heatGap + 4,
		TipTextY: heatTop + 7*heatPitch - heatGap + 4 + heatTipH - 6,
	}
	for _, rl := range []struct {
		row int
		key string
	}{{0, "historico.wdMon"}, {2, "historico.wdWed"}, {4, "historico.wdFri"}} {
		m.Rows = append(m.Rows, heatRowLabel{Y: heatTop + float64(rl.row)*heatPitch + heatCellPx - 2, Label: T(lang, rl.key)})
	}
	from := startOfDay(today).AddDate(0, 0, -(heatDays - 1))
	var days []db.DailyRow
	for _, r := range rows {
		if r.Date >= from.Format("2006-01-02") && r.Date <= today.Format("2006-01-02") {
			days = append(days, r)
		}
	}
	if len(days) == 0 {
		return m
	}

	max := 1.0
	for _, d := range days {
		if v := metric.value(d); v > max {
			max = v
		}
	}
	first, ok := parseDayDate(days[0].Date)
	if !ok {
		return m
	}
	firstMonday := mondayOf(first)
	prevMonth := -1
	for _, d := range days {
		dt, ok := parseDayDate(d.Date)
		if !ok {
			continue
		}
		monday := mondayOf(dt)
		col := int(math.Round(monday.Sub(firstMonday).Hours() / (7 * 24)))
		if col > heatCols-1 {
			col = heatCols - 1
		}
		row := (int(dt.Weekday()) + 6) % 7
		kwh := metric.value(d)
		level := int(math.Ceil(kwh / max * 4))
		if level < 1 {
			level = 1
		}
		if level > 4 {
			level = 4
		}
		tip := fmtDayMonth(lang, dt) + " · " + fmtEnergy(lang, kwh) + " kWh"
		tipW := heatTipPad + heatTipWidth(tip)
		tipX := heatLeft + float64(col)*heatPitch + heatCellPx/2 - tipW/2
		if tipX < 0 {
			tipX = 0
		}
		if maxX := m.Width - tipW; tipX > maxX {
			tipX = maxX
		}
		m.Cells = append(m.Cells, heatCell{
			Date:     d.Date,
			X:        heatLeft + float64(col)*heatPitch,
			Y:        heatTop + float64(row)*heatPitch,
			Level:    level,
			IsToday:  sameDay(dt, today),
			Href:     nav.url(PeriodDia, dt),
			Click:    heatCellClick(nav, d.Date),
			Aria:     T(lang, metric.ariaKey(), map[string]string{"date": fmtDayMonthLong(lang, dt), "kwh": fmtEnergy(lang, kwh)}),
			Tip:      tip,
			TipX:     tipX,
			TipW:     tipW,
			TipTextX: tipX + heatTipPad/2,
		})
		if int(monday.Month()) != prevMonth {
			m.Months = append(m.Months, heatMonthLabel{
				X:     heatLeft + float64(col)*heatPitch,
				Label: monthName(lang, monday.Month(), true),
			})
			prevMonth = int(monday.Month())
		}
	}
	return m
}

// heatTipWidth estimates the label width at 11 px (CJK glyphs are double wide)
// so the pill hugs the text; textLength="spacing" absorbs the small error.
func heatTipWidth(s string) float64 {
	w := 0.0
	for _, r := range s {
		if r > 0x2E80 {
			w += heatTipCJKW
		} else {
			w += heatTipCharW
		}
	}
	return w
}

// mondayOf returns the monday of the week containing t (weeks start monday).
func mondayOf(t time.Time) time.Time {
	m := startOfDay(t)
	return m.AddDate(0, 0, -(int(m.Weekday())+6)%7)
}

// ── Records cards ───────────────────────────────────────────────────────

// recordCard is one of the "récords y curiosidades" cards.
type recordCard struct {
	IconKey string // zap | arrowUpFromLine | leaf | trophy | moon | flame | calendarCheck
	Color   string
	Title   string
	Value   string
	Text    string
}

// buildRecords ports the records useMemo of Historico.tsx.
func buildRecords(lang string, p Period, days []db.DailyRow, dayKpis solar.DayKpis, prices solar.PriceConfig, pal Palette) []recordCard {
	if len(days) == 0 {
		return nil
	}
	var list []recordCard
	if p == PeriodDia {
		list = append(list, recordCard{
			IconKey: "zap", Color: pal.Solar,
			Title: T(lang, "historico.records.peak"),
			Value: fmtKwVal(lang, dayKpis.PeakProductionKw) + " kW",
			Text: T(lang, "historico.records.peakText", map[string]string{
				"time": fmtTime(dayKpis.PeakAt),
				"kwh":  fmtEnergy(lang, dayKpis.ProductionKwh),
			}),
		})
		if dayKpis.GridExportKwh > 0 {
			list = append(list, recordCard{
				IconKey: "arrowUpFromLine", Color: pal.RedVertido,
				Title: T(lang, "historico.records.export"),
				Value: fmtEnergy(lang, dayKpis.GridExportKwh) + " kWh",
				Text:  T(lang, "historico.records.exportText", map[string]string{"price": fmtEuro(lang, prices.PriceExport)}),
			})
		}
		list = append(list, recordCard{
			IconKey: "leaf", Color: pal.Bateria,
			Title: T(lang, "common.autoconsumo"),
			Value: fmtPct(lang, dayKpis.AutoconsumoPct) + " %",
			Text: T(lang, "historico.records.autoText", map[string]string{
				"kwh": fmtEnergy(lang, dayKpis.ProductionKwh-dayKpis.GridExportKwh),
			}),
		})
		if len(list) > 3 {
			list = list[:3]
		}
		return list
	}

	best := days[0]
	for _, d := range days[1:] {
		if derefF(d.ProductionKwh) > derefF(best.ProductionKwh) {
			best = d
		}
	}
	bestTitle := T(lang, "historico.records.bestYear")
	switch p {
	case PeriodSemana:
		bestTitle = T(lang, "historico.records.bestWeek")
	case PeriodMes:
		bestTitle = T(lang, "historico.records.bestMonth")
	}
	if bd, ok := parseDayDate(best.Date); ok {
		list = append(list, recordCard{
			IconKey: "trophy", Color: pal.Solar,
			Title: bestTitle,
			Value: fmtEnergy(lang, derefF(best.ProductionKwh)) + " kWh",
			Text:  fmtWeekdayDateLower(lang, bd),
		})
	}

	var bestNight *db.DailyRow
	bestNightPct := 0.0
	for i := range days {
		if derefF(days[i].ConsumptionKwh) <= 1 {
			continue
		}
		pct, ok := dailyAutoconsumo(days[i])
		if !ok {
			continue
		}
		if bestNight == nil || pct > bestNightPct {
			bestNight, bestNightPct = &days[i], pct
		}
	}
	if bestNight != nil {
		// The displayed figure used to be capped at 97, so a day that really
		// was fully self-sufficient was reported as 97 %. The installation at
		// home has one: 2026-01-01 produced 11,57 kWh and exported 0,0, a
		// measured zero in January, which is 100 %. Capping it did not make
		// the number safer, it made it a number nobody measured (#351).
		pct := bestNightPct
		nd, _ := parseDayDate(bestNight.Date)
		list = append(list, recordCard{
			IconKey: "moon", Color: pal.Fox,
			Title: T(lang, "historico.records.autonomous"),
			Value: fmtPct(lang, pct) + " %",
			Text:  fmtDayMonthLong(lang, nd),
		})
	}

	threshold := 25.0
	if p == PeriodAno {
		threshold = 35
	}
	bestStreak, cur := 0, 0
	for _, d := range days {
		if derefF(d.ProductionKwh) >= threshold {
			cur++
			if cur > bestStreak {
				bestStreak = cur
			}
		} else {
			cur = 0
		}
	}
	if bestStreak > 0 {
		list = append(list, recordCard{
			IconKey: "flame", Color: pal.RedCompra,
			Title: T(lang, "historico.records.streak"),
			Value: TP(lang, "historico.records.streakDays", bestStreak, map[string]string{"count": strconv.Itoa(bestStreak)}),
			Text:  T(lang, "historico.records.streakText", map[string]string{"threshold": fmtInt(lang, threshold)}),
		})
	}

	if p == PeriodAno {
		type monthAcc struct {
			date time.Time
			kwh  float64
		}
		byMonth := map[int]*monthAcc{}
		for _, d := range days {
			dt, ok := parseDayDate(d.Date)
			if !ok {
				continue
			}
			acc := byMonth[int(dt.Month())]
			if acc == nil {
				acc = &monthAcc{date: time.Date(dt.Year(), dt.Month(), 1, 0, 0, 0, 0, time.Local)}
				byMonth[int(dt.Month())] = acc
			}
			acc.kwh += derefF(d.ProductionKwh)
		}
		var bestM *monthAcc
		for _, acc := range byMonth {
			if bestM == nil || acc.kwh > bestM.kwh {
				bestM = acc
			}
		}
		if bestM != nil {
			list = append(list, recordCard{
				IconKey: "calendarCheck", Color: pal.Bateria,
				Title: T(lang, "historico.records.bestMonthTitle"),
				Value: monthName(lang, bestM.date.Month(), false) + " · " + fmtInt(lang, bestM.kwh) + " kWh",
				Text:  T(lang, "historico.records.bestMonthText"),
			})
		}
	}

	if len(list) > 4 {
		list = list[:4]
	}
	return list
}

// ── KPI cards + period selector ─────────────────────────────────────────

// histKpiView is one KPI card of the period (KpiCard.tsx port).
type histKpiView struct {
	IconKey     string // sun | house | leaf | euro
	Color       string
	Label       string
	ValueText   string
	Num         float64 // raw value for the Datastar count-up tween
	Dec         int     // fixed decimals of Num
	Unit        string
	NoData      bool   // true when the period has no source for this metric (#340)
	Coverage    string // "135 de 365 días con lectura" when the period is partial (#360)
	HasProgress bool
	ProgressPct float64
	HasDelta    bool
	DeltaUp     bool
	DeltaGood   bool
	DeltaText   string
	Sub         string
}

// periodTabView is one period of the selector (Día/Semana/Mes/Año).
type periodTabView struct {
	Key, Label, URL string
	Active          bool
	Patch           string // data-on:click expression ("" = plain link)
}

// periodSelectorView is the PeriodSelector.tsx port (links, no client state).
type periodSelectorView struct {
	Lang      string
	Tabs      []periodTabView
	PrevURL   string
	NextURL   string
	TodayURL  string
	Label     string
	CanNext   bool
	IsCurrent bool
	PrevAria  string
	NextAria  string

	// Expresiones data-on:click para el parche SPA del histórico (vacías en
	// otros usos del selector, p.ej. el cargador).
	PatchPrev  string
	PatchNext  string
	PatchToday string
}

func buildPeriodSelector(lang string, nav histNav, period Period, anchor, today time.Time, rev int) periodSelectorView {
	v := periodSelectorView{
		Lang:      lang,
		PrevURL:   nav.url(period, shiftAnchor(period, anchor, -1)),
		NextURL:   nav.url(period, shiftAnchor(period, anchor, 1)),
		TodayURL:  nav.url(period, initialAnchor(period, today)),
		Label:     periodNavLabel(period, anchor, lang),
		CanNext:   canGoNext(period, anchor, today),
		IsCurrent: isCurrentPeriod(period, anchor, today),
		PrevAria:  T(lang, "historico.prevAria"),
		NextAria:  T(lang, "historico.nextAria"),
	}
	// Cada parche lleva la revisión siguiente: al alternar rev-a/rev-b cambia
	// el nombre de la animación y el navegador la reinicia aunque Datastar
	// reutilice los nodos (si no, las barras nuevas salen ya crecidas).
	cur := "&rev=" + strconv.Itoa(rev+1)
	for _, p := range []Period{PeriodDia, PeriodSemana, PeriodMes, PeriodAno} {
		a := initialAnchor(p, today)
		v.Tabs = append(v.Tabs, periodTabView{
			Key:    string(p),
			Label:  T(lang, "historico.periods."+string(p)),
			URL:    nav.url(p, a),
			Active: p == period,
			Patch:  nav.patch(p, a, cur),
		})
	}
	v.PatchPrev = nav.patch(period, shiftAnchor(period, anchor, -1), cur)
	v.PatchNext = nav.patch(period, shiftAnchor(period, anchor, 1), cur)
	v.PatchToday = nav.patch(period, initialAnchor(period, today), cur)
	return v
}

// revClass alternates the two animation-name sets so a Datastar patch restarts
// every chart animation even when the morph reuses the nodes.
func revClass(rev int) string {
	if rev%2 == 0 {
		return "rev-a"
	}
	return "rev-b"
}

// historicoPatchExpr is the Datastar call that swaps the body in place (no page
// reload, so the scroll never jumps); the href stays as the no-JS fallback.
func historicoPatchExpr(p Period, a time.Time, cur string) string {
	return histNav("").patch(p, a, cur)
}

// buildHistKpis ports the 5 KPI cards with their delta chips.
func buildHistKpis(lang string, period Period, totals, prev PeriodTotals, hasPrev bool, prices solar.PriceConfig, pal Palette) []histKpiView {
	// A delta compares two periods, so it needs both of them whole. "20 % vs
	// año anterior" between a year read on 135 days and one read on 1 is a
	// percentage about nothing, and it is the most quotable thing on the card
	// (#360). Partial on either side and there is no chip, which is also why
	// these guards are no longer belt and braces: they decide what is shown.
	prodDelta, consDelta := (*float64)(nil), (*float64)(nil)
	if hasPrev && totals.Covers(totals.DaysProduction) && prev.Covers(prev.DaysProduction) {
		prodDelta = deltaPct(totals.ProductionKwh, prev.ProductionKwh)
	}
	if hasPrev && totals.Covers(totals.DaysConsumption) && prev.Covers(prev.DaysConsumption) {
		consDelta = deltaPct(totals.ConsumptionKwh, prev.ConsumptionKwh)
	}
	vsText := T(lang, "historico.vs."+string(period))

	k := func(icon string) histKpiView { return histKpiView{IconKey: icon} }
	kpis := []histKpiView{
		k("sun"), k("house"), k("leaf"), k("euro"), k("leaf"),
	}
	kpis[0].Color, kpis[1].Color, kpis[2].Color = pal.Solar, pal.Consumo, pal.Bateria
	kpis[3].Color, kpis[4].Color = pal.Bateria, pal.Bateria
	kpis[0].Label, kpis[1].Label = T(lang, "common.production"), T(lang, "common.consumption")
	kpis[2].Label, kpis[3].Label, kpis[4].Label = T(lang, "common.autoconsumo"), T(lang, "historico.savings"), T(lang, "historico.co2")
	decimals := func(v float64) string {
		if v >= 100 {
			return fmtInt(lang, v)
		}
		return fmtEnergy(lang, v)
	}
	kpis[0].ValueText, kpis[0].Unit = decimals(totals.ProductionKwh), "kWh"
	kpis[1].ValueText, kpis[1].Unit = decimals(totals.ConsumptionKwh), "kWh"
	kpis[0].NoData = !totals.HasProduction()
	kpis[1].NoData = !totals.HasConsumption()
	kpis[2].ValueText, kpis[2].Unit = fmtInt(lang, totals.AutoconsumoPct), "%"
	kpis[2].HasProgress, kpis[2].ProgressPct = true, clampPct(totals.AutoconsumoPct)
	kpis[3].ValueText, kpis[3].Unit = formatNumber(lang, totals.AhorroEur, 2), "€"
	// A derived card needs all of its own inputs. Autoconsumo is production
	// over export, and savings are consumption against import plus whatever
	// was exported, so either one can be unknown while consumption is known
	// and vice versa.
	kpis[2].NoData = !totals.HasAutoconsumo()
	kpis[3].NoData = !totals.HasAhorro()
	if kpis[2].NoData {
		// A progress bar drawn at 0 % is a claim of its own.
		kpis[2].HasProgress, kpis[2].ProgressPct = false, 0
	}
	// Raw values for the count-up tween (decimals must match the formatter).
	decOf := func(v float64) int {
		if v >= 100 {
			return 0
		}
		return 1
	}
	kpis[0].Num, kpis[0].Dec = totals.ProductionKwh, decOf(totals.ProductionKwh)
	kpis[1].Num, kpis[1].Dec = totals.ConsumptionKwh, decOf(totals.ConsumptionKwh)
	kpis[2].Num, kpis[2].Dec = totals.AutoconsumoPct, 0
	kpis[3].Num, kpis[3].Dec = totals.AhorroEur, 2
	if !kpis[3].NoData {
		// The price breakdown explains how the euros were worked out, so under
		// a dash it would be explaining a calculation nobody made.
		kpis[3].Sub = T(lang, "historico.savingsDetail", map[string]string{
			"importPrice": fmtEuro(lang, prices.PriceImport),
			"exportPrice": fmtEuro(lang, prices.PriceExport),
		})
	}
	kpis[4].ValueText, kpis[4].Unit = fmtInt(lang, totals.Co2Kg), "kg"
	kpis[4].Num, kpis[4].Dec = totals.Co2Kg, 0
	// CO2 is production times a factor, so it knows exactly as much as
	// production does. It was the one derived card that never asked, and a
	// period with no production printed "0 kg evitados" and "0 árboles" as if
	// that had been measured.
	kpis[4].NoData = !totals.HasProduction()
	if !kpis[4].NoData {
		kpis[4].Sub = TP(lang, "historico.trees", treesOf(totals.Co2Kg), map[string]string{"count": strconv.Itoa(treesOf(totals.Co2Kg))})
	}

	// A sum over part of a period is a true figure about part of a period, and
	// saying which part costs one line. The dashed cards carry it too, because
	// it is the reason for the dash: "1 de 352 días con lectura" explains far
	// more than a bare guion. A single day needs none of this, there the dash
	// already means what it says.
	covered := func(days int) string {
		if totals.DayCount <= 1 || days == totals.DayCount {
			return ""
		}
		return T(lang, "historico.coverage", map[string]string{
			"days":  strconv.Itoa(days),
			"total": strconv.Itoa(totals.DayCount),
		})
	}
	kpis[0].Coverage = covered(totals.DaysProduction)
	kpis[1].Coverage = covered(totals.DaysConsumption)
	kpis[2].Coverage = covered(totals.DaysAutoconsumo)
	kpis[3].Coverage = covered(totals.DaysAhorro)
	kpis[4].Coverage = covered(totals.DaysProduction)

	if prodDelta != nil {
		kpis[0].HasDelta = true
		kpis[0].DeltaUp = *prodDelta >= 0
		kpis[0].DeltaGood = *prodDelta >= 0
		kpis[0].DeltaText = fmtPct(lang, math.Abs(*prodDelta)) + " % " + vsText
	}
	if consDelta != nil {
		kpis[1].HasDelta = true
		kpis[1].DeltaUp = *consDelta >= 0
		kpis[1].DeltaGood = *consDelta < 0
		kpis[1].DeltaText = fmtPct(lang, math.Abs(*consDelta)) + " % " + vsText
	}
	return kpis
}

func treesOf(co2 float64) int {
	if co2 <= 0 {
		return 0
	}
	n := int(math.Round(co2 / 21))
	if n < 1 {
		n = 1
	}
	return n
}

// ── Page view + handler ─────────────────────────────────────────────────

type historicoView struct {
	pageProps
	Palette Palette

	Period     Period
	ChartTitle string
	IsDay      bool
	Empty      bool
	// EmptyDetail is the sentence under the empty state, resolved from the
	// reason the period is empty rather than a single fixed string (#339).
	EmptyDetail string

	Selector periodSelectorView
	Rev      string // revisión (periodo+ancla): fuerza recrear el DOM parcheado
	RevClass string // rev-a / rev-b: reinicia las animaciones al parchear
	RevNum   int    // contador de parches (se pasa al siguiente en los enlaces)
	Kpis     []histKpiView

	Day    histDayChartModel
	Bars   histBarsModel
	IsBars bool // non-day period

	Donut donutModel
	// HasDonut is false when the period has no consumption to break down.
	HasDonut bool
	Heat     heatModel
	HasHeat  bool

	Records     []recordCard
	Estimated   bool
	DrillHint   string
	BackToToday string
}

func (u *UI) handleHistorico(w http.ResponseWriter, r *http.Request) {
	v := u.buildHistoricoView(r)
	_ = HistoricoPage(v).Render(r.Context(), w)
}

// handleHistoricoPatch answers the Datastar period navigation: it swaps
// #hist-body in place so the page scroll never moves, with a horizontal slide
// towards the direction of the new period.
//
// Mode outer (morph) keeps the nodes, so the scroll anchoring does not jump
// when the year view adds its heatmap. The chart animations still restart
// because every patch flips the rev-a/rev-b class (see revClass).
func (u *UI) handleHistoricoPatch(w http.ResponseWriter, r *http.Request) {
	v := u.buildHistoricoView(r)
	gen := datastar.NewSSE(w, r)
	_ = gen.PatchElementTempl(historicoBody(v), datastar.WithSelectorID("hist-body"), datastar.WithModeOuter())
}

// histSource is where the histórico page reads from. An installation fills it
// from its own database and Home Assistant; the hub fills it from a remote
// installation over its API. The page itself never knows the difference, which
// is what stops the two from drifting apart.
//
// Prices belong here on purpose: the euros and the CO2 of an installation must
// be computed with that installation's tariffs, not with the hub's.
type histSource struct {
	Hist   []db.DailyRow
	Prices solar.PriceConfig
	// Kpis returns the consolidated figures of a day, false when they are
	// not available (no Home Assistant, or a site that refuses the read).
	Kpis func(date string) (solar.DayKpis, bool)
	// Series returns the 5-minute curve of a day, false when unavailable.
	Series func(date string) (solar.DaySeries, bool)
}

// histQuery is the part of the request that chooses what to show.
type histQuery struct {
	Period     Period
	Anchor     time.Time
	RevNum     int
	HeatMetric string
}

// histQueryFrom reads the period navigation out of the query string, falling
// back to the current week when anything is missing or malformed.
func histQueryFrom(r *http.Request, today time.Time) histQuery {
	q := histQuery{Period: PeriodSemana, HeatMetric: heatMetricOf(r)}
	if ps, ok := periodOf(r.URL.Query().Get("period")); ok {
		q.Period = ps
	}
	q.RevNum, _ = strconv.Atoi(r.URL.Query().Get("rev"))
	q.Anchor = initialAnchor(q.Period, today)
	if a, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("anchor"), time.Local); err == nil {
		q.Anchor = startOfDay(a)
	}
	return q
}

// localHistSource reads the histórico from this installation.
func (u *UI) localHistSource() histSource {
	src := u.localDaySource()
	if u.DB != nil {
		src.Hist = u.dailyHistory()
	}
	return src
}

// localDaySource is the same source without the daily history, for the callers
// that only need one day: reading years of rows for a hover chip would be a
// waste of a query.
func (u *UI) localDaySource() histSource {
	src := histSource{Prices: u.Prices()}
	src.Kpis = func(date string) (solar.DayKpis, bool) {
		if u.Solar == nil || u.HA == nil {
			return solar.DayKpis{}, false
		}
		k, err := u.Solar.GetKpis(u.HA, date, u.Prices())
		if err != nil {
			return solar.DayKpis{}, false
		}
		return k, true
	}
	src.Series = func(date string) (solar.DaySeries, bool) {
		if u.Solar == nil || u.HA == nil {
			return solar.DaySeries{}, false
		}
		s, err := u.Solar.GetDaySeries(u.HA, date)
		if err != nil {
			return solar.DaySeries{}, false
		}
		return s, true
	}
	return src
}

// buildHistoricoView gathers everything the histórico page needs.
func (u *UI) buildHistoricoView(r *http.Request) historicoView {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	p := u.baseProps(r, userID, "/history", "")
	p.Title = T(lang, "nav.historico")

	return buildHistorico(lang, p, newPalette(), histQueryFrom(r, startOfDay(time.Now())), u.localHistSource())
}

// emptyDetail explains why a period has nothing in it. The sentence used to be
// a single translation string with "marzo de 2023" written inside it, so every
// installation was told it started recording on one particular roof's date, and
// a period in the past was told there are no records for future dates (#339).
//
// There are three different reasons and they deserve three different answers:
// the period is older than the first record, the period has not happened yet,
// or the period sits inside the recorded range and is simply a gap.
func emptyDetail(lang string, period Period, anchor, today time.Time, hist []db.DailyRow) string {
	start, end := periodWindow(period, anchor)

	if start.After(today) {
		return T(lang, "historico.emptyDetailFuture")
	}

	first := ""
	for _, r := range hist {
		if first == "" || r.Date < first {
			first = r.Date
		}
	}
	if first == "" {
		return T(lang, "historico.emptyDetailNoData")
	}
	if end.Format("2006-01-02") < first {
		if d, err := time.ParseInLocation("2006-01-02", first, time.Local); err == nil {
			return T(lang, "historico.emptyDetailBefore", map[string]string{"date": fmtFullDate(lang, d)})
		}
	}
	return T(lang, "historico.emptyDetailGap")
}

// buildHistorico assembles the histórico page from a query and a source.
func buildHistorico(lang string, p pageProps, pal Palette, hq histQuery, src histSource) historicoView {
	// The prefix of every link on the page comes from the frame itself: an
	// installation has none, a hub detail view carries /hub/{site}.
	nav := histNav(p.SiteBase)
	today := startOfDay(time.Now())
	period, anchor, revNum := hq.Period, hq.Anchor, hq.RevNum

	v := historicoView{
		pageProps:   p,
		Palette:     pal,
		Period:      period,
		IsDay:       period == PeriodDia,
		Selector:    buildPeriodSelector(lang, nav, period, anchor, today, revNum),
		BackToToday: nav.url(period, initialAnchor(period, today)),
		Rev:         string(period) + "-" + anchor.Format("2006-01-02"),
		RevNum:      revNum,
		RevClass:    revClass(revNum),
	}

	hist := src.Hist
	days := rowsInWindow(period, anchor, hist)
	v.Empty = len(days) == 0
	if v.Empty {
		v.EmptyDetail = emptyDetail(lang, period, anchor, today, hist)
		return v
	}

	// KPIs del día: hoy para el donut de periodos largos y los récords del día.
	dayKpis := solar.DayKpis{}
	hasDayKpis := false
	if k, ok := src.kpis(solar.TodayStr()); ok {
		dayKpis = k
		hasDayKpis = true
	}

	// Totales del periodo visible.
	var totals PeriodTotals
	seriesEst := false
	if period == PeriodDia {
		if k, ok := src.kpis(anchor.Format("2006-01-02")); ok {
			totals = dayTotalsFromSolar(k, src.Prices).withDayCoverage(days)
			dayKpis = k
			hasDayKpis = true
		}
		if s, ok := src.series(anchor.Format("2006-01-02")); ok {
			seriesEst = s.Estimated
		}
	} else {
		totals = totalsFor(days, src.Prices)
	}

	// Delta vs el periodo anterior.
	prevTotals := PeriodTotals{}
	hasPrev := false
	prevDays := rowsInWindow(period, shiftAnchor(period, anchor, -1), hist)
	if len(prevDays) > 0 {
		prevTotals = totalsFor(prevDays, src.Prices)
		hasPrev = true
	}

	v.ChartTitle = T(lang, "historico.chartTitle", map[string]string{"period": chartPeriodText(period, anchor, today, lang)})
	v.Kpis = buildHistKpis(lang, period, totals, prevTotals, hasPrev, src.Prices, pal)

	// Gráfica principal.
	nowMin := time.Now().Hour()*60 + time.Now().Minute()
	if period == PeriodDia {
		var points []solar.DayPoint
		if s, ok := src.series(anchor.Format("2006-01-02")); ok {
			points = s.Points
			seriesEst = s.Estimated
		}
		v.Day = buildHistoryDayChart(lang, points, nowMin, sameDay(anchor, today), pal)
	} else {
		v.IsBars = true
		v.Bars = buildHistoryBars(lang, nav, period, today, days, pal)
		v.DrillHint = T(lang, "historico.drillDay")
		if period == PeriodAno {
			v.DrillHint = T(lang, "historico.drillMonth")
		}
	}
	v.Estimated = seriesEst

	// Donut: origen de la energía consumida. The card used to render whatever
	// was in v.Donut, so a period with no consumption source painted an empty
	// ring reading 0,0 kWh: a breakdown of nothing, presented as a breakdown
	// (#351). The heatmap popup already had HasData for the same reason.
	if totals.ConsumptionKwh > 0 && totals.HasConsumption() {
		v.HasDonut = true
		split := histSourceSplit(period, totals, dayKpis, hasDayKpis)
		v.Donut = buildDonut(lang, []donutSliceIn{
			{Label: T(lang, "historico.solarDirect"), Value: split.Solar, Color: pal.Solar},
			{Label: T(lang, "common.battery"), Value: split.Bateria, Color: pal.Bateria},
			{Label: T(lang, "common.grid"), Value: split.Red, Color: pal.RedCompra},
		}, 2)
		v.Donut.CenterSub = T(lang, "historico.consumed")
	}

	// Heatmap anual (solo periodo Año).
	if period == PeriodAno {
		v.Heat = buildYearHeatmap(lang, nav, hist, today, pal, parseHeatMetric(hq.HeatMetric))
		v.HasHeat = true
	}

	v.Records = buildRecords(lang, period, days, dayKpis, src.Prices, pal)
	return v
}

// kpis and series tolerate a source that did not provide a reader, so a caller
// only fills in what it can actually serve.
func (s histSource) kpis(date string) (solar.DayKpis, bool) {
	if s.Kpis == nil {
		return solar.DayKpis{}, false
	}
	return s.Kpis(date)
}

func (s histSource) series(date string) (solar.DaySeries, bool) {
	if s.Series == nil {
		return solar.DaySeries{}, false
	}
	return s.Series(date)
}

// chartPeriodText is the {{period}} of historico.chartTitle.
func chartPeriodText(period Period, anchor, today time.Time, lang string) string {
	switch period {
	case PeriodDia:
		if sameDay(anchor, today) {
			return T(lang, "historico.todayLower")
		}
		return periodNavLabel(PeriodDia, anchor, lang)
	case PeriodSemana:
		if isCurrentPeriod(PeriodSemana, anchor, today) {
			return T(lang, "historico.thisWeek")
		}
		return periodNavLabel(PeriodSemana, anchor, lang)
	case PeriodMes:
		return monthName(lang, anchor.Month(), false)
	case PeriodAno:
		return strconv.Itoa(anchor.Year())
	}
	return ""
}

// dayTotalsFromSolar mirrors totalsFromDayKpis() in Historico.tsx.
// withDayCoverage fills in which of the day's columns actually had a reading.
// DayKpis are plain float64 with no way to say "unknown", so the stored row is
// the only thing that knows, and without it the day page dashed out every card
// it could have shown: #347 and #352 taught the cards to ask whether the data
// existed, and this path never answered. Reusing totalsFor for the counting
// keeps one definition of "this day has a consumption reading".
func (t PeriodTotals) withDayCoverage(rows []db.DailyRow) PeriodTotals {
	if len(rows) != 1 {
		return t
	}
	cov := totalsFor(rows, solar.PriceConfig{})
	t.DaysProduction, t.DaysConsumption = cov.DaysProduction, cov.DaysConsumption
	t.DaysGridImport, t.DaysGridExport = cov.DaysGridImport, cov.DaysGridExport
	t.DaysAutoconsumo, t.DaysAhorro = cov.DaysAutoconsumo, cov.DaysAhorro
	t.AutoconsumoProdKwh = cov.AutoconsumoProdKwh
	return t
}

func dayTotalsFromSolar(k solar.DayKpis, prices solar.PriceConfig) PeriodTotals {
	saved := k.ConsumptionKwh - k.GridImportKwh
	if saved < 0 {
		saved = 0
	}
	return PeriodTotals{
		ProductionKwh:  k.ProductionKwh,
		ConsumptionKwh: k.ConsumptionKwh,
		GridImportKwh:  k.GridImportKwh,
		GridExportKwh:  k.GridExportKwh,
		AutoconsumoPct: k.AutoconsumoPct,
		AhorroEur:      saved*prices.PriceImport + k.GridExportKwh*prices.PriceExport,
		Co2Kg:          k.ProductionKwh * prices.Co2PerKwh,
		DayCount:       1,
	}
}

// histSourceSplit mirrors the donut split useMemo: the day uses the exact day
// KPIs; longer periods estimate the battery share with today's ratio.
func histSourceSplit(p Period, totals PeriodTotals, dayKpis solar.DayKpis, hasDayKpis bool) sourceSplit {
	if p == PeriodDia {
		red := totals.GridImportKwh
		bateria := math.Min(dayKpis.BatteryDischargedKwh, math.Max(0, totals.ConsumptionKwh-red))
		return sourceSplit{Solar: math.Max(0, totals.ConsumptionKwh-red-bateria), Bateria: bateria, Red: red}
	}
	red := totals.GridImportKwh
	nonRed := math.Max(0, totals.ConsumptionKwh-red)
	base := dayKpis.ConsumptionKwh - dayKpis.GridImportKwh
	if base < 0.001 {
		base = 0.001
	}
	batteryRatio := 0.0
	if hasDayKpis {
		batteryRatio = dayKpis.BatteryDischargedKwh / base
	}
	if batteryRatio > 0.5 {
		batteryRatio = 0.5
	}
	bateria := nonRed * batteryRatio
	return sourceSplit{Solar: nonRed - bateria, Bateria: bateria, Red: red}
}

// heatMetric is the series the yearly heatmap paints.
type heatMetric string

const (
	heatProd heatMetric = "prod"
	heatCons heatMetric = "cons"
	heatAuto heatMetric = "auto"
)

// heatMetricOf returns the metric requested with ?hm= or remembered in the
// device cookie, so the filter survives a period change.
func heatMetricOf(r *http.Request) string {
	if raw := r.URL.Query().Get("hm"); raw != "" {
		return raw
	}
	if c, err := r.Cookie(heatMetricCookie); err == nil {
		return c.Value
	}
	return string(heatProd)
}

func parseHeatMetric(raw string) heatMetric {
	switch heatMetric(raw) {
	case heatCons:
		return heatCons
	case heatAuto:
		return heatAuto
	}
	return heatProd
}

// value is the day's kWh for the metric.
func (m heatMetric) value(d db.DailyRow) float64 {
	switch m {
	case heatCons:
		return derefF(d.ConsumptionKwh)
	case heatAuto:
		return math.Max(0, derefF(d.ProductionKwh)-derefF(d.GridExportKwh))
	}
	return derefF(d.ProductionKwh)
}

func (m heatMetric) color(pal Palette) string {
	switch m {
	case heatCons:
		return pal.Consumo
	case heatAuto:
		return pal.Autoconsumo
	}
	return pal.Solar
}

func (m heatMetric) titleKey() string {
	switch m {
	case heatCons:
		return "historico.heatmapTitleCons"
	case heatAuto:
		return "historico.heatmapTitleAuto"
	}
	return "historico.heatmapTitle"
}

func (m heatMetric) labelKey() string {
	switch m {
	case heatCons:
		return "historico.metricCons"
	case heatAuto:
		return "historico.metricAuto"
	}
	return "historico.metricProd"
}

func (m heatMetric) ariaKey() string {
	switch m {
	case heatCons:
		return "historico.cellAriaCons"
	case heatAuto:
		return "historico.cellAriaAuto"
	}
	return "historico.cellAria"
}

// heatCellClick places the day popover over the card and loads its content.
// The chip never leaves the card: left is clamped to the card width and top to
// the card bottom, so the panel is always fully visible.
func heatCellClick(nav histNav, date string) string {
	return "var r = evt.currentTarget.getBoundingClientRect();" +
		" var s = evt.currentTarget.closest('section').getBoundingClientRect();" +
		" var w = 236; var h = 184;" +
		// Keyboard activation (Enter/space) has detail 0: keep it going straight
		// to the day, the chip's "go" target, instead of opening a popover the
		// keyboard cannot reach.
		" if (evt.detail === 0) { location.href = evt.currentTarget.getAttribute('href'); return; }" +
		" $heatX = Math.round(Math.max(6, Math.min(r.left - s.left + r.width/2 - w/2, s.width - w - 6)));" +
		" $heatY = Math.round(Math.max(6, Math.min(r.bottom - s.top + 8, s.height - h - 6)));" +
		" $heatOpen = true;" +
		" " + nav.heatDay(date)
}

// heatPopView is the day chip content (split + link to the day).
type heatPopView struct {
	Lang    string
	Date    string
	HasData bool
	NoData  string
	Donut   donutModel
	GoLabel string
	GoHref  string
	Close   string
}

// buildHeatPop resolves the day split the same way the day view does, so the
// chip and the day page always agree.
func buildHeatPop(lang string, nav histNav, pal Palette, dt time.Time, src histSource) heatPopView {
	v := heatPopView{
		Lang:    lang,
		Date:    fmtDayMonthLong(lang, dt),
		NoData:  T(lang, "historico.cellNoData"),
		GoLabel: T(lang, "historico.goToDay"),
		GoHref:  nav.url(PeriodDia, dt),
		Close:   T(lang, "common.close"),
	}
	k, ok := src.kpis(dt.Format("2006-01-02"))
	if !ok {
		return v
	}
	totals := dayTotalsFromSolar(k, src.Prices)
	if totals.ConsumptionKwh <= 0 {
		return v
	}
	split := histSourceSplit(PeriodDia, totals, k, true)
	v.Donut = buildDonut(lang, []donutSliceIn{
		{Label: T(lang, "historico.solarDirect"), Value: split.Solar, Color: pal.Solar},
		{Label: T(lang, "common.battery"), Value: split.Bateria, Color: pal.Bateria},
		{Label: T(lang, "common.grid"), Value: split.Red, Color: pal.RedCompra},
	}, 2)
	v.HasData = true
	return v
}

// handleHeatMetric repaints the yearly heatmap with another series and remembers
// the choice in a cookie (the period tabs rebuild their own URL).
func (u *UI) handleHeatMetric(w http.ResponseWriter, r *http.Request) {
	metric := parseHeatMetric(r.URL.Query().Get("metric"))
	http.SetCookie(w, &http.Cookie{
		Name: heatMetricCookie, Value: string(metric), Path: "/",
		MaxAge: 365 * 24 * 3600, SameSite: http.SameSiteLaxMode,
	})
	q := r.URL.Query()
	q.Set("hm", string(metric))
	q.Set("period", string(PeriodAno))
	r2 := r.Clone(r.Context())
	r2.URL.RawQuery = q.Encode()
	v := u.buildHistoricoView(r2)
	gen := datastar.NewSSE(w, r)
	_ = gen.PatchElementTempl(historicoHeatCard(v), datastar.WithSelectorID("heat-slot"), datastar.WithModeInner())
}

// handleHeatDay fills the day chip.
func (u *UI) handleHeatDay(w http.ResponseWriter, r *http.Request) {
	dt, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("date"), time.Local)
	if err != nil {
		http.Error(w, "bad date", http.StatusBadRequest)
		return
	}
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	pop := buildHeatPop(lang, histNav(""), newPalette(), startOfDay(dt), u.localDaySource())
	gen := datastar.NewSSE(w, r)
	_ = gen.PatchElementTempl(heatPopContent(pop), datastar.WithSelectorID("heat-pop"), datastar.WithModeInner())
}
