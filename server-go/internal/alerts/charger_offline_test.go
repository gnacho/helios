package alerts

import (
	"testing"
	"time"

	"helios-server/internal/extensions"
)

// TestChargerOfflineMidSessionDoesNotFinish: si el cargador desaparece de la
// red a mitad de una sesión programada, sus entidades se quedan sin estado y
// "no carga" es indistinguible de "ha terminado". El motor ya tiene el dato que
// los separa (DeviceOffline), así que no debe anunciar el fin ni, cuando el
// aparato vuelva con el timer aún corriendo, repetir el aviso de inicio.
func TestChargerOfflineMidSessionDoesNotFinish(t *testing.T) {
	e, f, rec := newEngine(t, LiveSnapshot{})
	charger := extensions.Charger{
		Key: "main", Name: "Pared",
		PowerID:         "sensor.p",
		ScheduleArmID:   "input_boolean.coche_programado",
		ScheduleTimerID: "timer.coche_carga",
	}
	e.ChargersFn = func() []extensions.Charger { return []extensions.Charger{charger} }

	// Sesión programada en marcha: un aviso de inicio.
	f.set("sensor.p", "1.5")
	f.set("input_boolean.coche_programado", "on")
	f.set("timer.coche_carga", "active")
	f.setAttrs("timer.coche_carga", map[string]any{
		"finishes_at": time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
	})
	e.Tick()
	if got := rec.list(); len(got) != 1 || got[0] != "carga_inicio" {
		t.Fatalf("esperaba [carga_inicio], hay: %v", got)
	}

	// Se cae la WiFi del cargador: su única entidad queda sin dato.
	f.set("sensor.p", "unavailable")
	e.Tick()
	if got := rec.list(); len(got) != 1 {
		t.Fatalf("un cargador caído no ha terminado de cargar, avisó: %v", got)
	}

	// Vuelve con el timer todavía en marcha: sigue siendo la misma sesión.
	f.set("sensor.p", "1.5")
	e.Tick()
	if got := rec.list(); len(got) != 1 {
		t.Fatalf("la misma sesión no debe volver a avisar del inicio: %v", got)
	}

	// Y cuando acaba de verdad, un único carga_fin.
	f.set("sensor.p", "0")
	f.set("timer.coche_carga", "idle")
	f.set("input_boolean.coche_programado", "off")
	e.Tick()
	got := rec.list()
	if len(got) != 2 || got[1] != "carga_fin" {
		t.Fatalf("esperaba [carga_inicio carga_fin], hay: %v", got)
	}
}
