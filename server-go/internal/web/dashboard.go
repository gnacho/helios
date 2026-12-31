package web

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/starfederation/datastar-go/datastar"

	"helios-server/internal/install"
	"helios-server/internal/solar"
)

// dashboardModel is everything the dashboard page and its signals need.
type dashboardModel struct {
	Live    *solar.LiveData // nil when HAOS is not configured
	Kpis    DayKpis
	Series  solar.DaySeries
	Invs    []install.Inverter
	BatKwh  float64 // installed battery capacity from the topology (0 = unknown)
	Palette Palette
}

// batteryCapacityKwh returns the installed battery capacity in kWh from the
// topology, falling back to the historical 5 kWh default when it is not set.
func batteryCapacityKwh(m dashboardModel) float64 {
	if m.BatKwh > 0 {
		return m.BatKwh
	}
	return defaultBatteryKwh
}

// buildDashboard gathers live data, day series (cached internally by the
// solar package), integrated KPIs and the inverter topology.
func (u *UI) buildDashboard(p Palette) dashboardModel {
	var m dashboardModel
	m.Palette = p
	if u.Install != nil {
		t := u.Install.Get()
		m.Invs = t.Inverters
		for _, b := range t.BatteryList() {
			if b.Enabled {
				m.BatKwh += b.CapacityKwh
			}
		}
	}
	if u.Solar == nil || u.HA == nil {
		return m
	}
	live := u.Solar.ComputeLive(u.HA)
	m.Live = &live
	if res, err := u.Solar.GetDaySeries(u.HA, solar.TodayStr()); err == nil {
		m.Series = res
	}
	m.Kpis = IntegrateSeries(m.Series.Points, untilMin(m), liveSoc(m.Live))
	return m
}

func liveSoc(l *solar.LiveData) float64 {
	if l == nil {
		return 0
	}
	return l.Soc
}

// liveSocPtr is the state of charge only when it was actually read: nil when
// Home Assistant is unconfigured or down. State of charge is instantaneous, so
// unlike the day totals there is no sense in which a missing reading is zero,
// and showing it as zero claimed the battery was flat (#346).
func liveSocPtr(l *solar.LiveData) *float64 {
	if l == nil || !l.Connected {
		return nil
	}
	soc := l.Soc
	return &soc
}

// connectedLive is the live payload only while Home Assistant is connected.
// When HA is unconfigured or down it returns nil, so the view and the signals
// treat both the same: honest no-data defaults instead of zeros that read as
// live figures. The consolidated KPIs and the day chart are unaffected.
func connectedLive(l *solar.LiveData) *solar.LiveData {
	if l == nil || !l.Connected {
		return nil
	}
	return l
}

func untilMin(m dashboardModel) int {
	if m.Live != nil {
		return m.Live.At
	}
	n := time.Now()
	return n.Hour()*60 + n.Minute()
}

// derefKw dereferences an optional kW reading (0 when nil).
func derefKw(v *float64) float64 {
	if v == nil {
		return 0
	}
	return abs(*v)
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func absPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	a := abs(*v)
	return &a
}

