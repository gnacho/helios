package web

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"helios-server/internal/solar"
)

// Day chart model ported from app/src/components/DayChart.tsx (Recharts
// ComposedChart). Geometry and style mirror the React chart; colors reference
// CSS variables (var(--c-solar)...) so the SVG follows the theme without a
// server re-render.

const (
	plotLeft      = 34.0
	plotRight     = 12.0
	plotTop       = 10.0
	plotBottomPad = 24.0 // x-axis labels
)

// chartGeom is the coordinate box of one SVG chart. Recharts draws the chart
// at the real container size with a fixed pixel height; server-side we cannot
// measure the container, so each chart uses the desktop card width as the
// viewBox width and the React height as the viewBox height. Scaling the SVG
// (w-full h-auto) then lands on the React height at desktop widths without
// distorting text.
type chartGeom struct{ W, H float64 }

// Per-chart boxes: width = card content width at a 1440px viewport (1440px
// sidebar + 1160px content), height = the React chart height prop.
var (
	geomDashboard = chartGeom{855, 380} // Dashboard DayChart (col-span-8 card, height 380)
	// The dashboard's bars view shares the width, a little shorter so the
	// legend below fits the same card height as the line chart.
	geomDashboardBars = chartGeom{855, 344}
	// geomHubCard is the same day chart on a hub board card: wider and lower,
	// so a card with the flow beside it does not grow to a screen per site.
	geomHubCard = chartGeom{1100, 290}
	geomInvDay  = chartGeom{757, 300}  // InverterDayChart in its col-span-8 card
	geomCompare = chartGeom{1160, 340} // CompareChart (height 340)
	geomBatSoc  = chartGeom{570, 300}  // SocDayChart: same height as the energy flow card
)

func (g chartGeom) x(t float64) float64 {
	return plotLeft + t/1440*(g.W-plotLeft-plotRight)
}

func (g chartGeom) y(v, yMax float64) float64 {
	top, bottom := plotTop, g.H-plotBottomPad
	return top + (1-v/yMax)*(bottom-top)
}

func (g chartGeom) rightX() float64  { return g.W - plotRight }
func (g chartGeom) bottomY() float64 { return g.H - plotBottomPad }

var axisTicksX = [9]int{0, 180, 360, 540, 720, 900, 1080, 1260, 1440}

// DayChartModel holds the precomputed geometry for the templ renderer.
type DayChartModel struct {
	// Base is the navigation prefix the wrapper keeps refreshing itself with:
	// empty on an installation, /hub/{site} when the hub shows one.
	Base string
	// UID suffixes the gradient ids. A page shows one chart and leaves it
	// empty; the hub board draws the same chart once per installation, and
	// repeated ids would make every card point at the first card's gradients.
	UID  string
	Lang string
	YMin float64 // elastic, below zero only when battery charging is included
	YMax float64
	Now  int     // minutes, rounds to STEP_MIN
	W, H float64 // viewBox
	NowX float64 // x of the "now" marker

	ProdPastPath   string // area (filled) up to now
	ProdPastLine   string // stroke-only data line (no baseline closure)
	ProdFuturePath string // dashed line from now on
	ConsPath       string // consumption area
	ConsLine       string // stroke-only data line
	BatteryLine    string // battery power line: discharge positive, charge negative
	InvPaths       []DayChartInv

	TicksX      []chartTick
	TicksY      []chartTick
	PlotRightX  float64
	PlotBottomY float64

	Hover []hoverCol
}

type DayChartInv struct {
	Key  string
	Name string
	Var  string // CSS var, e.g. "var(--c-solis)"
	Path string
}

type chartTick struct {
	X, Y  float64
	Label string
}

// BuildDayChart computes the SVG geometry for the day series including the
// battery series (used when the battery chip is on).
func BuildDayChart(lang string, points []solar.DayPoint, nowMin int, invKeys []string, invNames map[string]string) DayChartModel {
	return buildDayChartIn(geomDashboard, lang, points, nowMin, invKeys, invNames, true)
}

