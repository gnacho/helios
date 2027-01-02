package solar

import (
	"testing"
	"time"

	"helios-server/internal/ha"
	"helios-server/internal/install"
)

// counterRows monta filas diarias de HA desde el 20-oct con state y sum.
func counterRows(first int, state, sum []float64) []ha.StatsRow {
	rows := make([]ha.StatsRow, len(state))
	for i := range state {
		rows[i] = ha.StatsRow{
			Start: ha.FlexTime{Time: time.Date(2026, 10, first+i, 0, 0, 0, 0, time.Local)},
			State: &state[i], Sum: &sum[i],
		}
	}
	return rows
}

func dailyProduction(t *testing.T, rows []ha.StatsRow, start int) (*Solar, map[string]float64) {
	t.Helper()
	store := install.NewStore()
	topo := install.GenericTopology
	topo.Inverters = []install.Inverter{{
		Key: "inv1", Name: "Inverter", EnergyAcc: install.AccState, EnergyCap: 100,
		EnergyID: "sensor.hoy",
	}}
	store.Set(topo)
	s := New(store, nil)
	f := newFake()
	f.stats = ha.Stats{"sensor.hoy": rows}
	out, err := s.computeDailyRows(f, time.Date(2026, 10, start, 0, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, r := range out {
		if r.ProductionKwh != nil {
			got[r.Date] = *r.ProductionKwh
		}
	}
	return s, got
}

// Un contador que se pone a cero cada noche guardaba la resta entre dos días
// (6,2 - 5,6 = 0,6) en vez de la energía del día (#483).
func TestDailyResetCounterKeepsItsOwnValue(t *testing.T) {
	s, got := dailyProduction(t, counterRows(20,
		[]float64{5.3, 5.6, 6.2, 5.2, 0},
		[]float64{1313, 1318.6, 1324.8, 1330, 1330}), 20)
	want := map[string]float64{"2026-10-20": 5.3, "2026-10-21": 5.6, "2026-10-22": 6.2, "2026-10-23": 5.2, "2026-10-24": 0}
	for d, v := range want {
		if g, ok := got[d]; !ok || g != v {
			t.Errorf("%s = %v, %v (esperado %v)", d, g, ok, v)
		}
	}
	if !s.ResetsDaily("sensor.hoy") {
		t.Error("el contador no queda marcado como diario")
	}
}

// Con el reloj del inversor adelantado el contador vuelve a cero antes de
// medianoche y el día acaba en 0: la energía sale de la suma.
func TestDailyResetCounterBeforeMidnight(t *testing.T) {
	_, got := dailyProduction(t, counterRows(20,
		[]float64{5, 0, 6, 0, 0},
		[]float64{105, 112, 118, 122, 127}), 21)
	want := map[string]float64{"2026-10-21": 7, "2026-10-22": 6, "2026-10-23": 4, "2026-10-24": 5}
	for d, v := range want {
		if got[d] != v {
			t.Errorf("%s = %v (esperado %v)", d, got[d], v)
		}
	}
}

// Un contador diario sin filas un día no reparte nada: ese día no hay dato.
func TestDailyResetCounterDoesNotSpreadGaps(t *testing.T) {
	rows := counterRows(20, []float64{5, 6, 7, 4, 5}, []float64{105, 111, 118, 122, 127})
	rows = append(rows[:2], rows[3:]...)
	_, got := dailyProduction(t, rows, 20)
	if v, ok := got["2026-10-22"]; ok {
		t.Errorf("el día sin filas tiene %v", v)
	}
	if got["2026-10-23"] != 4 || got["2026-10-24"] != 5 {
		t.Errorf("tras el hueco = %v", got)
	}
}

// El acumulado de por vida sigue restando, también recién estrenado.
func TestLifetimeCounterStillUsesDifferences(t *testing.T) {
	for name, state := range map[string][]float64{
		"veterano": {7838, 7844, 7850, 7861},
		"nuevo":    {0, 6, 12, 23},
	} {
		s, got := dailyProduction(t, counterRows(20, state, []float64{0, 6, 12, 23}), 21)
		if got["2026-10-21"] != 6 || got["2026-10-22"] != 6 || got["2026-10-23"] != 11 {
			t.Errorf("%s = %v", name, got)
		}
		if s.ResetsDaily("sensor.hoy") {
			t.Errorf("%s: marcado como diario", name)
		}
	}
}
