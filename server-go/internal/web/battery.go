package web

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"time"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/solar"
)

// /battery page (port of app/src/pages/Bateria.tsx plus SocHeroGauge,
// SocDayChart, BatteryPowerChart and the energy-source donut of
// EnergySourceDonut.tsx). Static server render; the GSAP sweep of the gauge
// and the hover tooltips are not ported.

// ── SOC hero gauge (SocHeroGauge.tsx) ───────────────────────────────────

// Gauge geometry from SocHeroGauge.tsx: 240 deg arc with the gap at the
// bottom, from 150 deg to 390 deg in donutPolar terms.
const (
	gaugeCX, gaugeCY  = 130.0, 132.0
	gaugeR            = 100.0
	gaugeStart        = 150.0
	gaugeSweep        = 240.0
	defaultBatteryKwh = 5.0 // fallback when the topology has no battery capacity
)

type socGaugeModel struct {
	Lang string
	Soc  float64
	// HasSoc is false when there is no reading, so the dial hides the percent
	// sign along with the number instead of showing a bare dash followed by %.
	HasSoc     bool
	Color      string
	TrackPath  string
	ValuePath  string
	TickX1     float64
	TickY1     float64
	TickX2     float64
	TickY2     float64
	LabelX     float64
	LabelY     float64
	ReserveLbl string
	SocText    string
	KwhText    string
	Aria       string
	BuyColor   string
}

// gaugeArcPath is the arcPath helper of SocHeroGauge.tsx.
func gaugeArcPath(startDeg, endDeg float64) string {
	x0, y0 := donutPolar(gaugeCX, gaugeCY, gaugeR, startDeg)
	x1, y1 := donutPolar(gaugeCX, gaugeCY, gaugeR, endDeg)
	large := 0
	if endDeg-startDeg > 180 {
		large = 1
	}
	return fmt.Sprintf("M %.2f %.2f A %.2f %.2f 0 %d 1 %.2f %.2f", x0, y0, gaugeR, gaugeR, large, x1, y1)
}

// buildSocGauge draws the charge gauge. soc is nil when there is no reading,
// which is not the same as a reading of zero: an empty battery and an
// unreachable one looked identical, a grey needle at 0 % under the text "0,0 de
// 10,0 kWh", which is a statement that the battery is flat (#346). The state of
// charge is an instantaneous value, so with Home Assistant down the honest
// answer is that we do not know it, not that it is empty.
func buildSocGauge(lang string, soc *float64, batKwh float64, pal Palette) socGaugeModel {
	if batKwh <= 0 {
		batKwh = defaultBatteryKwh
	}
	if soc == nil {
		return socGaugeModel{
			Lang:      lang,
			TrackPath: gaugeArcPath(gaugeStart, gaugeStart+gaugeSweep),
			BuyColor:  pal.RedCompra,
			Color:     socGaugeColor(0, pal),
			SocText:   noValue,
			// The capacity is configuration, not a reading, so it stays: what
			// is unknown is how much of it is charged.
			KwhText:    T(lang, "bateria.ofTotalKwhNoData", map[string]string{"total": fmtEnergy(lang, batKwh)}),
			Aria:       T(lang, "bateria.gaugeAriaNoData"),
			ReserveLbl: T(lang, "bateria.reservePct", map[string]string{"pct": fmtInt(lang, BatteryReservePct)}),
		}
	}
	clamped := clampPct(*soc)
	m := socGaugeModel{
		Lang:      lang,
		Soc:       clamped,
		HasSoc:    true,
		Color:     socGaugeColor(clamped, pal),
		TrackPath: gaugeArcPath(gaugeStart, gaugeStart+gaugeSweep),
		BuyColor:  pal.RedCompra,
		SocText:   fmtInt(lang, clamped),
		KwhText: T(lang, "bateria.ofTotalKwh", map[string]string{
			"kwh":   fmtEnergy(lang, clamped/100*batKwh),
			"total": fmtEnergy(lang, batKwh),
		}),
		Aria:       T(lang, "bateria.gaugeAria", map[string]string{"pct": fmtInt(lang, clamped)}),
		ReserveLbl: T(lang, "bateria.reservePct", map[string]string{"pct": fmtInt(lang, BatteryReservePct)}),
	}
	if clamped > 0 {
		m.ValuePath = gaugeArcPath(gaugeStart, gaugeStart+gaugeSweep*clamped/100)
	}
	resAngle := gaugeStart + gaugeSweep*BatteryReservePct/100
	m.TickX1, m.TickY1 = donutPolar(gaugeCX, gaugeCY, gaugeR-13, resAngle)
	m.TickX2, m.TickY2 = donutPolar(gaugeCX, gaugeCY, gaugeR+9, resAngle)
	m.LabelX, m.LabelY = donutPolar(gaugeCX, gaugeCY, gaugeR-30, resAngle)
	return m
}