// BuildDayChartNoBattery is the default dashboard view: no battery in the
// domain, so the axis does not reserve negative space while the battery chip
// is off.
func BuildDayChartNoBattery(lang string, points []solar.DayPoint, nowMin int, invKeys []string, invNames map[string]string) DayChartModel {
	return buildDayChartIn(geomDashboard, lang, points, nowMin, invKeys, invNames, false)
}

// buildDashboardDayCharts returns the two line-chart variants of the dashboard
// day chart: without battery (default; elastic 0-based axis) and with battery
// (signed elastic axis). The second one gets a UID suffix so the gradient ids
// do not collide when both panels live in the DOM.
func buildDashboardDayCharts(lang, base string, points []solar.DayPoint, nowMin int, invKeys []string, invNames map[string]string) (DayChartModel, DayChartModel) {
	plain := dayChartWithBase(BuildDayChartNoBattery(lang, points, nowMin, invKeys, invNames), base)
	withBat := dayChartWithBase(BuildDayChart(lang, points, nowMin, invKeys, invNames), base)
	withBat.UID = plain.UID + "-bat"
	return plain, withBat
}

func buildDayChartIn(g chartGeom, lang string, points []solar.DayPoint, nowMin int, invKeys []string, invNames map[string]string, withBattery bool) DayChartModel {
	m := DayChartModel{Lang: lang, Now: roundStep(nowMin), W: g.W, H: g.H}

	// yMax: max de producción/consumo/inverters +0.3, ceil. El dominio se
	// adapta al pico del día con un suelo de 1 kW para que un día casi plano
	// siga teniendo un eje legible. La batería entra como descarga positiva
	// (aporta) y carga negativa (consume); si carga baja del cero el eje gana
	// su parte negativa.
	maxV := 0.0
	minV := 0.0
	for _, p := range points {
		if p.Production > maxV {
			maxV = p.Production
		}
		if p.Consumption > maxV {
			maxV = p.Consumption
		}
		for _, k := range invKeys {
			if v := seriesInvValue(p, k); v > maxV {
				maxV = v
			}
		}
		if withBattery {
			b := -p.BatteryPower
			if b > maxV {
				maxV = b
			}
			if b < minV {
				minV = b
			}
		}
	}
	var yStep float64
	var yDec int
	m.YMin, m.YMax, yStep, yDec = dayChartScale(maxV, minV)
	yOf := func(v float64) float64 {
		span := m.YMax - m.YMin
		return plotTop + (m.YMax-v)/span*(g.H-plotTop-plotBottomPad)
	}

	nowIdx := m.Now / stepMin
	if nowIdx > len(points) {
		nowIdx = len(points)
	}

	past := make([]cpoint, 0, len(points))
	future := make([]cpoint, 0, len(points))
	cons := make([]cpoint, 0, len(points))
	bat := make([]cpoint, 0, len(points))
	invPts := make(map[string][]cpoint, len(invKeys))
	for _, k := range invKeys {
		invPts[k] = make([]cpoint, 0, len(points))
	}
	hasBat := false
	for i, p := range points {
		x := g.x(float64(p.T))
		if i <= nowIdx {
			past = append(past, cpoint{x, yOf(p.Production)})
		}
		if i >= nowIdx {
			future = append(future, cpoint{x, yOf(p.Production)})
		}
		cons = append(cons, cpoint{x, yOf(p.Consumption)})
		if withBattery {
			b := -p.BatteryPower
			if b > 0.005 || b < -0.005 {
				hasBat = true
			}
			bat = append(bat, cpoint{x, yOf(b)})
		}
		for _, k := range invKeys {
			invPts[k] = append(invPts[k], cpoint{x, yOf(seriesInvValue(p, k))})
		}
	}

	baseline := yOf(0)
	m.ProdPastPath = areaPath(past, baseline)
	m.ProdPastLine = monotoneLine(past)
	m.ProdFuturePath = monotonePath(future)
	m.ConsPath = areaPath(cons, baseline)
	m.ConsLine = monotoneLine(cons)
	if hasBat {
		m.BatteryLine = monotonePath(bat)
	}
	for _, k := range invKeys {
		name := k
		if n, ok := invNames[k]; ok && n != "" {
			name = n
		}
		m.InvPaths = append(m.InvPaths, DayChartInv{
			Key: k, Name: name, Var: inverterVar(k),
			Path: monotonePath(invPts[k]),
		})
	}

	for _, t := range axisTicksX {
		m.TicksX = append(m.TicksX, chartTick{X: g.x(float64(t)), Y: g.H - 6, Label: fmtTime(t)})
	}
	// Ticks on the same elastic step used for the axis, up to 7 labels.
	for v := m.YMin; v <= m.YMax+yStep/2; v += yStep {
		label := ""
		if math.Abs(v) < yStep/2 {
			label = "0"
		} else if math.Abs(v-math.Round(v)) < 1e-9 {
			label = fmt.Sprintf("%.0f", math.Round(v))
		} else {
			label = formatNumber(lang, v, yDec)
		}
		m.TicksY = append(m.TicksY, chartTick{X: plotLeft - 6, Y: yOf(v) + 4, Label: label})
	}
	m.NowX = g.x(float64(m.Now))
	m.PlotRightX = g.rightX()
	m.PlotBottomY = g.bottomY()

	// Tooltip: production and consumption, battery (when it moves) and every
	// inverter curve, like the React <Tooltip>.
	invVars := make([]DayChartInv, len(m.InvPaths))
	copy(invVars, m.InvPaths)
	m.Hover = dayHoverColumns(points, g.x,
		hoverBox{Left: plotLeft, Right: g.rightX(), Top: plotTop, Bottom: g.bottomY()},
		func(p solar.DayPoint) []hoverRow {
			rows := []hoverRow{
				{Color: "var(--c-solar)", Label: T(lang, "chart.productionTotal"), Value: fmtKwVal(lang, p.Production) + " kW"},
				{Color: "var(--c-consumo)", Label: T(lang, "chart.consumption"), Value: fmtKwVal(lang, p.Consumption) + " kW"},
			}
			if withBattery {
				if raw := p.BatteryPower; raw > 0.02 || raw < -0.02 {
					label := T(lang, "common.charging")
					if raw < 0 {
						label = T(lang, "common.discharging")
					}
					rows = append(rows, hoverRow{Color: "var(--c-bateria)", Label: label, Value: fmtKwVal(lang, math.Abs(raw)) + " kW"})
				}
			}
			for _, inv := range invVars {
				// A curve at zero adds noise: the React tooltip only listed the
				// series that had a value at that time.
				if v := seriesInvValue(p, inv.Key); v > 0.005 {
					rows = append(rows, hoverRow{Color: inv.Var, Label: inv.Name, Value: fmtKwVal(lang, v) + " kW"})
				}
			}
			return rows
		})
	return m
}

