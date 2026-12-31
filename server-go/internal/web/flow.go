package web

import (
	"fmt"
	"math"
	"time"

	"github.com/a-h/templ"

	"helios-server/internal/solar"
)

// Flow diagram + sparkline geometry ported from EnergyFlowDiagram.tsx and
// Sparkline.tsx.

// flowNode coordinates (viewBox 340x345).
const (
	flowFvX, flowFvY     = 170.0, 78.0
	flowHomeX, flowHomeY = 170.0, 200.0
	flowBatX, flowBatY   = 62.0, 276.0
	flowGridX, flowGridY = 278.0, 276.0
)

const (
	flowPathFvHome      = "M 170 108 L 170 166"
	flowPathFvBattery   = "M 152 94 C 96 104, 68 180, 66 242"
	flowPathFvGrid      = "M 188 94 C 244 104, 272 180, 274 242"
	flowPathBatteryHome = "M 90 254 C 118 236, 138 226, 150 220"
	flowPathGridHome    = "M 250 254 C 222 236, 202 226, 190 220"
	flowPathGridBattery = "M 250 298 C 218 326, 122 326, 90 298"
)

// flowEdge is one directed energy flow.
type flowEdge struct {
	ID    string
	Path  string
	Value float64
	Var   string // CSS color var
}

// flowModel carries the computed flows and display texts.
type flowModel struct {
	Live *solar.LiveData
	Lang string

	FvToHome      float64
	FvToBattery   float64
	FvGridExport  float64
	BatDischarge  float64
	GridImport    float64
	GridToBattery float64

	BatteryText string
	GridText    string
	HomeColor   string

	// UID suffixes the path ids the animated dots follow. Empty on the panel;
	// the hub board draws one diagram per installation and repeated ids would
	// make every card resolve its paths against the first one.
	UID string
	// Static drops the bindings to the panel's $live signals: the hub board
	// has none, and a binding to a missing signal would blank the text.
	Static bool
}

// liveBind returns the data-text binding for a flow node, or nothing when the
// diagram is static.
func (m flowModel) liveBind(expr string) templ.Attributes {
	if m.Static {
		return templ.Attributes{}
	}
	return templ.Attributes{"data-text": expr}
}

// liveShow returns the data-show binding, or nothing when the diagram is
// static (hub board cards carry no $live signals).
func (m flowModel) liveShow(expr string) templ.Attributes {
	if m.Static {
		return templ.Attributes{}
	}
	return templ.Attributes{"data-show": expr}
}

// flowTextBind binds a flow node value to its live text signal, if any.
func flowTextBind(f flowModel, expr string) templ.Attributes {
	if f.Static || expr == "" {
		return templ.Attributes{}
	}
	return templ.Attributes{"data-text": expr}
}

// flowEdgeSignal is the $live signal that says whether a flow edge is active.
func flowEdgeSignal(id string) string {
	switch id {
	case "fv-home":
		return "flowFvHome"
	case "fv-battery":
		return "flowFvBattery"
	case "fv-grid":
		return "flowFvGrid"
	case "battery-home":
		return "flowBatHome"
	case "grid-home":
		return "flowGridHome"
	case "grid-battery":
		return "flowGridBattery"
	}
	return ""
}

// batteryIconState mirrors iconBattery's choice of glyph so the live diagram
// can ask which one is showing without re-rendering the SVG.
func batteryIconState(soc float64, charging bool) string {
	switch {
	case charging:
		return "charging"
	case soc >= 80:
		return "full"
	case soc > 30:
		return "medium"
	case soc > 20:
		return "low"
	default:
		return "warning"
	}
}

