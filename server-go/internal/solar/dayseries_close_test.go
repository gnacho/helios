package solar

import (
	"encoding/json"
	"testing"
	"time"

	"helios-server/internal/ha"
	"helios-server/internal/install"
)

// La curva que se guardó al mirar el día en curso acaba en la última visita.
// Con el día cerrado hay que completarla, sin perder nada si HA ya no la tiene.
func TestBackfillDaySeriesCompletesThePartialDay(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day()-2, 0, 0, 0, 0, time.Local)
	key := dateKey(day)
	if err := d.UpsertDaily(dbRow(key)); err != nil {
		t.Fatal(err)
	}
	store := func(n int, at time.Time) {
		t.Helper()
		raw, _ := json.Marshal(make([]DayPoint, n))
		if err := d.UpsertDaySeries(key, string(raw), false, "live", at.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	points := func() int {
		t.Helper()
		row, err := d.GetDaySeriesRow(key)
		if err != nil || row == nil {
			t.Fatalf("sin curva: %v", err)
		}
		var pts []DayPoint
		if err := json.Unmarshal([]byte(row.PointsJSON), &pts); err != nil {
			t.Fatal(err)
		}
		return len(pts)
	}
	var rows []ha.StatsRow
	for m := 0; m < 24*60; m += 5 {
		rows = append(rows, ha.StatsRow{Start: ha.FlexTime{Time: day.Add(time.Duration(m) * time.Minute)}, Mean: floatPtr(1)})
	}
	full := ha.Stats{"sensor.solis_potencia_actual": rows}

	store(200, day.Add(17*time.Hour))
	f.stats = full
	s.BackfillDaySeries(f, ha.Stats{})
	if n := points(); n < 270 {
		t.Fatalf("la curva sigue a medias: %d puntos", n)
	}

	store(200, day.Add(17*time.Hour))
	f.stats = ha.Stats{"sensor.solis_potencia_actual": rows[:10]}
	s.BackfillDaySeries(f, ha.Stats{})
	if n := points(); n != 200 {
		t.Fatalf("se perdió la curva guardada: %d puntos", n)
	}
}

// El día que se atrasa la hora hay dos 02:00: la segunda no puede llevarse la
// energía de la hora entera.
func TestBuildDaySeriesRepeatedHour(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Skip(err)
	}
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })

	s := New(install.NewStore(), nil)
	start := time.Date(2026, 10, 25, 0, 0, 0, 0, loc)
	stats := ha.Stats{}
	for i := 0; i < 25*12; i++ {
		at := ha.FlexTime{Time: start.Add(time.Duration(i) * 5 * time.Minute)}
		// 0,05 kWh cada 5 minutos: 0,6 kW constantes.
		stats["sensor.consumo_total_diario"] = append(stats["sensor.consumo_total_diario"], ha.StatsRow{Start: at, Sum: floatPtr(float64(i) * 0.05)})
		stats["sensor.solis_potencia_actual"] = append(stats["sensor.solis_potencia_actual"], ha.StatsRow{Start: at, Mean: floatPtr(1)})
	}
	for _, p := range s.BuildDaySeries(stats, "2026-10-25", nil).Points {
		if p.Consumption > 0.61 {
			t.Fatalf("%s: %v kW con un consumo constante de 0,6", p.Label, p.Consumption)
		}
	}
}
