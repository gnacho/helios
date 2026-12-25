package solar

import (
	"testing"

	"helios-server/internal/install"
)

// batteryWithDetails devuelve una topología con la batería habilitada y los
// tres IDs opcionales (#341) apuntando a entidades de prueba.
func batteryWithDetails(cycles, health, temp string) *Solar {
	s := newSolar()
	topo := s.Store.Get()
	topo.Batteries = []install.BatteryConfig{{
		Enabled: true, PowerID: "sensor.solis_bateria_potencia",
		StateID: "sensor.solis_bateria_estado", SocID: "sensor.solis_bateria_soc",
		CyclesID: cycles, HealthID: health, TemperatureID: temp,
	}}
	topo.Battery = topo.Batteries[0]
	s.Store.Set(topo)
	return s
}

func TestComputeLiveBatteryDetailEntities(t *testing.T) {
	f := newFake()
	f.set("sensor.solis_bateria_potencia", "0.5")
	f.set("sensor.solis_bateria_estado", "Cargando")
	f.set("sensor.solis_bateria_soc", "75")
	f.set("sensor.bat_cycles", "412")
	f.set("sensor.bat_soh", "97")
	f.set("sensor.bat_temp", "26.5")

	s := batteryWithDetails("sensor.bat_cycles", "sensor.bat_soh", "sensor.bat_temp")
	live := s.ComputeLive(f)

	if live.Cycles == nil || *live.Cycles != 412 {
		t.Fatalf("cycles = %v, esperado 412", live.Cycles)
	}
	if live.Health == nil || *live.Health != 97 {
		t.Fatalf("health = %v, esperado 97", live.Health)
	}
	if live.Temperature == nil || *live.Temperature != 26.5 {
		t.Fatalf("temperature = %v, esperado 26.5", live.Temperature)
	}
}

func TestComputeLiveBatteryDetailHidden(t *testing.T) {
	f := newFake()
	f.set("sensor.solis_bateria_potencia", "0.5")
	f.set("sensor.solis_bateria_estado", "Cargando")
	f.set("sensor.solis_bateria_soc", "75")
	f.set("sensor.bat_soh", "unavailable")

	s := batteryWithDetails("", "sensor.bat_soh", "")
	live := s.ComputeLive(f)

	if live.Cycles != nil || live.Temperature != nil {
		t.Fatalf("sin ID no debe haber lectura: cycles=%v temp=%v", live.Cycles, live.Temperature)
	}
	if live.Health != nil {
		t.Fatalf("estado unavailable debe ocultar la salud: %v", *live.Health)
	}
}

// The pack voltage reads like the other detail entities and stays nil
// without a sensor (#408).
func TestComputeLiveBatteryVoltage(t *testing.T) {
	f := newFake()
	f.set("sensor.solis_bateria_soc", "75")
	f.set("sensor.bat_volt", "52.3")
	s := batteryWithDetails("", "", "")
	if live := s.ComputeLive(f); live.Voltage != nil {
		t.Fatalf("voltage = %v sin sensor, esperado nil", *live.Voltage)
	}
	topo := s.Store.Get()
	topo.Batteries[0].VoltageID = "sensor.bat_volt"
	topo.Battery = topo.Batteries[0]
	s.Store.Set(topo)
	if live := s.ComputeLive(f); live.Voltage == nil || *live.Voltage != 52.3 {
		t.Fatalf("voltage = %v, esperado 52.3", live.Voltage)
	}
	f.set("sensor.bat_volt", "unavailable")
	if live := s.ComputeLive(f); live.Voltage != nil {
		t.Fatalf("voltage = %v con la entidad caída, esperado nil", *live.Voltage)
	}
}
