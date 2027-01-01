package extensions

import (
	"testing"

	"helios-server/internal/ha"
)

// giveUp deja al acumulador esperar al histórico hasta que suma a hoy.
func giveUp(e *Ext, h HA) {
	for i := 0; i <= chargerGapTicks; i++ {
		e.AccumulateChargerDaily(h)
	}
}

func TestLateHistoryMovesTheEnergy(t *testing.T) {
	want := map[int]float64{-3: 1, -2: 12, -1: 8, 0: 0}

	t.Run("after a restart", func(t *testing.T) {
		e, d, f := stoppedFixture(t)
		giveUp(e, failingHistoryHA{f})
		wantKwh(t, d, map[int]float64{-3: 1, 0: 20})
		e = New(e.Store, d, e.Inst)
		e.BackfillChargerHistory(f)
		e.AccumulateChargerDaily(f)
		wantKwh(t, d, want)
	})

	t.Run("without a restart", func(t *testing.T) {
		e, d, f := stoppedFixture(t)
		giveUp(e, failingHistoryHA{f})
		if n := e.SettleProvisional(failingHistoryHA{f}); n != 0 {
			t.Fatalf("wrote %d days without history", n)
		}
		wantKwh(t, d, map[int]float64{-3: 1, 0: 20})
		e.SettleProvisional(f)
		e.SettleProvisional(f)
		wantKwh(t, d, want)
	})

	t.Run("energy of today stays", func(t *testing.T) {
		e, d, f := stoppedFixture(t)
		f.set("sensor.total", "1023")
		giveUp(e, failingHistoryHA{f})
		f.set("sensor.total", "1025")
		e.AccumulateChargerDaily(f)
		wantKwh(t, d, map[int]float64{-3: 1, 0: 25})
		e.SettleProvisional(f)
		wantKwh(t, d, map[int]float64{-3: 1, -2: 12, -1: 8, 0: 5})
	})
}

// El día de la base puede no tener fila: lo cargado antes de la base no se sumó
// a hoy, así que tampoco sale de hoy.
func TestLateHistoryOnTheBaseDay(t *testing.T) {
	e, d, f := counterExt(t)
	setBase(t, d, dayOffset(-1), "1004")
	dailyRows(t, d, -1, 0)
	f.history["sensor.total"] = []ha.HistoryRow{
		counterRow(-1, 1, 0, "1000"), counterRow(-1, 3, 0, "1004"), counterRow(-1, 5, 0, "1010"),
	}
	f.set("sensor.total", "1012")
	giveUp(e, failingHistoryHA{f})
	wantKwh(t, d, map[int]float64{0: 8})
	e.SettleProvisional(f)
	wantKwh(t, d, map[int]float64{-1: 10, 0: 2})
}

// Relleno a medias: ayer aún no está consolidado. Su energía no puede pasar a
// hoy en el siguiente tick y volver a contar cuando se escriba ayer.
func TestPartialBackfillWaitsForYesterday(t *testing.T) {
	for _, late := range []bool{false, true} {
		e, d, f := counterExt(t)
		setBase(t, d, dayOffset(-3), "1000")
		dailyRows(t, d, -3, -2)
		if err := d.AddChargerKwh(dayOffset(-3), "main", 1, 0); err != nil {
			t.Fatal(err)
		}
		_, _, src := stoppedFixture(t)
		f.history = src.history
		f.set("sensor.total", "1020")
		e.AccumulateChargerDaily(f)
		e.AccumulateChargerDaily(f)
		wantKwh(t, d, map[int]float64{-3: 1, -2: 12})
		if late {
			giveUp(e, f)
			wantKwh(t, d, map[int]float64{-3: 1, -2: 12, 0: 8})
		}
		dailyRows(t, d, -1, 0)
		e.AccumulateChargerDaily(f)
		e.SettleProvisional(f)
		e.BackfillChargerHistory(f)
		wantKwh(t, d, map[int]float64{-3: 1, -2: 12, -1: 8, 0: 0})
	}
}

func TestMovedEnergyTakesItsSolarShare(t *testing.T) {
	e, d, _ := counterExt(t)
	if err := d.AddChargerKwh(todayStr(), "main", 5, 5); err != nil {
		t.Fatal(err)
	}
	pv := 10.0
	if err := e.addProvisional("main", dayOffset(-2), 0, 20, &pv); err != nil {
		t.Fatal(err)
	}
	for _, day := range []struct {
		n   int
		kwh float64
	}{{-2, 8}, {-1, 12}} {
		if err := e.writeBackfilledDay("main", dayOffset(day.n), day.kwh, nil, day.kwh); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := d.ChargerHistoryRange(todayStr(), todayStr(), "main")
	if err != nil || len(rows) != 1 || *rows[0].Kwh != 5 || rows[0].PvKwh == nil || *rows[0].PvKwh != 5 {
		t.Fatalf("today = %+v (%v), want 5 kWh, 5 solar", rows, err)
	}
	if left := e.readProvisional("main"); len(left) != 0 {
		t.Errorf("still pending: %+v", left)
	}
}