// ── SOC day curve (SocDayChart.tsx) ─────────────────────────────────────

type socEventDot struct {
	X, Y  float64
	Label string
	Past  bool
}

type socDayChartModel struct {
	W, H        float64 // viewBox
	Lang        string
	PastPath    string
	PastLine    string
	FuturePath  string
	Events      []socEventDot
	TicksX      []chartTick
	TicksY      []chartTick
	ReserveY    float64
	ReserveLbl  string
	NowX        float64
	PlotRightX  float64
	PlotBottomY float64
	ColorBat    string
	ColorBuy    string
	Hover       []hoverCol
}

// buildSocDayChart ports the SOC curve: fixed 0..100 domain with 20-steps,
// reserve zone below 20 %, dashed projection after "now" and the three event
// annotations (charge start, full, discharge start).
func buildSocDayChart(lang string, points []solar.DayPoint, nowMin int, pal Palette) socDayChartModel {
	g := geomBatSoc
	m := socDayChartModel{
		W:           g.W,
		H:           g.H,
		Lang:        lang,
		ColorBat:    pal.Bateria,
		ColorBuy:    pal.RedCompra,
		ReserveLbl:  T(lang, "bateria.reserve"),
		NowX:        g.x(float64(roundStep(nowMin))),
		TicksX:      dayTicksX(g),
		PlotRightX:  g.rightX(),
		PlotBottomY: g.bottomY(),
	}
	for _, v := range []int{0, 20, 40, 60, 80, 100} {
		m.TicksY = append(m.TicksY, chartTick{X: plotLeft - 6, Y: g.y(float64(v), 100) + 4, Label: fmt.Sprintf("%d", v)})
	}
	m.ReserveY = g.y(BatteryReservePct, 100)
	m.Hover = dayHoverColumns(points, g.x,
		hoverBox{Left: plotLeft, Right: g.rightX(), Top: plotTop, Bottom: g.bottomY()},
		func(p solar.DayPoint) []hoverRow {
			return []hoverRow{{Color: pal.Bateria, Label: T(lang, "bateria.socRow"), Value: fmtInt(lang, p.Soc) + " %"}}
		})

	nowIdx := roundStep(nowMin) / stepMin
	if nowIdx > len(points) {
		nowIdx = len(points)
	}
	past := make([]cpoint, 0, len(points))
	future := make([]cpoint, 0, len(points))
	for i, p := range points {
		x := g.x(float64(p.T))
		y := g.y(p.Soc, 100)
		if i <= nowIdx {
			past = append(past, cpoint{x, y})
		}
		if i >= nowIdx {
			future = append(future, cpoint{x, y})
		}
	}
	baseline := g.y(0, 100)
	m.PastPath = areaPath(past, baseline)
	m.PastLine = monotoneLine(past)
	m.FuturePath = monotonePath(future)

	addEvent := func(p solar.DayPoint, key string) {
		m.Events = append(m.Events, socEventDot{
			X:     g.x(float64(p.T)),
			Y:     g.y(p.Soc, 100),
			Label: T(lang, key, map[string]string{"time": p.Label}),
			Past:  p.T <= nowMin,
		})
	}
	for _, p := range points {
		if p.BatteryPower > 0.05 {
			addEvent(p, "bateria.chargeStart")
			break
		}
	}
	for _, p := range points {
		if p.Soc >= 99.5 {
			addEvent(p, "bateria.socFull")
			break
		}
	}
	for _, p := range points {
		if p.BatteryPower < -0.05 {
			addEvent(p, "bateria.dischargeStart")
			break
		}
	}
	return m
}