func buildFlow(lang string, live *solar.LiveData) flowModel {
	m := flowModel{Live: live, Lang: lang, BatteryText: T(lang, "common.idle"), GridText: "—", HomeColor: "var(--text-faint)"}
	if live == nil {
		// Without live data the battery does not know its state: a dash, not "idle".
		m.BatteryText = "—"
		return m
	}
	cons := 0.0
	if live.Consumption != nil {
		cons = *live.Consumption
	}
	m.FvToHome = math.Min(live.Production, cons)
	charging := math.Max(0, live.BatteryPower)
	m.BatDischarge = math.Max(0, -live.BatteryPower)
	var exporting, importing float64
	if live.Grid != nil {
		if *live.Grid < 0 {
			exporting = -*live.Grid
		}
		if *live.Grid > 0 {
			importing = *live.Grid
		}
	}
	m.FvGridExport = exporting
	m.GridImport = importing
	solarSurplus := math.Max(0, live.Production-cons)
	m.GridToBattery = math.Max(0, math.Min(charging-solarSurplus, importing))
	m.FvToBattery = math.Max(0, charging-m.GridToBattery)

	homeSources := []struct {
		kw   float64
		vvar string
	}{{m.FvToHome, "var(--c-solar)"}, {m.BatDischarge, "var(--c-bateria)"}, {importing, "var(--c-red-compra)"}}
	dominant := homeSources[0]
	for _, s := range homeSources[1:] {
		if s.kw > dominant.kw {
			dominant = s
		}
	}
	if dominant.kw > 0.05 {
		m.HomeColor = dominant.vvar
	}

	switch {
	case live.BatteryPower > 0.05:
		m.BatteryText = fmtKwVal(lang, live.BatteryPower) + " kW"
	case live.BatteryPower < -0.05:
		m.BatteryText = fmtKwVal(lang, -live.BatteryPower) + " kW"
	}
	if live.Grid == nil {
		m.GridText = "—"
	} else if *live.Grid < -0.05 {
		m.GridText = fmtKwVal(lang, -*live.Grid) + " kW ↑"
	} else if *live.Grid > 0.05 {
		m.GridText = fmtKwVal(lang, *live.Grid) + " kW ↓"
	} else {
		m.GridText = "0 W"
	}
	return m
}

func (m flowModel) edges() []flowEdge {
	return []flowEdge{
		{"fv-home", flowPathFvHome, m.FvToHome, "var(--c-solar)"},
		{"fv-battery", flowPathFvBattery, m.FvToBattery, "var(--c-bateria)"},
		{"fv-grid", flowPathFvGrid, m.FvGridExport, "var(--c-red-vertido)"},
		{"battery-home", flowPathBatteryHome, m.BatDischarge, "var(--c-bateria)"},
		{"grid-home", flowPathGridHome, m.GridImport, "var(--c-red-compra)"},
		{"grid-battery", flowPathGridBattery, m.GridToBattery, "var(--c-red-compra)"},
	}
}

// sunMinutes extracts minutes-of-day from the HA sun timestamps, falling back
// to the same defaults as the front (SUNRISE_MIN/SUNSET_MIN).
func sunMinutes(live *solar.LiveData) (sunrise, sunset int) {
	sunrise, sunset = 6*60+50, 21*60+40
	if live == nil {
		return sunrise, sunset
	}
	now := time.Now()
	// HA entrega el próximo evento en UTC (y de noche ya es el de mañana):
	// solo vale si, en hora local, cae hoy. Igual que useSunTimes del React.
	pick := func(v any, fallback int) int {
		s, ok := v.(string)
		if !ok || s == "" {
			return fallback
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return fallback
		}
		t = t.In(time.Local)
		if t.Year() != now.Year() || t.YearDay() != now.YearDay() {
			return fallback
		}
		return t.Hour()*60 + t.Minute()
	}
	sunrise = pick(live.Sun.NextRising, sunrise)
	sunset = pick(live.Sun.NextSetting, sunset)
	return sunrise, sunset
}

// sparklinePath builds a filled area path (0..max Y) for the given values,
// mirroring the Recharts Sparkline (monotone, no axes).
func sparklinePath(values []float64, w, h float64) string {
	if len(values) < 2 {
		return ""
	}
	max := 0.0
	for _, v := range values {
		if v > max {
			max = v
		}
	}
	if max <= 0 {
		max = 1
	}
	pts := make([]cpoint, len(values))
	for i, v := range values {
		x := 2 + float64(i)/(float64(len(values))-1)*(w-4)
		y := 2 + (1-v/max)*(h-4)
		pts[i] = cpoint{x, y}
	}
	baseline := h - 2
	line := monotonePath(pts)
	return fmt.Sprintf("%s L %.2f %.2f L %.2f %.2f Z", line, pts[len(pts)-1].x, baseline, pts[0].x, baseline)
}

