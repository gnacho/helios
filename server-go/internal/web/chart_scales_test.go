package web

import (
	"strings"
	"testing"

	"helios-server/internal/db"
	"helios-server/internal/solar"
)

func tickLabels(ticks []chartTick) string {
	var out []string
	for _, t := range ticks {
		out = append(out, t.Label)
	}
	return strings.Join(out, " ")
}

func TestDayChartLabelsMatchTheStep(t *testing.T) {
	for peak, want := range map[float64]string{
		1.3: "0 0,25 0,50 0,75 1 1,25 1,50",
		13:  "0 2,5 5 7,5 10 12,5 15",
		4:   "0 1 2 3 4",
	} {
		m := BuildDayChartNoBattery("es", []solar.DayPoint{{T: 720, Production: peak}}, 1435, nil, nil)
		if got := tickLabels(m.TicksY); got != want {
			t.Errorf("peak %v: labels %q, want %q", peak, got, want)
		}
	}
}

// A gap in the data must not split the filled area: only the last run would
// reach the baseline, and the rest would fill a wedge.
func TestAreaPathIsOneShapeOverGaps(t *testing.T) {
	path := areaPath([]cpoint{{0, 10}, {4, 10}, {80, 10}, {84, 10}}, 100)
	if n := strings.Count(path, "M"); n != 1 {
		t.Fatalf("area split in %d shapes: %s", n, path)
	}
}

func TestWeekBalanceGrowsWithTheBattery(t *testing.T) {
	day := func(kwh float64) []db.DailyRow {
		return []db.DailyRow{{Date: "2026-12-30", BatteryChargedKwh: &kwh, BatteryDischargedKwh: &kwh}}
	}
	m := buildWeekBalance("es", day(14), Palette{})
	if y := m.Days[0].CargaY; y < weekTop {
		t.Errorf("bar starts at %v, above the plot", y)
	}
	if got := tickLabels(m.TicksY); got != "0 4 8 12 16" {
		t.Errorf("labels %q", got)
	}
	if got := tickLabels(buildWeekBalance("es", day(3), Palette{}).TicksY); got != "0 2 4 6 8" {
		t.Errorf("small battery: labels %q", got)
	}
}

func TestHistoryDayChartGrowsWithThePeak(t *testing.T) {
	chart := func(kw float64) histDayChartModel {
		return buildHistoryDayChart("es", []solar.DayPoint{{T: 720, Consumption: kw}}, 0, false, Palette{})
	}
	if got := tickLabels(chart(9.4).TicksY); got != "0 2 4 6 8 10" {
		t.Errorf("labels %q", got)
	}
	if strings.Contains(chart(9.4).ConsLine, "-") {
		t.Errorf("curve above the plot: %s", chart(9.4).ConsLine)
	}
	if got := tickLabels(chart(3).TicksY); got != "0 1 2 3 4 5 6 7" {
		t.Errorf("small peak: labels %q", got)
	}
}