// ── Hourly energy flow (Home Assistant Energy style) ────────────────────

var batFlowGeom = chartGeom{570, 300} // card is lg:col-span-6

type batFlowBar struct {
	X, Y, W, H    float64
	Color         string
	RoundedTop    bool
	RoundedBottom bool
}

type batFlowLegend struct {
	Label string
	Color string
}

type batFlowChartModel struct {
	// Base is the navigation prefix of the fragment, as in DayChartModel.
	Base       string
	Lang       string
	Aria       string
	EmptyText  string
	HasData    bool
	W, H       float64
	PlotRightX float64
	ZeroY      float64
	Bars       []batFlowBar
	TicksX     []chartTick
	TicksY     []chartTick
	Legend     []batFlowLegend
	TotalText  string
	Hover      []hoverCol
	DayISO     string
	DayLabel   string
	PrevDay    string
	NextDay    string
	IsToday    bool
	CanPrev    bool
	CanNext    bool
	RefreshURL string
	PrevHref   string
	NextHref   string
	PrevClick  string
	NextClick  string
}

// batFlowWithBase keeps the repainted battery chart asking the installation
// it belongs to instead of the hub, which has no curve. The day navigation
// links and the 60 s refresh keep the selected day too.
func batFlowWithBase(m batFlowChartModel, base string) batFlowChartModel {
	m.Base = base
	m.RefreshURL = base + "/ui/bat-charts"
	if !m.IsToday && m.DayISO != "" {
		m.RefreshURL += "?day=" + m.DayISO
	}
	if m.PrevDay != "" {
		m.CanPrev = true
		m.PrevHref = base + "/battery?day=" + m.PrevDay
		m.PrevClick = "@get('" + base + "/ui/bat-charts?day=" + m.PrevDay + "')"
	}
	if m.CanNext && m.NextDay != "" {
		m.NextHref = base + "/battery?day=" + m.NextDay
		m.NextClick = "@get('" + base + "/ui/bat-charts?day=" + m.NextDay + "')"
	}
	return m
}

// flowDayParam reads ?day=YYYY-MM-DD. Missing, malformed or future dates fall
// back to today.
func flowDayParam(s string, now time.Time) time.Time {
	today := startOfDay(now)
	if s == "" {
		return today
	}
	t, ok := parseDayDate(s)
	if !ok || t.After(today) {
		return today
	}
	return startOfDay(t)
}

// flowDayPoints loads the day series of a past day for the energy flow chart.
// Today's points still come from the dashboard model.
func (u *UI) flowDayPoints(day time.Time) []solar.DayPoint {
	if !day.Before(startOfDay(time.Now())) || u.Solar == nil || u.HA == nil {
		return nil
	}
	s, err := u.Solar.GetDaySeries(u.HA, day.Format("2006-01-02"))
	if err != nil {
		return nil
	}
	return s.Points
}

func batFlowY(v, posMax, negMax, height float64) float64 {
	plotH := height - plotTop - plotBottomPad
	return plotTop + (posMax-v)/(posMax+negMax)*plotH
}

// buildBatFlowChart aggregates the day series into 24 hourly kWh buckets and
// stacks them above/below zero: sources (grid import, solar, battery
// discharge) up, sinks (battery charge, grid export) down. The vertical scale
// is elastic: it grows with the data on each side of zero instead of using a
// fixed [-2, 2] domain.
func buildBatFlowChart(lang string, points []solar.DayPoint, pal Palette) batFlowChartModel {
	return buildBatFlowChartForDay(lang, points, pal, time.Now())
}

func buildBatFlowChartForDay(lang string, points []solar.DayPoint, pal Palette, day time.Time) batFlowChartModel {
	return buildBatFlowChartIn(batFlowGeom, lang, points, pal, day)
}

