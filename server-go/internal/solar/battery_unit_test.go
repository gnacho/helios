package solar

import (
	"testing"

	"helios-server/internal/ha"
	"helios-server/internal/install"
)

func batteryTopo(unit install.PowerUnit) *Solar {
	store := install.NewStore()
	topo := install.GenericTopology
	topo.Batteries = []install.BatteryConfig{{
		Enabled:        true,
		PowerID:        "sensor.bat_potencia",
		PowerUnit:      unit,
		StateID:        "sensor.bat_estado",
		SocID:          "sensor.bat_soc",
		CapacityKwh:    20,
		ChargingStates: []string{"charging"},
	}}
	topo.Battery = topo.Batteries[0]
	store.Set(topo)
	return New(store, nil)
}

// Sensor de batería en vatios: el flujo de energía lo mostraba como kW (x1000).
// Sin unidad declarada se usa la que publica Home Assistant, igual que la red.
func TestLiveBatteryPowerDetectaWatiosDelSensor(t *testing.T) {
	f := newFake()
	f.set("sensor.bat_potencia", "55")
	f.setAttrs("sensor.bat_potencia", map[string]any{"unit_of_measurement": "W"})
	f.set("sensor.bat_estado", "charging")
	f.set("sensor.bat_soc", "100")
	f.set("sun.sun", "above_horizon")
	f.setAttrs("sun.sun", map[string]any{"elevation": float64(30)})

	live := batteryTopo("").ComputeLive(f)
	if live.BatteryPower != 0.055 {
		t.Fatalf("batteryPower = %v (esperado 0.055 kW)", live.BatteryPower)
	}
}

func TestLiveBatteryPowerUnidadDeclarada(t *testing.T) {
	f := newFake()
	f.set("sensor.bat_potencia", "55")
	f.set("sensor.bat_estado", "charging")
	f.set("sensor.bat_soc", "100")
	f.set("sun.sun", "above_horizon")
	f.setAttrs("sun.sun", map[string]any{"elevation": float64(30)})

	if live := batteryTopo(install.UnitW).ComputeLive(f); live.BatteryPower != 0.055 {
		t.Fatalf("batteryPower con W = %v (esperado 0.055 kW)", live.BatteryPower)
	}

	f2 := newFake()
	f2.set("sensor.bat_potencia", "0.055")
	f2.set("sensor.bat_estado", "charging")
	f2.set("sensor.bat_soc", "100")
	f2.set("sun.sun", "above_horizon")
	f2.setAttrs("sun.sun", map[string]any{"elevation": float64(30)})
	if live := batteryTopo(install.UnitKW).ComputeLive(f2); live.BatteryPower != 0.055 {
		t.Fatalf("batteryPower con kW = %v (esperado 0.055 kW)", live.BatteryPower)
	}
}

// La serie diaria debe usar la misma unidad automática que el cálculo en vivo:
// una batería en W sin powerUnit configurado guardaba ±500 kW (#425).
func TestDaySeriesBatteryAutoUnitW(t *testing.T) {
	f := newFake()
	f.set("sensor.bat_potencia", "0")
	f.setAttrs("sensor.bat_potencia", map[string]any{"unit_of_measurement": "W"})
	f.set("sensor.bat_soc", "50")
	f.stats = ha.Stats{
		"sensor.bat_potencia": {statsRow(720, 500)},
		"sensor.bat_soc":      {statsRow(715, 40), statsRow(720, 50)},
	}

	s := batteryTopo("")
	res, err := s.getDaySeriesUncached(f, "2026-10-22")
	if err != nil {
		t.Fatalf("day series: %v", err)
	}
	if len(res.Points) != 2 {
		t.Fatalf("points = %d (esperado 2)", len(res.Points))
	}
	if got := res.Points[1].BatteryPower; got != 0.5 {
		t.Fatalf("batteryPower = %v (esperado 0.5 kW, no 500)", got)
	}
}

func TestBatteryBucketConvierteWatios(t *testing.T) {
	prev := 40.0
	prevSocs := []*float64{&prev}
	b := map[string]float64{"sensor.bat_potencia": 500, "sensor.bat_soc": 50}

	wBats := []install.BatteryConfig{{Enabled: true, PowerID: "sensor.bat_potencia", PowerUnit: install.UnitW, SocID: "sensor.bat_soc", CapacityKwh: 20}}
	if power, _ := batteryBucket(wBats, b, prevSocs, nil, nil); power != 0.5 {
		t.Fatalf("batteryBucket con W = %v (esperado 0.5 kW)", power)
	}

	prev = 40.0
	prevSocs = []*float64{&prev}
	kb := map[string]float64{"sensor.bat_potencia": 0.5, "sensor.bat_soc": 50}
	kwBats := []install.BatteryConfig{{Enabled: true, PowerID: "sensor.bat_potencia", SocID: "sensor.bat_soc", CapacityKwh: 20}}
	if power, _ := batteryBucket(kwBats, kb, prevSocs, nil, nil); power != 0.5 {
		t.Fatalf("batteryBucket sin unidad = %v (esperado 0.5 kW)", power)
	}
}