// dayChartScale picks an elastic 0-based or signed axis that hugs the data:
// the smallest round step giving at most 7 labels over the actual range. No
// minimum of 1 kW and no fixed integer ceiling, so a 1.2 kW day does not get
// an axis up to 2.
func dayChartScale(maxV, minV float64) (yMin, yMax, step float64, dec int) {
	if minV > -0.05 {
		minV = 0
	}
	if maxV < 0 {
		maxV = 0
	}
	if maxV == 0 && minV == 0 {
		maxV = 0.5
	}
	if maxV < 0.5 && minV == 0 {
		maxV = 0.5
	}
	step = 1
	for _, s := range []float64{0.05, 0.1, 0.2, 0.25, 0.5, 1, 2, 2.5, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000} {
		posT := math.Ceil(maxV/s - 1e-9)
		negT := math.Ceil(-minV/s - 1e-9)
		if posT+negT+1 <= 7 {
			step = s
			break
		}
	}
	yMax = math.Ceil(maxV/step-1e-9) * step
	yMin = -math.Ceil(-minV/step-1e-9) * step
	// As many decimals as the step needs: 0.25 and 2.5 are not 0.3 and 3.
	for f := step; dec < 2 && math.Abs(f-math.Round(f)) > 1e-9; f *= 10 {
		dec++
	}
	return yMin, yMax, step, dec
}