// buildDashboardBarsChart is the dashboard's bars view: the same hourly
// stacked energy flow as the battery page, sized like the dashboard day chart.
func buildDashboardBarsChart(lang string, points []solar.DayPoint, pal Palette) batFlowChartModel {
	return buildBatFlowChartIn(geomDashboardBars, lang, points, pal, time.Now())
}

func buildBatFlowChartIn(g chartGeom, lang string, points []solar.DayPoint, pal Palette, day time.Time) batFlowChartModel {
	// Colors follow the Home Assistant energy graph: blue import, amber
	// solar, purple export, pink charge, teal discharge. They all come from
	// the theme palette so light/dark stay coherent.
	cSolar := pal.Solar
	cImport := pal.Consumo
	cExport := pal.Fox
	cCharge := pal.RedCompra
	cDischarge := pal.Bateria // green: the battery series must match its own color

	today := startOfDay(time.Now())
	day = startOfDay(day)
	if day.After(today) {
		day = today
	}
	plotL, plotR := plotLeft, g.W-plotRight
	plotT, plotB := plotTop, g.H-plotBottomPad
	m := batFlowChartModel{
		Lang:       lang,
		W:          g.W,
		H:          g.H,
		PlotRightX: plotR,
		Aria:       T(lang, "bateria.flowAria"),
		EmptyText:  T(lang, "bateria.flowNoData"),
		DayISO:     day.Format("2006-01-02"),
		DayLabel:   fmtDayMonth(lang, day),
		PrevDay:    day.AddDate(0, 0, -1).Format("2006-01-02"),
		IsToday:    !day.Before(today),
		CanNext:    day.Before(today),
		Legend: []batFlowLegend{
			{Label: T(lang, "bateria.flowCharge"), Color: cCharge},
			{Label: T(lang, "bateria.flowExport"), Color: cExport},
			{Label: T(lang, "bateria.flowSolar"), Color: cSolar},
			{Label: T(lang, "bateria.flowDischarge"), Color: cDischarge},
			{Label: T(lang, "bateria.flowImport"), Color: cImport},
		},
	}
	if m.CanNext {
		m.NextDay = day.AddDate(0, 0, 1).Format("2006-01-02")
	}

	var sol, imp, exp, chg, dis [24]float64
	dtH := float64(stepMin) / 60
	for _, p := range points {
		h := p.T / 60
		if h < 0 || h > 23 {
			continue
		}
		if p.Production > 0 {
			sol[h] += p.Production * dtH
		}
		if p.Grid != nil {
			if *p.Grid > 0 {
				imp[h] += *p.Grid * dtH
			} else {
				exp[h] += -*p.Grid * dtH
			}
		}
		if p.BatteryPower > 0 {
			chg[h] += p.BatteryPower * dtH
		} else {
			dis[h] += -p.BatteryPower * dtH
		}
	}

	maxPos, maxNeg := 0.0, 0.0
	totPos := 0.0
	for h := 0; h < 24; h++ {
		pos := imp[h] + sol[h] + dis[h]
		neg := chg[h] + exp[h]
		if pos > maxPos {
			maxPos = pos
		}
		if neg > maxNeg {
			maxNeg = neg
		}
		totPos += pos
	}
	m.TotalText = fmtEnergy(lang, totPos)
	m.HasData = maxPos > 0.0005 || maxNeg > 0.0005
	if !m.HasData {
		return batFlowWithBase(m, "")
	}

	posMax, negMax, step, dec := batFlowScale(maxPos, maxNeg)
	m.ZeroY = batFlowY(0, posMax, negMax, g.H)
	for v := -negMax; v <= posMax+step/2; v += step {
		y := batFlowY(v, posMax, negMax, g.H)
		label := formatNumber(lang, v, dec)
		if math.Abs(v) < step/2 {
			label = "0"
		}
		m.TicksY = append(m.TicksY, chartTick{X: plotL - 6, Y: y + 4, Label: label})
	}

	slot := (plotR - plotL) / 24
	for h := 0; h < 24; h += 4 {
		// x of the hour centre; the label is the start of the hour, like the
		// reference HAOS card.
		x := plotL + (float64(h)+0.5)*slot
		m.TicksX = append(m.TicksX, chartTick{X: x, Y: g.H - 6, Label: fmtTime(h * 60)})
	}

	barW := slot * 0.72
	plotH := plotB - plotT
	scale := plotH / (posMax + negMax)
	for h := 0; h < 24; h++ {
		x := plotL + float64(h)*slot + (slot-barW)/2

		// Positive stack: import at the bottom, then solar, then discharge.
		cur := m.ZeroY
		var posBars []batFlowBar
		for _, seg := range []struct {
			v     float64
			color string
		}{{imp[h], cImport}, {sol[h], cSolar}, {dis[h], cDischarge}} {
			if seg.v <= 0.0005 {
				continue
			}
			hpx := seg.v * scale
			posBars = append(posBars, batFlowBar{X: x, Y: cur - hpx, W: barW, H: hpx, Color: seg.color})
			cur -= hpx
		}
		if len(posBars) > 0 {
			posBars[len(posBars)-1].RoundedTop = true
			m.Bars = append(m.Bars, posBars...)
		}

		// Negative stack: battery charge next to zero, then grid export.
		cur = m.ZeroY
		var negBars []batFlowBar
		for _, seg := range []struct {
			v     float64
			color string
		}{{chg[h], cCharge}, {exp[h], cExport}} {
			if seg.v <= 0.0005 {
				continue
			}
			hpx := seg.v * scale
			negBars = append(negBars, batFlowBar{X: x, Y: cur, W: barW, H: hpx, Color: seg.color})
			cur += hpx
		}
		if len(negBars) > 0 {
			negBars[len(negBars)-1].RoundedBottom = true
			m.Bars = append(m.Bars, negBars...)
		}
	}

	samples := make([]hoverSample, 0, 24)
	for h := 0; h < 24; h++ {
		samples = append(samples, hoverSample{
			X:     plotL + (float64(h)+0.5)*slot,
			W:     slot,
			Title: fmtTime(h * 60),
			Rows: []hoverRow{
				{Color: cSolar, Label: T(lang, "bateria.flowSolar"), Value: fmtEnergy(lang, sol[h]) + " kWh"},
				{Color: cImport, Label: T(lang, "bateria.flowImport"), Value: fmtEnergy(lang, imp[h]) + " kWh"},
				{Color: cExport, Label: T(lang, "bateria.flowExport"), Value: fmtEnergy(lang, exp[h]) + " kWh"},
				{Color: cCharge, Label: T(lang, "bateria.flowCharge"), Value: fmtEnergy(lang, chg[h]) + " kWh"},
				{Color: cDischarge, Label: T(lang, "bateria.flowDischarge"), Value: fmtEnergy(lang, dis[h]) + " kWh"},
			},
		})
	}
	m.Hover = buildHoverCols(samples, hoverBox{Left: plotL, Right: plotR, Top: plotT, Bottom: plotB})
	return batFlowWithBase(m, "")
}