// dashboardSignals builds the Datastar signals tree. Display values are
// server-formatted strings (locale aware) so the browser has zero formatting
// logic; data-text/data-style/data-show bindings consume them directly.
func dashboardSignals(lang string, m dashboardModel) map[string]any {
	signals := map[string]any{}

	defaults := newPalette()
	live := map[string]any{
		"productionText":  "—",
		"productionHot":   false,
		"productionColor": "",
		"consumptionText": "—",
		"batteryKwText":   fmtKwVal(lang, 0),
		"socText":         fmtInt(lang, 0),
		"socPctText":      "—",
		"batCharging":     false,
		"flowFvActive":    false,
		"flowFvHome":      false,
		"flowFvBattery":   false,
		"flowFvGrid":      false,
		"flowBatHome":     false,
		"flowGridHome":    false,
		"flowGridBattery": false,
		"flowFvText":      "—",
		"flowHomeText":    "—",
		"flowHomeColor":   "var(--text-faint)",
		"batteryStatus":   "",
		"gridKwText":      "—",
		"gridStatus":      "—",
		"gridExporting":   false,
		"gridInk":         colorInk(defaults.RedCompra),
		"gridColorSoft":   colorSoft(defaults.RedCompra),
		"batteryText":     "—",
		"gridText":        "—",
		"atText":          "--:--",
		// Numeric twins for the count-up tween (animNumLive).
		"productionKw":  0.0,
		"batteryKw":     0.0,
		"gridKw":        0.0,
		"consumptionKw": 0.0,
		"soc":           0,
	}
	if l := connectedLive(m.Live); l != nil {
		p := &m.Palette
		exporting := l.Grid != nil && *l.Grid < -0.05
		gridColor := p.RedCompra
		gridStatus := T(lang, "live.balanced")
		if l.Grid == nil {
			gridStatus = "—"
		} else if *l.Grid > 0.05 {
			gridStatus = T(lang, "live.buying")
		} else if *l.Grid < -0.05 {
			gridStatus = T(lang, "live.exporting")
			gridColor = p.RedVertido
		}
		prodColor := p.Solar
		if l.Production <= 0.1 {
			prodColor = ""
		}
		flow := buildFlow(lang, l)
		live = map[string]any{
			"productionText":  fmtKwVal(lang, l.Production),
			"productionHot":   l.Production > 0.1,
			"productionColor": prodColor,
			"consumptionText": fmtKw(lang, l.Consumption),
			"batteryKwText":   fmtKwVal(lang, abs(l.BatteryPower)),
			"socText":         fmtInt(lang, l.Soc),
			"batteryStatus":   T(lang, "common."+batteryState(l.BatteryPower)),
			"socPctText":      fmtInt(lang, l.Soc) + "%",
			"batCharging":     l.BatteryPower > 0.05,
			"flowFvActive":    l.Production > 0.1,
			"flowFvHome":      flow.FvToHome > 0.05,
			"flowFvBattery":   flow.FvToBattery > 0.05,
			"flowFvGrid":      flow.FvGridExport > 0.05,
			"flowBatHome":     flow.BatDischarge > 0.05,
			"flowGridHome":    flow.GridImport > 0.05,
			"flowGridBattery": flow.GridToBattery > 0.05,
			"flowFvText":      flowValueText(fmtKwVal(lang, l.Production), "kW"),
			"flowHomeText":    flowValueText(fmtKw(lang, l.Consumption), "kW"),
			"flowHomeColor":   flow.HomeColor,
			"gridKwText":      fmtKw(lang, absPtr(l.Grid)),
			"gridStatus":      gridStatus,
			"gridExporting":   exporting,
			"gridInk":         colorInk(gridColor),
			"gridColorSoft":   colorSoft(gridColor),
			"batteryText":     batteryFlowText(lang, l),
			"gridText":        gridFlowText(lang, l),
			"atText":          fmtTime(l.At),
			"productionKw":    l.Production,
			"batteryKw":       abs(l.BatteryPower),
			"gridKw":          absPtr(l.Grid),
			"consumptionKw":   l.Consumption,
			"soc":             l.Soc,
		}
	}
	signals["live"] = live

	kpis := map[string]any{
		"productionText":  fmtEnergy(lang, m.Kpis.ProductionKwh),
		"consumptionText": fmtEnergy(lang, m.Kpis.ConsumptionKwh),
		"batteryKwhText":  fmtEnergy(lang, m.Kpis.Soc/100*batteryCapacityKwh(m)),
		// The card swaps dash and figure on this signal, so a restored
		// connection brings the number back without a reload.
		"batteryNoData":   liveSocPtr(m.Live) == nil,
		"socSubText":      "",
		"autoconsumoText": fmtInt(lang, m.Kpis.AutoconsumoPct),
		"autoconsumoPct":  m.Kpis.AutoconsumoPct,
		"gridBalanceText": fmtEnergy(lang, m.Kpis.GridExportKwh),
		"gridExportText":  fmtEnergy(lang, m.Kpis.GridExportKwh),
		"gridImportText":  fmtEnergy(lang, m.Kpis.GridImportKwh),
		// Numeric twins for the count-up tween.
		"productionKwh":  m.Kpis.ProductionKwh,
		"consumptionKwh": m.Kpis.ConsumptionKwh,
		"batteryKwh":     m.Kpis.Soc / 100 * batteryCapacityKwh(m),
		"gridExportKwh":  m.Kpis.GridExportKwh,
		"gridImportKwh":  m.Kpis.GridImportKwh,
		"gridBalanceKwh": m.Kpis.GridExportKwh,
	}
	if l := connectedLive(m.Live); l != nil {
		kpis["socSubText"] = fmtInt(lang, l.Soc) + "% · " + T(lang, "common."+batteryState(l.BatteryPower))
	}
	signals["kpis"] = kpis

	kwhs := map[string]float64{}
	total := 0.0
	for _, in := range m.Invs {
		kwh := perInverterKwh(m.Series.Points, in.Key, untilMin(m))
		kwhs[in.Key] = kwh
		total += kwh
	}
	inv := map[string]any{}
	for i, in := range m.Invs {
		nowKw := inverterLiveKw(m, in.Key, i)
		share := 0.0
		if total > 0 {
			share = kwhs[in.Key] / total * 100
		} else if len(m.Invs) == 1 {
			share = 100
		}
		inv[in.Key] = map[string]any{
			"nowText":   fmtKwVal(lang, nowKw),
			"kwhText":   fmtEnergy(lang, kwhs[in.Key]),
			"shareText": fmtInt(lang, share),
			"sharePct":  share,
			"nowPct":    nowPct(in.Kwp, nowKw),
			"nowKw":     nowKw,
			"kwh":       kwhs[in.Key],
		}
	}
	signals["inv"] = inv

	// Señales de visibilidad del chart (port de los chips de DayChart) y del
	// conmutador curvas/barras.
	chart := map[string]any{"total": true, "consumo": true, "bateria": false, "mode": "line"}
	for _, in := range m.Invs {
		chart[in.Key] = false // por defecto solo Total + Consumo + Batería
	}
	signals["chart"] = chart
	return signals
}