func inverterVar(key string) string {
	switch key {
	case "solis":
		return "var(--c-solis)"
	case "fox":
		return "var(--c-fox)"
	}
	return "var(--c-solar)"
}

// r2 rounds coordinates to 2 decimals for clean SVG output.
func r2(v float64) float64 { return math.Round(v*100) / 100 }

func roundStep(min int) int { return int(math.Round(float64(min)/stepMin)) * stepMin }

type cpoint struct{ x, y float64 }

// areaPath builds a closed area path (curve + baseline) from the points. It
// stays connected over data gaps, like the stroke drawn on top: a path split in
// runs closes against the wrong point and fills a wedge.
func areaPath(pts []cpoint, baseline float64) string {
	line := monotoneLine(pts)
	if line == "" {
		return ""
	}
	first := pts[0]
	last := pts[len(pts)-1]
	return fmt.Sprintf("%s L %.2f %.2f L %.2f %.2f Z", line, last.x, baseline, first.x, baseline)
}

// monotonePath renders an SVG path with monotone cubic interpolation
// (Fritsch-Carlson tangents, the "monotone" curve of Recharts), splitting
// into separate M...C runs when the x gap is not exactly one step (data gaps).
func monotonePath(pts []cpoint) string {
	if len(pts) == 0 {
		return ""
	}
	if len(pts) == 1 {
		return fmt.Sprintf("M %.2f %.2f", pts[0].x, pts[0].y)
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("M %.2f %.2f", pts[0].x, pts[0].y))
	// Tangentes por tramos contiguos (hueco = salto x anómalo).
	start := 0
	for i := 1; i <= len(pts); i++ {
		if i == len(pts) || pts[i].x-pts[i-1].x > stepMin+0.01 {
			writeMonotoneRun(&b, pts[start:i])
			if i < len(pts) {
				b.WriteString(fmt.Sprintf(" M %.2f %.2f", pts[i].x, pts[i].y))
			}
			start = i
		}
	}
	return b.String()
}

// monotoneLine connects every point with one continuous curve. monotonePath
// splits on x gaps larger than a data step (missing 5-min points); history
// series have one point per bar group, far apart, and must stay connected.
func monotoneLine(pts []cpoint) string {
	if len(pts) == 0 {
		return ""
	}
	if len(pts) == 1 {
		return fmt.Sprintf("M %.2f %.2f", pts[0].x, pts[0].y)
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("M %.2f %.2f", pts[0].x, pts[0].y))
	writeMonotoneRun(&b, pts)
	return b.String()
}

func writeMonotoneRun(b *strings.Builder, pts []cpoint) {
	n := len(pts)
	if n < 2 {
		return
	}
	// Deltas y tangentes Fritsch-Carlson.
	d := make([]float64, n-1)
	m := make([]float64, n)
	for i := 0; i < n-1; i++ {
		d[i] = (pts[i+1].y - pts[i].y) / (pts[i+1].x - pts[i].x)
	}
	m[0] = d[0]
	m[n-1] = d[n-2]
	for i := 1; i < n-1; i++ {
		if d[i-1]*d[i] <= 0 {
			m[i] = 0
		} else {
			w1 := 2*(pts[i+1].x-pts[i].x) + (pts[i].x - pts[i-1].x)
			w2 := (pts[i+1].x - pts[i].x) + 2*(pts[i].x-pts[i-1].x)
			m[i] = (w1 + w2) / (w1/d[i-1] + w2/d[i])
		}
	}
	for i := 0; i < n-1; i++ {
		h := pts[i+1].x - pts[i].x
		c1x := pts[i].x + h/3
		c1y := pts[i].y + m[i]*h/3
		c2x := pts[i+1].x - h/3
		c2y := pts[i+1].y - m[i+1]*h/3
		b.WriteString(fmt.Sprintf(" C %.2f %.2f %.2f %.2f %.2f %.2f", c1x, c1y, c2x, c2y, pts[i+1].x, pts[i+1].y))
	}
}

// r2s formats a coordinate for the viewBox attribute (no trailing zeros).
func r2s(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