// batFlowScale picks a round kWh step that keeps at most five intervals on
// the bigger side of zero, then sizes each side independently so a day with
// more import than export does not waste half the plot.
func batFlowScale(maxPos, maxNeg float64) (posMax, negMax, step float64, dec int) {
	peak := math.Max(maxPos, maxNeg)
	if peak <= 0 {
		return 1, 0, 1, 0
	}
	step = 0
	for _, s := range []float64{0.05, 0.1, 0.2, 0.5, 1, 2, 5, 10, 20, 50, 100, 200, 500, 1000} {
		if peak/s <= 5 {
			step = s
			break
		}
	}
	if step == 0 {
		step = math.Pow(10, math.Floor(math.Log10(peak)))
	}
	pt := int(math.Ceil(maxPos/step - 1e-9))
	if maxPos > 0 && pt < 1 {
		pt = 1
	}
	nt := int(math.Ceil(maxNeg/step - 1e-9))
	if maxNeg > 0 && nt < 1 {
		nt = 1
	}
	posMax = float64(pt) * step
	negMax = float64(nt) * step
	dec = 0
	if step < 1 {
		dec = 1
		if step < 0.1 {
			dec = 2
		}
	}
	return posMax, negMax, step, dec
}

// ── Week balance (Esta semana) ──────────────────────────────────────────

