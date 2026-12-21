package install

import "testing"

// Hasta 1.8.0 los topes diarios estaban cableados en 100/25/12/12 kWh y
// truncaban días reales: medido en una instalación con batería de 15 kWh, 7
// días quedaron clavados en 12.00 kWh cargados y 2 días en 100.00 de consumo.
// Los defectos tienen que estar por encima de cualquier instalación doméstica.
func TestDefaultDailyCapsDoNotTruncateRealDays(t *testing.T) {
	casos := []struct {
		nombre string
		def    float64
		real   float64
	}{
		{"carga de una batería de 15 kWh con un ciclo completo", DefaultCapBatCharge, 15},
		{"descarga de una batería de 15 kWh", DefaultCapBatDischarge, 15},
		{"vertido de un día de verano", DefaultCapGridExport, 40},
		{"importación de un día de invierno con bomba de calor", DefaultCapGridImport, 99},
		{"consumo de una casa con coche eléctrico", DefaultCapConsumption, 120},
	}
	for _, c := range casos {
		if c.def <= c.real {
			t.Errorf("%s: %.0f kWh no cabe bajo el tope por defecto de %.0f", c.nombre, c.real, c.def)
		}
	}
}

// El tope configurado manda sobre el defecto, y 0 (campo vacío en el
// formulario) significa "usa el defecto" en vez de "sin tope".
func TestCapOrDefault(t *testing.T) {
	if got := CapOrDefault(0, 42); got != 42 {
		t.Fatalf("0 debe caer al defecto, dio %v", got)
	}
	if got := CapOrDefault(7, 42); got != 7 {
		t.Fatalf("el tope configurado manda, dio %v", got)
	}
}

// Las fuentes diarias toman el tope de la configuración.
func TestDeepSourcesUseConfiguredCaps(t *testing.T) {
	topo := Topology{
		Battery: BatteryConfig{Enabled: true},
		Energy: EnergyConfig{
			GridImportID:   "sensor.imp",
			GridExportID:   "sensor.exp",
			BatChargeID:    "sensor.bc",
			BatDischargeID: "sensor.bd",
			GridExportCap:  60,
		},
		Consumption: ConsumptionConfig{EnergyIDs: []string{"sensor.cons"}},
	}
	srcs := DeepSourcesFor(topo)

	if got := srcs["gridExport"].Cap; got != 60 {
		t.Fatalf("gridExport debe usar el tope configurado: %v", got)
	}
	if got := srcs["batCharge"].Cap; got != DefaultCapBatCharge {
		t.Fatalf("batCharge sin configurar debe usar el defecto %v, dio %v", DefaultCapBatCharge, got)
	}
	if got := srcs["consumption"].Cap; got != DefaultCapConsumption {
		t.Fatalf("consumption sin configurar debe usar el defecto %v, dio %v", DefaultCapConsumption, got)
	}
}
