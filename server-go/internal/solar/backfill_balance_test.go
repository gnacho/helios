package solar

import (
	"strconv"
	"testing"

	"helios-server/internal/ha"
	"helios-server/internal/install"
)

func consumptionOn(t *testing.T, topo install.Topology, stats ha.Stats, date string) *float64 {
	t.Helper()
	d := testDB(t)
	store := install.NewStore()
	store.Set(topo)
	s := New(store, d)
	f := newCounting()
	f.stats = stats
	if _, err := s.BackfillHistory(f); err != nil {
		t.Fatalf("backfill: %v", err)
	}
	row, err := d.DailyRowByDate(date)
	if err != nil || row == nil {
		t.Fatalf("fila %s: %v", date, err)
	}
	return row.ConsumptionKwh
}

func show(p *float64) string {
	if p == nil {
		return "NULL"
	}
	return strconv.FormatFloat(*p, 'f', 2, 64)
}

func twoDays(a, b float64) []ha.StatsRow {
	return []ha.StatsRow{
		dayRow("2026-10-20T00:00:00Z", floatPtr(a), nil),
		dayRow("2026-10-21T00:00:00Z", floatPtr(b), nil),
	}
}

// twoDaysState feeds a counter read by state, which is how consumption
// meters are accumulated; twoDays feeds the sum.
func twoDaysState(a, b float64) []ha.StatsRow {
	return []ha.StatsRow{
		dayRow("2026-10-20T00:00:00Z", nil, floatPtr(a)),
		dayRow("2026-10-21T00:00:00Z", nil, floatPtr(b)),
	}
}

// Measured on a real installation (#368): on 2025-09-01 the only balance term
// with a statistic was the battery charge, which read 0, while grid import,
// grid export and discharge were configured and did not exist yet. The
// reconstruction derived consumption = production = 27.5 kWh and stored it as
// measured. With the grid unknown there is no consumption to derive.
func TestAnIncompleteBalanceDoesNotBecomeAConsumption(t *testing.T) {
	topo := install.NewStore().Get()
	topo.Consumption.EnergyIDs = nil

	got := consumptionOn(t, topo, ha.Stats{
		"sensor.energia_solis_diaria_um":      twoDays(10, 25),
		"sensor.energia_bateria_carga_diaria": twoDays(3, 3),
	}, "2026-10-21")

	if got != nil {
		t.Fatalf("consumo = %v con la red desconocida: un balance con huecos no es un consumo", *got)
	}
}

// The meters measure; a balance with holes does not. Taking the larger of the
// two let the hole win: production with nothing subtracted beats a meter that
// only covers part of the house.
func TestMetersAreNotOverriddenByAnIncompleteBalance(t *testing.T) {
	topo := install.NewStore().Get()
	topo.Consumption.EnergyIDs = []string{"sensor.medidor_a"}

	got := consumptionOn(t, topo, ha.Stats{
		"sensor.energia_solis_diaria_um":      twoDays(10, 25),
		"sensor.energia_bateria_carga_diaria": twoDays(3, 3),
		"sensor.medidor_a":                    twoDaysState(100, 106),
	}, "2026-10-21")

	if got == nil || *got != 6 {
		t.Fatalf("consumo = %v, esperado 6 (lo que marca el medidor, no producción 15 sin restar nada)", show(got))
	}
}

// What #298 fixed has to keep working: an installation without a battery has
// no charge or discharge to know, so those terms are real zeros and a complete
// grid balance is enough.
func TestABalanceWithoutABatteryIsStillComplete(t *testing.T) {
	topo := install.NewStore().Get()
	topo.Consumption.EnergyIDs = nil
	topo.Energy.BatChargeID = ""
	topo.Energy.BatDischargeID = ""

	got := consumptionOn(t, topo, ha.Stats{
		"sensor.energia_solis_diaria_um":     twoDays(10, 25),
		"sensor.energia_red_importada_solis": twoDays(2, 6),
		"sensor.energia_red_exportada_solis": twoDays(1, 2),
	}, "2026-10-21")

	// producción 15 + importada 4 - exportada 1 = 18
	if got == nil || *got != 18 {
		t.Fatalf("consumo = %v, esperado 18: sin batería configurada el balance de red está completo", show(got))
	}
}

// And with the meters present and the balance complete, the larger of the two
// still wins, as before: meters that miss a circuit undercount, and a complete
// balance does not.
func TestACompleteBalanceStillCorrectsMetersThatMissACircuit(t *testing.T) {
	topo := install.NewStore().Get()
	topo.Consumption.EnergyIDs = []string{"sensor.medidor_a"}
	topo.Energy.BatChargeID = ""
	topo.Energy.BatDischargeID = ""

	got := consumptionOn(t, topo, ha.Stats{
		"sensor.energia_solis_diaria_um":     twoDays(10, 25),
		"sensor.energia_red_importada_solis": twoDays(2, 6),
		"sensor.energia_red_exportada_solis": twoDays(1, 2),
		"sensor.medidor_a":                   twoDaysState(100, 106),
	}, "2026-10-21")

	if got == nil || *got != 18 {
		t.Fatalf("consumo = %v, esperado 18 (balance completo por encima del medidor parcial)", show(got))
	}
}
