package extensions

import (
	"errors"
	"math"
	"testing"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/ha"
	"helios-server/internal/install"
)

func counterExt(t *testing.T) (*Ext, *db.DB, *fakeHA) {
	t.Helper()
	d := testDB(t)
	store := NewStore()
	cfg := GenericExtensions
	cfg.Enabled = true
	cfg.CarCharger.Enabled = true
	cfg.CarCharger.Chargers = []Charger{{
		Key: "main", PowerID: "sensor.pot", PowerUnit: UnitKW,
		EnergyTotalID: "sensor.total", EnergyDivisor: 1,
	}}
	store.Set(cfg)
	f := newFake()
	f.set("sensor.pot", "0")
	return New(store, d, install.NewStore()), d, f
}

func dayOffset(days int) string {
	return time.Now().AddDate(0, 0, days).Format("2006-01-02")
}

func counterRow(days, hour, minute int, state string) ha.HistoryRow {
	n := time.Now()
	at := time.Date(n.Year(), n.Month(), n.Day()+days, hour, minute, 0, 0, time.Local)
	return ha.HistoryRow{State: state, LastChanged: at.Format(time.RFC3339)}
}

func setBase(t *testing.T, d *db.DB, day, total string) {
	t.Helper()
	if err := d.KVSet(counterKey("main"), `{"date":"`+day+`","total":`+total+`}`); err != nil {
		t.Fatal(err)
	}
}

func dailyRows(t *testing.T, d *db.DB, from, to int) {
	t.Helper()
	for i := from; i <= to; i++ {
		if err := d.UpsertDaily(db.DailyRow{Date: dayOffset(i), ProductionKwh: floatPtr(10), ConsumptionKwh: floatPtr(10)}); err != nil {
			t.Fatal(err)
		}
	}
}

func wantKwh(t *testing.T, d *db.DB, want map[int]float64) {
	t.Helper()
	rows, err := d.ChargerHistoryRange("2000-01-01", "2100-01-01", "main")
	if err != nil {
		t.Fatal(err)
	}
	got, sum, wantSum := map[string]float64{}, 0.0, 0.0
	for _, r := range rows {
		if r.Kwh != nil {
			got[r.Date] = *r.Kwh
			sum += *r.Kwh
		}
	}
	for day, kwh := range want {
		wantSum += kwh
		if math.Abs(got[dayOffset(day)]-kwh) > 0.001 {
			t.Errorf("day %d = %v, want %v", day, got[dayOffset(day)], kwh)
		}
	}
	if math.Abs(sum-wantSum) > 0.001 {
		t.Errorf("total = %v, want %v (%v)", sum, wantSum, got)
	}
}

// stoppedFixture: parado desde hace tres días; cargó 12 y 8 kWh mientras tanto.
func stoppedFixture(t *testing.T) (*Ext, *db.DB, *fakeHA) {
	t.Helper()
	e, d, f := counterExt(t)
	setBase(t, d, dayOffset(-3), "1000")
	dailyRows(t, d, -3, 0)
	if err := d.AddChargerKwh(dayOffset(-3), "main", 1, 0); err != nil {
		t.Fatal(err)
	}
	f.history["sensor.total"] = []ha.HistoryRow{
		counterRow(-3, 10, 0, "1000"),
		counterRow(-2, 1, 0, "1000"), counterRow(-2, 5, 0, "1012"),
		counterRow(-1, 1, 0, "1012"), counterRow(-1, 5, 0, "1020"),
	}
	f.set("sensor.total", "1020")
	return e, d, f
}

func TestStoppedDaysCountOnce(t *testing.T) {
	want := map[int]float64{-3: 1, -2: 12, -1: 8, 0: 0}
	t.Run("backfill first", func(t *testing.T) {
		e, d, f := stoppedFixture(t)
		e.BackfillChargerHistory(f)
		e.AccumulateChargerDaily(f)
		wantKwh(t, d, want)
	})
	t.Run("accumulator first", func(t *testing.T) {
		e, d, f := stoppedFixture(t)
		e.AccumulateChargerDaily(f)
		e.BackfillChargerHistory(f)
		e.AccumulateChargerDaily(f)
		wantKwh(t, d, want)
	})
}

// Lo cargado hoy antes de arrancar lo escribe el relleno o el acumulador, no ambos.
func TestTodayBeforeStartCountsOnce(t *testing.T) {
	for _, base := range []bool{true, false} {
		for _, dailyToday := range []bool{true, false} {
			e, d, f := counterExt(t)
			if base {
				setBase(t, d, dayOffset(-1), "1000")
			}
			dailyRows(t, d, -1, -1)
			if dailyToday {
				dailyRows(t, d, 0, 0)
			}
			f.history["sensor.total"] = []ha.HistoryRow{
				counterRow(-1, 10, 0, "1000"),
				counterRow(0, 0, 0, "1000"), counterRow(0, 0, 0, "1007"),
			}
			f.set("sensor.total", "1007")
			e.BackfillChargerHistory(f)
			e.AccumulateChargerDaily(f)
			f.set("sensor.total", "1009")
			e.AccumulateChargerDaily(f)
			t.Logf("base=%v dailyToday=%v", base, dailyToday)
			wantKwh(t, d, map[int]float64{-1: 0, 0: 9})
		}
	}
}

type failingHistoryHA struct{ *fakeHA }

func (failingHistoryHA) HistoryDuringPeriod(string, string, string) ([]ha.HistoryRow, error) {
	return nil, errors.New("not ready")
}

// Si el historial falla se espera, pero no para siempre.
func TestStoppedDaysWaitForHistory(t *testing.T) {
	e, d, f := stoppedFixture(t)
	down := failingHistoryHA{f}
	for i := 0; i < chargerGapTicks; i++ {
		e.AccumulateChargerDaily(down)
	}
	wantKwh(t, d, map[int]float64{-3: 1})
	e.AccumulateChargerDaily(down)
	wantKwh(t, d, map[int]float64{-3: 1, 0: 20})
}

func TestCounterBlipIsNotAReset(t *testing.T) {
	e, d, f := counterExt(t)
	for _, s := range []string{"30", "0", "0", "30", "31"} {
		f.set("sensor.total", s)
		e.AccumulateChargerDaily(f)
	}
	wantKwh(t, d, map[int]float64{0: 1})
}

func TestCounterResetKeepsEnergyWhileConfirming(t *testing.T) {
	e, d, f := counterExt(t)
	for _, s := range []string{"30", "0", "1", "2", "3"} {
		f.set("sensor.total", s)
		e.AccumulateChargerDaily(f)
	}
	wantKwh(t, d, map[int]float64{0: 3})
}

func TestDailyDeltasIgnoreBlip(t *testing.T) {
	day := func(h, m int, state string) HistoryPoint {
		r := counterRow(-1, h, m, state)
		return HistoryPoint{State: r.State, LastChanged: r.LastChanged}
	}
	blip := []HistoryPoint{day(8, 0, "30"), day(9, 0, "0"), day(9, 1, "30"), day(10, 0, "32")}
	if got := DailyDeltasFromHistory(blip, 1)[dayOffset(-1)]; got != 2 {
		t.Errorf("blip = %v, want 2", got)
	}
	reset := []HistoryPoint{day(8, 0, "5"), day(9, 0, "0"), day(9, 30, "4"), day(10, 0, "9")}
	if got := DailyDeltasFromHistory(reset, 1)[dayOffset(-1)]; got != 9 {
		t.Errorf("reset = %v, want 9", got)
	}
}