// arcModel is the solar arc view (SolarArc.tsx).
type arcModel struct {
	SunFrac      float64
	SunX, SunY   float64
	Sunrise      int
	Sunset       int
	PeakAt       int
	PeakText     string
	Daytime      bool
	WeatherLabel string
	TempText     string
	HasTemp      bool
}

func buildArc(lang string, live *solar.LiveData, k DayKpis, sunrise, sunset int) arcModel {
	atMin := 0
	if live != nil {
		atMin = live.At
	}
	frac := float64(atMin-sunrise) / float64(sunset-sunrise)
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	angle := math.Pi * (1 - frac)
	a := arcModel{
		SunFrac:  frac,
		SunX:     150 + 108*math.Cos(angle),
		SunY:     128 - 108*math.Sin(angle),
		Sunrise:  sunrise,
		Sunset:   sunset,
		PeakAt:   k.PeakAt,
		PeakText: fmtEnergy(lang, k.PeakProductionKw),
		Daytime:  atMin >= sunrise && atMin <= sunset,
	}
	if live != nil && live.Weather != "" {
		if v, ok := lookup(catalogs[normalizeLang(lang)], "weather."+live.Weather); ok {
			a.WeatherLabel = v
		} else {
			a.WeatherLabel = live.Weather
		}
		if live.WeatherTemp > -40 {
			a.HasTemp = true
			a.TempText = fmtInt(lang, live.WeatherTemp)
		}
	} else {
		a.WeatherLabel = "—"
	}
	return a
}

// invCardModel is one inverter card view (InverterCard.tsx).
type invCardModel struct {
	Key, Name, Model, Color     string
	NowText, KwhText, ShareText string
	NowKw, Kwh                  float64 // numeric twins for the count-up tween
	SharePct                    float64
	SparkPath                   string
	Chip                        invChip
}

func buildInvCards(lang string, m dashboardModel, series []solar.DayPoint, pal Palette) []invCardModel {
	kwhs := map[string]float64{}
	total := 0.0
	keys, names := chartInvKeys(m)
	for _, k := range keys {
		kwh := perInverterKwh(series, k, untilMin(m))
		kwhs[k] = kwh
		total += kwh
	}
	cards := make([]invCardModel, 0, len(keys))
	for i, k := range keys {
		if i >= 2 {
			break
		}
		nowKw := inverterLiveKw(m, k, i)
		share := 0.0
		if total > 0 {
			share = kwhs[k] / total * 100
		} else if len(keys) == 1 {
			share = 100
		}
		c := InverterColor(k, pal, i)
		vals := make([]float64, len(series))
		for j, p := range series {
			vals[j] = seriesInvValue(p, k)
		}
		name := names[k]
		var kwp float64
		if i < len(m.Invs) {
			if m.Invs[i].Key == k {
				kwp = m.Invs[i].Kwp
			}
		}
		if kwp > 0 {
			name = name + " · " + formatNumber(lang, kwp, 1) + " kWp"
		}
		modelTxt := ""
		if i < len(m.Invs) && m.Invs[i].Key == k {
			modelTxt = m.Invs[i].Panels
			if modelTxt == "" {
				modelTxt = m.Invs[i].Model
			}
		}
		cards = append(cards, invCardModel{
			Key: k, Name: name, Model: modelTxt, Color: c,
			NowKw: nowKw, Kwh: kwhs[k],
			NowText:   fmtKwVal(lang, nowKw),
			KwhText:   fmtEnergy(lang, kwhs[k]),
			ShareText: fmtInt(lang, share),
			SharePct:  share,
			SparkPath: sparklinePath(vals, 140, 48),
			Chip:      inverterStatusChip(lang, m, k),
		})
	}
	return cards
}