// batteryConfigured reports whether the topology has an enabled battery, so
// the day chart offers its series chip even while the battery is idle.
func batteryConfigured(m dashboardModel) bool {
	if m.BatKwh > 0 {
		return true
	}
	for _, in := range m.Invs {
		if in.HasBattery {
			return true
		}
	}
	return false
}

// chartInvKeys replica el fallback de Dashboard.tsx: topología o solis/fox.
func chartInvKeys(m dashboardModel) ([]string, map[string]string) {
	if len(m.Invs) > 0 {
		keys := make([]string, 0, len(m.Invs))
		names := map[string]string{}
		for _, in := range m.Invs {
			keys = append(keys, in.Key)
			names[in.Key] = in.Name
		}
		return keys, names
	}
	return []string{"solis", "fox"}, map[string]string{"solis": "Solis", "fox": "Fox"}
}

// inverterLiveKw mirrors liveKw() in Dashboard.tsx.
func inverterLiveKw(m dashboardModel, key string, index int) float64 {
	if m.Live == nil {
		return 0
	}
	if len(m.Live.Inverters) > 0 {
		for _, inv := range m.Live.Inverters {
			if inv.Key == key {
				return inv.Kw
			}
		}
		return 0
	}
	switch key {
	case "solis":
		return m.Live.Solis
	case "fox":
		return m.Live.Fox
	}
	return 0
}

// nowPct is the load bar of InverterCard: now / kwp, clamped 0..100.
func nowPct(kwp, nowKw float64) float64 {
	if kwp <= 0 {
		return 0
	}
	pct := nowKw / kwp * 100
	if pct > 100 {
		pct = 100
	}
	return pct
}