const (
	weekW      = 767.0 // card is lg:col-span-8 (original layout)
	weekH      = 240.0
	weekTop    = 10.0
	weekSideL  = 30.0
	weekSideR  = 12.0
	weekBottom = 24.0
	weekYMin   = 8.0 // the axis never ends below this
)

type weekDayBar struct {
	Label                                string
	X                                    float64
	BarW                                 float64
	CargaY, CargaH, DescargaY, DescargaH float64
}

type weekBalanceModel struct {
	Lang           string
	Days           []weekDayBar
	Hover          []hoverCol
	TicksY         []chartTick
	PlotBottomY    float64
	ColorCharge    string
	ColorDischarge string
}

// buildWeekBalance ports the weekly charge/discharge grouped bars (four ticks,
// one narrow weekday letter per day). The axis is 0..8 kWh and grows when a day
// moves more than that.
func buildWeekBalance(lang string, rows []db.DailyRow, pal Palette) weekBalanceModel {
	m := weekBalanceModel{
		Lang:           lang,
		ColorCharge:    pal.Bateria,
		ColorDischarge: pal.Solar,
		PlotBottomY:    weekH - weekBottom,
	}
	days := lastN(rows, 7)
	peak := weekYMin
	for _, r := range days {
		peak = math.Max(peak, math.Max(derefF(r.BatteryChargedKwh), derefF(r.BatteryDischargedKwh)))
	}
	tick := math.Ceil(peak / 4)
	yMax := tick * 4
	for i := 0; i <= 4; i++ {
		v := float64(i) * tick
		m.TicksY = append(m.TicksY, chartTick{X: weekSideL - 6, Y: weekY(v, yMax) + 4, Label: fmtInt(lang, v)})
	}
	if len(days) == 0 {
		return m
	}
	plotW := weekW - weekSideL - weekSideR
	slot := plotW / float64(len(days))
	barW := slot * 0.3
	for i, r := range days {
		bar := weekDayBar{X: weekSideL + float64(i)*slot + (slot-barW*2)/2, BarW: barW}
		if tt, ok := parseDayDate(r.Date); ok {
			bar.Label = weekdayNarrow(lang, tt.Weekday())
		}
		if c := derefF(r.BatteryChargedKwh); c > 0 {
			bar.CargaH = c / yMax * (weekH - weekTop - weekBottom)
			bar.CargaY = m.PlotBottomY - bar.CargaH
		}
		if d := derefF(r.BatteryDischargedKwh); d > 0 {
			bar.DescargaH = d / yMax * (weekH - weekTop - weekBottom)
			bar.DescargaY = m.PlotBottomY - bar.DescargaH
		}
		m.Days = append(m.Days, bar)
	}
	// Hover: una columna por día con lo cargado y lo descargado.
	var samples []hoverSample
	for i, bar := range m.Days {
		if i >= len(days) {
			break
		}
		r := days[i]
		title := bar.Label
		if tt, ok := parseDayDate(r.Date); ok {
			title = fmtDayMonth(lang, tt)
		}
		var rows []hoverRow
		if c := derefF(r.BatteryChargedKwh); c > 0 {
			rows = append(rows, hoverRow{Color: m.ColorCharge, Label: T(lang, "bateria.charge"), Value: fmtEnergy(lang, c) + " kWh"})
		}
		if d := derefF(r.BatteryDischargedKwh); d > 0 {
			rows = append(rows, hoverRow{Color: m.ColorDischarge, Label: T(lang, "bateria.discharge"), Value: fmtEnergy(lang, d) + " kWh"})
		}
		samples = append(samples, hoverSample{X: bar.X + bar.BarW, W: slot, Title: title, Rows: rows})
	}
	m.Hover = buildHoverCols(samples, hoverBox{weekSideL, weekW - weekSideR, weekTop, m.PlotBottomY})
	return m
}

