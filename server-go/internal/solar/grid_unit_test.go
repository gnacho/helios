package solar

import (
	"testing"

	"helios-server/internal/install"
)

func sp(s string) *string { return &s }

// #237: un sensor de red en vatios multiplicaba el balance entero por 1000.
func TestReadGridConvierteWatiosDeclarados(t *testing.T) {
	f := newFake()
	f.set("sensor.red_w", "2481")

	g := install.GridConfig{Mode: "sensor", SensorID: sp("sensor.red_w"), PowerUnit: install.UnitW}
	grid, down := readGrid(g, f)
	if down {
		t.Fatal("no debería estar caída")
	}
	if grid != 2.481 {
		t.Fatalf("grid = %v (esperado 2.481 kW)", grid)
	}
}

func TestReadGridRespetaKilovatiosDeclarados(t *testing.T) {
	f := newFake()
	f.set("sensor.red_kw", "2.481")

	g := install.GridConfig{Mode: "sensor", SensorID: sp("sensor.red_kw"), PowerUnit: install.UnitKW}
	if grid, _ := readGrid(g, f); grid != 2.481 {
		t.Fatalf("grid = %v (esperado 2.481)", grid)
	}
}

// Sin unidad configurada se usa la que publica Home Assistant.
func TestReadGridDetectaUnidadDelSensor(t *testing.T) {
	f := newFake()
	f.set("sensor.red_w", "2481")
	f.setAttrs("sensor.red_w", map[string]any{"unit_of_measurement": "W"})

	g := install.GridConfig{Mode: "sensor", SensorID: sp("sensor.red_w")}
	if grid, _ := readGrid(g, f); grid != 2.481 {
		t.Fatalf("grid = %v (esperado 2.481 kW por la unidad del sensor)", grid)
	}

	// Con unidad desconocida se deja tal cual (comportamiento anterior).
	f2 := newFake()
	f2.set("sensor.red", "2.481")
	f2.setAttrs("sensor.red", map[string]any{"unit_of_measurement": "kW"})
	if grid, _ := readGrid(install.GridConfig{Mode: "sensor", SensorID: sp("sensor.red")}, f2); grid != 2.481 {
		t.Fatalf("grid = %v (esperado 2.481)", grid)
	}
}

func TestReadGridImportExportConvierteWatios(t *testing.T) {
	f := newFake()
	f.set("sensor.imp_w", "1500")
	f.set("sensor.exp_w", "0")

	g := install.GridConfig{Mode: "sensor", ImportID: sp("sensor.imp_w"), ExportID: sp("sensor.exp_w"), PowerUnit: install.UnitW}
	if grid, _ := readGrid(g, f); grid != 1.5 {
		t.Fatalf("import en W: grid = %v (esperado 1.5)", grid)
	}

	// Vertido: mismo factor y signo negativo.
	f.set("sensor.imp_w", "0")
	f.set("sensor.exp_w", "2500")
	if grid, _ := readGrid(g, f); grid != -2.5 {
		t.Fatalf("export en W: grid = %v (esperado -2.5)", grid)
	}
}

// El balance completo no se infla con un sensor en vatios.
func TestHouseConsumptionConRedEnWatios(t *testing.T) {
	f := newFake()
	f.set("sensor.solis_potencia_actual", "1.2")
	f.set("sensor.red_w", "2481")
	f.set("sun.sun", "above_horizon")
	f.setAttrs("sun.sun", map[string]any{"elevation": float64(20)})

	topo := install.Topology{
		Inverters: []install.Inverter{{Key: "solis", PowerID: "sensor.solis_potencia_actual", PowerUnit: install.UnitKW}},
		Grid:      install.GridConfig{Mode: "sensor", SensorID: sp("sensor.red_w"), PowerUnit: install.UnitW},
		Sun:       "sun.sun",
	}
	p := ReadLivePower(topo, f)
	if p.Grid != 2.481 {
		t.Fatalf("grid = %v (esperado 2.481 kW)", p.Grid)
	}
	hc := p.HouseConsumption(0, false)
	if !hc.OK || hc.Kw < 3.6 || hc.Kw > 3.7 {
		t.Fatalf("consumo = %v (esperado ~3.68 kW, producción 1.2 + red 2.481)", hc.Kw)
	}
}
