package solar

import (
	"testing"

	"helios-server/internal/ha"
	"helios-server/internal/install"
)

// Sin contadores de pinzas configurados, la consolidación tiraba el consumo
// derivado del balance (produccion + importada - exportada - carga + descarga) y
// guardaba el día con 0. La ruta de hoy hace lo contrario con los mismos datos,
// así que el mismo día pasaba de 18 kWh a 0 al consolidarse, con la
// autosuficiencia a 0 % y un informe diario que decía "Consumo 0 kWh".
func TestConsolidationDerivesConsumptionWithoutClampCounters(t *testing.T) {
	d := testDB(t)
	store := install.NewStore()
	topo := store.Get()
	// Instalación sin pinzas de consumo: el instalador lo permite.
	topo.Consumption.EnergyIDs = nil
	store.Set(topo)

	s := New(store, d)
	f := newCounting()
	f.stats = ha.Stats{
		"sensor.energia_solis_diaria_um": {
			dayRow("2026-10-20T00:00:00Z", floatPtr(10), nil),
			dayRow("2026-10-21T00:00:00Z", floatPtr(25), nil),
		},
		"sensor.energia_red_importada_solis": {
			dayRow("2026-10-20T00:00:00Z", floatPtr(2), nil),
			dayRow("2026-10-21T00:00:00Z", floatPtr(6), nil),
		},
		"sensor.energia_red_exportada_solis": {
			dayRow("2026-10-20T00:00:00Z", floatPtr(1), nil),
			dayRow("2026-10-21T00:00:00Z", floatPtr(2), nil),
		},
		"sensor.energia_bateria_carga_diaria": {
			dayRow("2026-10-20T00:00:00Z", floatPtr(1), nil),
			dayRow("2026-10-21T00:00:00Z", floatPtr(3), nil),
		},
		"sensor.energia_bateria_descarga_diaria": {
			dayRow("2026-10-20T00:00:00Z", floatPtr(1), nil),
			dayRow("2026-10-21T00:00:00Z", floatPtr(2), nil),
		},
	}

	if _, err := s.BackfillHistory(f); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	row, err := d.DailyRowByDate("2026-10-21")
	if err != nil || row == nil {
		t.Fatalf("fila 21: %v", err)
	}
	if row.ConsumptionKwh == nil {
		t.Fatal("consumo sin guardar")
	}
	// produccion 15 + importada 4 - exportada 1 - carga 2 + descarga 1 = 17
	if *row.ConsumptionKwh != 17 {
		t.Fatalf("consumo consolidado = %v, esperado 17 (el balance es calculable sin pinzas)", *row.ConsumptionKwh)
	}
}

// Without consumption meters and without grid or battery, consolidation stored
// consumption as 0, which the UI read as "this house consumed nothing". The
// house was not being measured: the column must be NULL, not 0 (#340).
func TestConsolidationStoresNullWithoutSource(t *testing.T) {
	d := testDB(t)
	store := install.NewStore()
	topo := store.Get()
	// An installation that only measures production: no consumption meters, no
	// grid, no battery. Consumption is not derivable from production alone.
	topo.Consumption.EnergyIDs = nil
	topo.Energy.GridImportID = ""
	topo.Energy.GridExportID = ""
	topo.Energy.BatChargeID = ""
	topo.Energy.BatDischargeID = ""
	store.Set(topo)

	s := New(store, d)
	f := newCounting()
	f.stats = ha.Stats{
		"sensor.energia_solis_diaria_um": {
			dayRow("2026-10-20T00:00:00Z", floatPtr(10), nil),
			dayRow("2026-10-21T00:00:00Z", floatPtr(25), nil),
		},
	}

	if _, err := s.BackfillHistory(f); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	row, err := d.DailyRowByDate("2026-10-21")
	if err != nil || row == nil {
		t.Fatalf("fila 21: %v", err)
	}
	if row.ConsumptionKwh != nil {
		t.Fatalf("consumo sin fuente = %v, esperado NULL", *row.ConsumptionKwh)
	}
	if row.GridImportKwh != nil {
		t.Fatalf("grid_import sin fuente = %v, esperado NULL", *row.GridImportKwh)
	}
	if row.ProductionKwh == nil || *row.ProductionKwh != 15 {
		t.Fatalf("producción = %v, esperado 15 (sí hay fuente)", row.ProductionKwh)
	}
}

// A configured counter that measures zero (a day with no export) must stay
// zero, not become NULL: telling "no source" apart from "the source read zero"
// is the whole point of the fix (#340).
func TestConsolidationKeepsZeroWhenSourceReadsZero(t *testing.T) {
	d := testDB(t)
	store := install.NewStore()
	topo := store.Get()
	topo.Consumption.EnergyIDs = nil
	store.Set(topo)

	s := New(store, d)
	f := newCounting()
	// The export counter exists and does not move between the two days: the
	// source produced data but the day value is a genuine zero (no export).
	f.stats = ha.Stats{
		"sensor.energia_solis_diaria_um": {
			dayRow("2026-10-20T00:00:00Z", floatPtr(10), nil),
			dayRow("2026-10-21T00:00:00Z", floatPtr(25), nil),
		},
		"sensor.energia_red_exportada_solis": {
			dayRow("2026-10-20T00:00:00Z", floatPtr(4), nil),
			dayRow("2026-10-21T00:00:00Z", floatPtr(4), nil),
		},
	}

	if _, err := s.BackfillHistory(f); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	row, err := d.DailyRowByDate("2026-10-21")
	if err != nil || row == nil {
		t.Fatalf("fila 21: %v", err)
	}
	if row.GridExportKwh == nil || *row.GridExportKwh != 0 {
		t.Fatalf("grid_export con fuente que lee 0 = %v, esperado 0 (no NULL)", row.GridExportKwh)
	}
}