func weekY(v, yMax float64) float64 {
	plotH := weekH - weekTop - weekBottom
	return weekTop + (1-v/yMax)*plotH
}

// ── Page view + handler ─────────────────────────────────────────────────

// batStat is one compact stat row of the hero card.
type batStat struct {
	IconKey string // arrowDown | arrowUp | refresh | pulse | thermo | clock
	Label   string
	Value   string
}

// bateriaChip is the state pill under the gauge.
type bateriaChip struct {
	Text string
	Cls  string
}

// bateriaView carries everything BateriaPage renders.
type bateriaView struct {
	pageProps
	Signals string
	Palette Palette
	Gauge   socGaugeModel
	Chip    bateriaChip
	Stats   []batStat
	Flow    batFlowChartModel
	Soc     socDayChartModel
	Week    weekBalanceModel
	WeekAvg int
	// WeekAvgOK is false when no day of the week has an export source, so
	// the chip is hidden instead of averaging nothing into 0 % (#351).
	WeekAvgOK bool
	Donut     donutModel
}

func (u *UI) handleBateria(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	p := u.baseProps(r, userID, "/battery", "")
	p.Title = T(lang, "nav.bateria")

	pal := newPalette()
	m := u.buildDashboard(pal)
	if k, ok := u.exactDayKpis(m); ok {
		m.Kpis = k
	}
	hist := u.dailyHistory()
	v := buildBateriaView(lang, p, pal, m, hist)
	now := time.Now()
	day := flowDayParam(r.URL.Query().Get("day"), now)
	if day.Before(startOfDay(now)) {
		v.Flow = batFlowWithBase(buildBatFlowChartForDay(lang, u.flowDayPoints(day), pal, day), p.SiteBase)
	}
	_ = BateriaPage(v).Render(r.Context(), w)
}

// buildBateriaView assembles the battery page from its model and the daily
// history. Pure on purpose: the hub feeds it a model read from a remote
// installation, so both render through this one function and cannot drift.
func buildBateriaView(lang string, p pageProps, pal Palette, m dashboardModel, hist []db.DailyRow) bateriaView {
	week := lastN(hist, 7)

	signals := map[string]any{
		"live": map[string]any{
			"soc":           liveSoc(m.Live),
			"socText":       fmtInt(lang, liveSoc(m.Live)),
			"batteryKwText": fmtKwVal(lang, 0),
			"batteryStatus": T(lang, "common.idle"),
		},
	}
	if m.Live != nil {
		signals["live"] = map[string]any{
			"soc":           m.Live.Soc,
			"socText":       fmtInt(lang, m.Live.Soc),
			"batteryKwText": fmtKwVal(lang, abs(m.Live.BatteryPower)),
			"batteryStatus": T(lang, "common."+batteryState(m.Live.BatteryPower)),
		}
	}
	sigJSON, err := json.Marshal(signals)
	if err != nil {
		sigJSON = []byte("{}")
	}

	v := bateriaView{
		pageProps: p,
		Signals:   string(sigJSON),
		Palette:   pal,
		Gauge:     buildSocGauge(lang, liveSocPtr(m.Live), batteryCapacityKwh(m), pal),
		Flow:      batFlowWithBase(buildBatFlowChartForDay(lang, m.Series.Points, pal, time.Now()), p.SiteBase),
		Soc:       buildSocDayChart(lang, m.Series.Points, untilMin(m), pal),
		Week:      buildWeekBalance(lang, week, pal),
		Stats:     buildBatStats(lang, m),
		Chip:      buildBatChip(lang, m.Live),
	}
	v.WeekAvg, v.WeekAvgOK = avgDailyAutoconsumo(week)
	// Donut "de dónde vino la energía" (fórmula del periodo día de Historico).
	if m.Kpis.ConsumptionKwh > 0 {
		split := sourceSplitFromKpis(m.Kpis)
		v.Donut = buildDonut(lang, []donutSliceIn{
			{Label: T(lang, "historico.solarDirect"), Value: split.Solar, Color: pal.Solar},
			{Label: T(lang, "common.battery"), Value: split.Bateria, Color: pal.Bateria},
			{Label: T(lang, "common.grid"), Value: split.Red, Color: pal.RedCompra},
		}, 2)
		v.Donut.CenterSub = T(lang, "historico.consumed")
	}
	return v
}

