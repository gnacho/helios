package extensions

import (
	"strings"
	"testing"

	"helios-server/internal/db"
)

func TestSuspectChargerDays(t *testing.T) {
	house := func(v float64) *float64 { return &v }
	days := []db.ChargerDay{
		// Parada de dos días contada otra vez a la vuelta.
		{Date: "2026-03-28", Charger: "a", Kwh: 12, HouseKwh: house(40)},
		{Date: "2026-03-30", Charger: "a", Kwh: 8, HouseKwh: house(40)},
		{Date: "2026-03-31", Charger: "a", Kwh: 20.04, HouseKwh: house(40)},
		// Consumo en reposo del cargador.
		{Date: "2026-04-10", Charger: "a", Kwh: 0.04, HouseKwh: house(30)},
		{Date: "2026-04-11", Charger: "a", Kwh: 0.05, HouseKwh: house(30)},
		// Cargas normales.
		{Date: "2026-05-01", Charger: "a", Kwh: 7, HouseKwh: house(30)},
		{Date: "2026-05-02", Charger: "a", Kwh: 9, HouseKwh: house(30)},
		// Sin balance no hay con qué comparar.
		{Date: "2026-06-01", Charger: "a", Kwh: 60},
		// Otro cargador no cuenta para la suma, pero sí para el total de la casa.
		{Date: "2026-05-03", Charger: "b", Kwh: 16, HouseKwh: house(30)},
		{Date: "2026-07-01", Charger: "a", Kwh: 15, HouseKwh: house(28)},
		{Date: "2026-07-01", Charger: "b", Kwh: 14, HouseKwh: house(28)},
	}
	var got []string
	for _, s := range SuspectChargerDays(days) {
		got = append(got, s.Date+s.Charger)
	}
	if want := "2026-03-31a 2026-07-01a 2026-07-01b"; strings.Join(got, " ") != want {
		t.Errorf("got %v, want %s", got, want)
	}
}
