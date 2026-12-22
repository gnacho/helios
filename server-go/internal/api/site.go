package api

import (
	"math"
	"net/http"
	"time"

	"helios-server/internal/hub"
	"helios-server/internal/solar"
	"helios-server/internal/update"
)

// handleSiteSummary serves the contract a hub uses to paint one installation.
// It is additive: the UI and the rest of the API do not change. It works from
// the database alone for closed days, so a hub still gets figures when Home
// Assistant is down.
func (s *Server) handleSiteSummary(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.BuildSummary())
}

// BuildSummary assembles the contract. The handler and the push sender share
// it, so a hub sees the same figures however they reach it.
func (s *Server) BuildSummary() hub.Summary {
	today := solar.TodayStr()
	return hub.Summary{
		Contract:    hub.Contract,
		GeneratedAt: time.Now().Format(time.RFC3339),
		Site: hub.SiteInfo{
			Name:    s.installName(),
			Version: summaryVersion(),
		},
		// Windows end yesterday, which is the rule the rest of the app already
		// states at history_stats.go: full days and weeks end yesterday. Ending
		// them today put a day with no consolidated row inside every window, so
		// a hub reported 22,9 kWh for the week where the history page of the
		// same installation said 28,7 (#334).
		Windows: map[string]hub.Window{
			"7":  s.buildWindow(previousDay(today), 7),
			"30": s.buildWindow(previousDay(today), 30),
		},
		Today: s.buildToday(today),
		Live:  s.buildLive(),
	}
}

func summaryVersion() string {
	if build := update.CurrentID(); build != "" {
		return build
	}
	return appVersion
}

func (s *Server) installName() string {
	if s.DB == nil {
		return ""
	}
	name, _ := s.DB.KVGet("installName")
	return name
}

// buildToday prefers the consolidated row (a closed day, or the row written by
// the backfill) and falls back to the live computation, which needs Home
// Assistant. When neither is available the day is null instead of zeros.
func (s *Server) buildToday(date string) *hub.Day {
	if s.DB != nil {
		if row, err := s.DB.DailyRowByDate(date); err == nil && row != nil {
			d := hub.Day{
				Date:                 row.Date,
				ProductionKwh:        val(row.ProductionKwh),
				ConsumptionKwh:       val(row.ConsumptionKwh),
				GridImportKwh:        val(row.GridImportKwh),
				GridExportKwh:        val(row.GridExportKwh),
				BatteryChargedKwh:    val(row.BatteryChargedKwh),
				BatteryDischargedKwh: val(row.BatteryDischargedKwh),
			}
			auto, autosuf := solar.DayPercentages(
				d.ProductionKwh, d.ConsumptionKwh, d.GridImportKwh, d.GridExportKwh,
			)
			d.AutoconsumoPct, d.AutosuficienciaPct = round1(auto), round1(autosuf)
			return &d
		}
	}
	if s.Solar == nil || s.HA == nil {
		return nil
	}
	// Camino ligero: sin pedir la serie del día (el hub no pinta la curva) y
	// sin precios. Es lo que GetKpis resta, y cabe en el timeout del hub.
	baseline, err := s.Solar.EnsureConsumptionBaseline(s.HA)
	if err != nil {
		baseline = nil
	}
	k := s.Solar.ComputeTodayKpis(s.HA, s.Solar.ConsumptionTodayFromCounters(s.HA, baseline))
	d := hub.Day{
		Date:                 date,
		ProductionKwh:        round2(k.ProductionKwh),
		ConsumptionKwh:       round2(k.ConsumptionKwh),
		GridImportKwh:        round2(k.GridImportKwh),
		GridExportKwh:        round2(k.GridExportKwh),
		BatteryChargedKwh:    round2(k.BatteryChargedKwh),
		BatteryDischargedKwh: round2(k.BatteryDischargedKwh),
	}
	auto, autosuf := solar.DayPercentages(
		d.ProductionKwh, d.ConsumptionKwh, d.GridImportKwh, d.GridExportKwh,
	)
	d.AutoconsumoPct, d.AutosuficienciaPct = round1(auto), round1(autosuf)
	return &d
}

func (s *Server) buildLive() *hub.Live {
	if s.Solar == nil || s.HA == nil {
		return nil
	}
	live := s.Solar.ComputeLive(s.HA)
	return &hub.Live{
		ProductionKw:   round2(live.Production),
		ConsumptionKw:  roundPtr(live.Consumption),
		GridKw:         roundPtr(live.Grid),
		BatteryKw:      round2(live.BatteryPower),
		Soc:            round1(live.Soc),
		BatteryStatus:  live.BatteryStatus,
		InverterOnline: live.InverterOnline,
		HaOnline:       s.HA.IsConnected(),
		At:             live.Ts,
	}
}

// previousDay returns the day before the given one, or the input unchanged when
// it cannot be parsed, so a malformed date degrades into the old behaviour
// instead of emptying the windows.
func previousDay(day string) string {
	d, err := time.ParseInLocation("2006-01-02", day, time.Local)
	if err != nil {
		return day
	}
	return d.AddDate(0, 0, -1).Format("2006-01-02")
}

// buildWindow sums the consolidated rows of the last N days, ending on the day
// it is given, which BuildSummary makes yesterday. Missing days are counted,
// not invented: the hub needs to know how much of the window is real.
func (s *Server) buildWindow(today string, days int) hub.Window {
	end, err := time.ParseInLocation("2006-01-02", today, time.Local)
	if err != nil {
		return hub.Window{To: today, Daily: []hub.Point{}}
	}
	start := end.AddDate(0, 0, -(days - 1))
	out := hub.Window{
		From:  start.Format("2006-01-02"),
		To:    end.Format("2006-01-02"),
		Daily: []hub.Point{},
	}
	if s.DB == nil {
		return out
	}
	rows, err := s.DB.DailyRange(out.From, out.To, days, 0)
	if err != nil {
		return out
	}
	for _, row := range rows {
		prod := val(row.ProductionKwh)
		cons := val(row.ConsumptionKwh)
		out.ProductionKwh += prod
		out.ConsumptionKwh += cons
		out.GridImportKwh += val(row.GridImportKwh)
		out.GridExportKwh += val(row.GridExportKwh)
		out.DaysWithData++
		out.Daily = append(out.Daily, hub.Point{
			Date: row.Date, ProductionKwh: prod, ConsumptionKwh: cons,
		})
	}
	out.ProductionKwh = round2(out.ProductionKwh)
	out.ConsumptionKwh = round2(out.ConsumptionKwh)
	out.GridImportKwh = round2(out.GridImportKwh)
	out.GridExportKwh = round2(out.GridExportKwh)
	return out
}

func val(v *float64) float64 {
	if v == nil {
		return 0
	}
	return round2(*v)
}

func roundPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := round2(*v)
	return &r
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