func buildBatStats(lang string, m dashboardModel) []batStat {
	charged := fmtEnergy(lang, m.Kpis.BatteryChargedKwh)
	discharged := fmtEnergy(lang, m.Kpis.BatteryDischargedKwh)
	stats := []batStat{
		{"arrowDown", T(lang, "bateria.chargedToday"), charged + " kWh"},
		{"arrowUp", T(lang, "bateria.dischargedToday"), discharged + " kWh"},
	}
	// The optional detail cards come from Home Assistant entities configured in
	// the topology (#341). They appear only when the entity is configured and
	// readable: a missing reading hides the card, it never shows a fabricated
	// constant.
	if m.Live != nil {
		if m.Live.Cycles != nil {
			stats = append(stats, batStat{"refresh", T(lang, "bateria.cycles"), fmtInt(lang, *m.Live.Cycles)})
		}
		if m.Live.Health != nil {
			stats = append(stats, batStat{"pulse", T(lang, "bateria.health"), fmtInt(lang, *m.Live.Health) + " %"})
		}
		if m.Live.Temperature != nil {
			stats = append(stats, batStat{"thermo", T(lang, "bateria.temperature"), formatNumber(lang, *m.Live.Temperature, 1) + " °C"})
		}
		if m.Live.Voltage != nil {
			stats = append(stats, batStat{"gauge", T(lang, "bateria.voltage"), formatNumber(lang, *m.Live.Voltage, 1) + " V"})
		}
	}
	// Autonomy is derived from what is already known: stored energy (capacity by
	// state of charge) over current consumption. No live consumption means no
	// estimate, so the card is simply not shown.
	if h := batteryAutonomyHours(m); h != nil {
		stats = append(stats, batStat{"clock", T(lang, "bateria.autonomy"), fmtEnergy(lang, *h) + " h"})
	}
	return stats
}

// batteryAutonomyHours estimates how many hours the battery would cover the
// current consumption. It returns nil when there is no live consumption (or it
// is zero), no known capacity or no energy above the reserve, so the card
// stays hidden. The energy under the reserve is never delivered (#410).
func batteryAutonomyHours(m dashboardModel) *float64 {
	if m.Live == nil || m.BatKwh <= 0 || m.Live.Soc <= BatteryReservePct {
		return nil
	}
	if m.Live.Consumption == nil || *m.Live.Consumption <= 0 {
		return nil
	}
	h := (m.Live.Soc - BatteryReservePct) / 100 * m.BatKwh / *m.Live.Consumption
	return &h
}

// buildBatChip mirrors the stateChip map of Bateria.tsx.
func buildBatChip(lang string, live *solar.LiveData) bateriaChip {
	if live == nil {
		return bateriaChip{Text: T(lang, "common.idle"), Cls: "bg-surface-2 text-muted"}
	}
	switch {
	case live.BatteryPower > 0.05:
		return bateriaChip{
			Text: T(lang, "common.charging") + " · " + fmtKwVal(lang, live.BatteryPower) + " kW",
			Cls:  "bg-emerald-500/12 text-emerald-600 dark:text-emerald-400",
		}
	case live.BatteryPower < -0.05:
		return bateriaChip{
			Text: T(lang, "common.discharging") + " · " + fmtKwVal(lang, math.Abs(live.BatteryPower)) + " kW",
			Cls:  "bg-amber-500/12 text-amber-600 dark:text-amber-400",
		}
	}
	return bateriaChip{Text: T(lang, "common.idle"), Cls: "bg-surface-2 text-muted"}
}
