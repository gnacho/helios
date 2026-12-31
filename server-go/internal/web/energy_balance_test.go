package web

import (
	"strings"
	"testing"

	"helios-server/internal/solar"
)

func TestBuildEnergyBalanceHourly(t *testing.T) {
	pal := newPalette()
	points := []solar.DayPoint{
		{T: 10 * 60, Grid: f(1.2), BatteryPower: 0},  // 10:00, import 0.1 kWh
		{T: 11 * 60, Grid: f(-2.4), BatteryPower: 0}, // 11:00, export 0.2 kWh
		{T: 12 * 60, Grid: f(0), BatteryPower: 3},    // 12:00, charge 0.25 kWh
		{T: 13 * 60, Grid: f(0), BatteryPower: -1.2}, // 13:00, discharge 0.1 kWh
		{T: 14 * 60, Grid: nil, BatteryPower: 0},     // sin red: no aporta
	}
	m := BuildEnergyBalance("es", points, pal)
	if !m.HasData {
		t.Fatal("debería tener datos")
	}
	if len(m.Bars) != 4 {
		t.Fatalf("bars = %d (esperado 4)", len(m.Bars))
	}
	if len(m.Legend) != 4 {
		t.Fatalf("legend = %d", len(m.Legend))
	}
	wantTotals := []string{"0,1", "0,2", "0,2", "0,1"}
	for i, want := range wantTotals {
		if m.Legend[i].TotalText != want {
			t.Errorf("total %d = %q (esperado %q)", i, m.Legend[i].TotalText, want)
		}
	}
	if len(m.Hover) != 24 {
		t.Fatalf("hover = %d (esperado 24 horas)", len(m.Hover))
	}
	if len(m.TicksY) == 0 || len(m.TicksX) != 8 {
		t.Fatalf("ticks y/x = %d/%d", len(m.TicksY), len(m.TicksX))
	}
	// Los cuatro colores semánticos, en orden: compra, vertido, batería, solar.
	colors := []string{pal.RedCompra, pal.RedVertido, pal.Bateria, pal.Solar}
	for i, c := range colors {
		if m.Legend[i].Color != c {
			t.Errorf("color %d = %q (esperado %q)", i, m.Legend[i].Color, c)
		}
	}
}

func TestBuildEnergyBalanceEmpty(t *testing.T) {
	m := BuildEnergyBalance("es", []solar.DayPoint{{T: 0, Production: 1}}, newPalette())
	if m.HasData || len(m.Bars) != 0 {
		t.Fatalf("sin red ni batería no hay gráfica: %+v", m)
	}
	var b strings.Builder
	if err := energyBalanceSection(dashboardView{pageProps: pageProps{Lang: "es"}}, m).Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Sin datos de red ni batería para hoy") {
		t.Fatal("falta el estado vacío honesto")
	}
}

func TestEnergyBalanceSectionRendersLegendAndBars(t *testing.T) {
	pal := newPalette()
	m := BuildEnergyBalance("es", []solar.DayPoint{
		{T: 600, Grid: f(1.2)}, {T: 660, Grid: f(-2.4)},
		{T: 720, BatteryPower: 3}, {T: 780, BatteryPower: -1.2},
	}, pal)
	var b strings.Builder
	if err := energyBalanceSection(dashboardView{pageProps: pageProps{Lang: "es"}}, m).Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{"Balance energético de hoy", "Importada", "Exportada", "Carga batería", "Descarga batería", `id="energy-chart"`, "<svg"} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %q", want)
		}
	}
	if got := strings.Count(html, `id="energy-chart"`); got != 1 {
		t.Fatalf("id energy-chart aparece %d veces", got)
	}
}

func TestEnergyScale(t *testing.T) {
	cases := []struct {
		max, yMax, step float64
		dec             int
	}{
		{0.03, 0.1, 0.1, 1},
		{1.2, 1.5, 0.5, 1},
		{3.4, 4, 1, 0},
		{12, 15, 5, 0},
	}
	for _, c := range cases {
		y, s, d := energyScale(c.max)
		if y != c.yMax || s != c.step || d != c.dec {
			t.Errorf("energyScale(%v) = %v/%v/%d (esperado %v/%v/%d)", c.max, y, s, d, c.yMax, c.step, c.dec)
		}
	}
}
