package web

import (
	"testing"

	"helios-server/internal/install"
)

// El aviso sale solo en el inversor leído como acumulado cuyo contador de
// histórico se pone a cero cada día (#483).
func TestDailyCountersNote(t *testing.T) {
	topo := install.Topology{Inverters: []install.Inverter{
		{EnergyID: "hoy", DeepIDs: []string{"total"}, EnergyAcc: install.AccState},
		{EnergyID: "hoy", EnergyAcc: install.AccState},
		{EnergyID: "hoy", EnergyAcc: install.AccSum},
		{DeepIDs: []string{"hoy"}},
	}}
	got := dailyCounters(topo, func(id string) bool { return id == "hoy" })
	if len(got) != 2 || !got[1] || !got[3] {
		t.Fatalf("avisos = %v (esperado 1 y 3)", got)
	}
}