// streamSignals composes the full signal tree of /ui/stream: the dashboard
// subtree plus the charger and car subtrees (ignored by pages without
// bindings).
func (u *UI) streamSignals(lang string, m dashboardModel) map[string]any {
	signals := dashboardSignals(lang, m)
	// chart.* is client UI state (series chips and line/bars mode): it is
	// seeded by the page's data-signals and must not be reset on every tick.
	delete(signals, "chart")
	if chg := u.chargerSignals(lang); chg != nil {
		signals["chg"] = chg
	}
	if byd := u.bydStreamSignals(lang); byd != nil {
		signals["byd"] = byd
	}
	return signals
}

// handleStream serves GET /ui/stream: a Datastar SSE stream that patches the
// dashboard signals on every hub broadcast (throttled to 1s in the hub).
func (u *UI) handleStream(w http.ResponseWriter, r *http.Request) {
	if u.Hub == nil || u.Solar == nil || u.HA == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ch := u.Hub.SubscribeDatastar()
	if ch == nil {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	defer u.Hub.UnsubscribeDatastar(ch)

	lang := u.signalLang(r)
	gen := datastar.NewSSE(w, r)

	// Estado inicial: señales completas antes del primer tick del hub.
	if err := gen.MarshalAndPatchSignals(u.streamSignals(lang, u.buildDashboard(newPalette()))); err != nil {
		return
	}

	lastBuckets := -1
	flusher, _ := w.(http.Flusher)
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case payload := <-ch:
			live, err := decodeLivePayload(payload)
			if err != nil {
				continue
			}
			m := u.buildDashboard(newPalette())
			m.Live = live
			m.Kpis = IntegrateSeries(m.Series.Points, untilMin(m), liveSoc(live))
			if uerr := gen.MarshalAndPatchSignals(u.streamSignals(lang, m)); uerr != nil {
				return
			}
			// Nuevo bucket de 5 min → refresca la curva (fragmento SVG).
			if len(m.Series.Points) != lastBuckets {
				lastBuckets = len(m.Series.Points)
				ik, in := chartInvKeys(m)
				chart, chartBattery := buildDashboardDayCharts(lang, "", m.Series.Points, untilMin(m), ik, in)
				d := dashboardView{
					pageProps:    pageProps{Lang: lang},
					Chart:        chart,
					ChartBattery: chartBattery,
					Bars:         buildDashboardBarsChart(lang, m.Series.Points, newPalette()),
				}
				if perr := gen.PatchElementTempl(dayChartBody(d), datastar.WithSelectorID("day-chart"), datastar.WithModeInner()); perr != nil {
					return
				}
			}
		case <-heartbeat.C:
			// Comentario SSE: mantiene viva la conexión tras proxies sin tocar señales.
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

// decodeLivePayload extracts the LiveData from the hub's JSON payload.
func decodeLivePayload(payload []byte) (*solar.LiveData, error) {
	var wrapper struct {
		Type string         `json:"type"`
		Data solar.LiveData `json:"data"`
	}
	if err := json.Unmarshal(payload, &wrapper); err != nil {
		return nil, err
	}
	return &wrapper.Data, nil
}

// batteryFlowText / gridFlowText are the flow-node value texts.
func batteryFlowText(lang string, l *solar.LiveData) string {
	switch {
	case l.BatteryPower > 0.05:
		return fmtKwVal(lang, l.BatteryPower) + " kW"
	case l.BatteryPower < -0.05:
		return fmtKwVal(lang, -l.BatteryPower) + " kW"
	}
	return T(lang, "common.idle")
}

func gridFlowText(lang string, l *solar.LiveData) string {
	if l.Grid == nil {
		return "—"
	}
	if *l.Grid < -0.05 {
		return fmtKwVal(lang, -*l.Grid) + " kW ↑"
	}
	if *l.Grid > 0.05 {
		return fmtKwVal(lang, *l.Grid) + " kW ↓"
	}
	return "0 W"
}
