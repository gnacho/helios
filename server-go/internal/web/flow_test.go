package web

import (
	"strings"
	"testing"

	"helios-server/internal/solar"
)

// TestFlowHomeColor covers the four sources of the home node: the color follows
// the dominant supply (solar, battery, grid import) and falls back to the faint
// grey when nothing is feeding the house.
func TestFlowHomeColor(t *testing.T) {
	cons := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		live solar.LiveData
		want string
	}{
		{
			name: "fv dominante",
			live: solar.LiveData{Production: 3, Consumption: cons(0.5), BatteryPower: 0, Grid: cons(0)},
			want: "var(--c-solar)",
		},
		{
			name: "batería dominante",
			live: solar.LiveData{Production: 0.1, Consumption: cons(0.5), BatteryPower: -2, Grid: cons(0)},
			want: "var(--c-bateria)",
		},
		{
			name: "red dominante",
			live: solar.LiveData{Production: 0, Consumption: cons(0.5), BatteryPower: 0, Grid: cons(1.2)},
			want: "var(--c-red-compra)",
		},
		{
			name: "sin aportes",
			live: solar.LiveData{Production: 0, Consumption: cons(0), BatteryPower: 0, Grid: cons(0)},
			want: "var(--text-faint)",
		},
	}
	for _, c := range cases {
		live := c.live
		m := buildFlow("es", &live)
		if m.HomeColor != c.want {
			t.Fatalf("%s: HomeColor = %q (esperado %q)", c.name, m.HomeColor, c.want)
		}
	}
}

// Without live data the flow's battery node does not know its state: a dash
// instead of "idle", same as the grid (#338).
func TestFlowBatteryTextWithoutLive(t *testing.T) {
	m := buildFlow("es", nil)
	if m.BatteryText != "—" {
		t.Fatalf("BatteryText sin live = %q, esperado guion", m.BatteryText)
	}
	if m.GridText != "—" {
		t.Fatalf("GridText sin live = %q, esperado guion", m.GridText)
	}
}

// TestFlowUpdatesLive: the dashboard flow binds its arrows, battery percentage
// and icon and the node values to the live signals, so they follow the SSE
// stream instead of waiting for a refresh. The hub board (Static) stays clean:
// it has no $live signals and a binding would blank its texts.
func TestFlowUpdatesLive(t *testing.T) {
	cons := 1.2
	live := &solar.LiveData{Production: 2.4, Consumption: &cons, BatteryPower: -0.8, Grid: func() *float64 { v := 0.4; return &v }(), Soc: 42, Connected: true}
	m := buildFlow("es", live)
	var b strings.Builder
	if err := flowSVG(dashboardView{pageProps: pageProps{Lang: "es"}, LiveConnected: true, ProductionText: "2,4", ConsumptionText: "1,2"}, m).Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	svg := b.String()
	for _, want := range []string{
		`data-show="$live.flowFvHome"`,
		`data-show="!$live.flowFvHome"`,
		`data-show="$live.flowBatHome"`,
		`data-show="$live.flowGridHome"`,
		`data-text="$live.socPctText"`,
		`data-show="$live.batCharging"`,
		`data-show="!$live.batCharging && $live.soc <= 20"`,
		`data-text="$live.flowFvText"`,
		`data-text="$live.flowHomeText"`,
	} {
		escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(want)
		if !strings.Contains(svg, escaped) {
			t.Errorf("falta %s en el flujo vivo", escaped)
		}
	}
	if strings.Contains(svg, `display: none`) == false {
		t.Error("los elementos inactivos deben pintarse ocultos hasta que llegue la primera señal")
	}

	m.Static = true
	b.Reset()
	if err := flowSVG(dashboardView{pageProps: pageProps{Lang: "es"}}, m).Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "$live.") || strings.Contains(b.String(), "data-show") {
		t.Error("el flujo estático (tablero del hub) no debe enlazar señales $live")
	}
}

// TestDashboardFlowSignals: the signals carry the active edges, the battery
// percentage and icon state and the node texts the flow binds to.
func TestDashboardFlowSignals(t *testing.T) {
	cons := 1.2
	grid := 0.4
	live := &solar.LiveData{Production: 2.4, Consumption: &cons, BatteryPower: -0.8, Grid: &grid, Soc: 42, Connected: true, At: 600}
	s := dashboardSignals("es", dashboardModel{Live: live, Invs: nil})
	lv := s["live"].(map[string]any)
	if lv["socPctText"] != "42%" {
		t.Errorf("socPctText = %v", lv["socPctText"])
	}
	if lv["batCharging"] != false {
		t.Errorf("batCharging = %v con descarga", lv["batCharging"])
	}
	if lv["flowBatHome"] != true || lv["flowGridHome"] != true || lv["flowFvBattery"] != false {
		t.Errorf("flechas activas: %v %v %v", lv["flowBatHome"], lv["flowGridHome"], lv["flowFvBattery"])
	}
	if lv["flowHomeText"] != "1,20 kW" || lv["flowFvText"] != "2,40 kW" {
		t.Errorf("textos del flujo: %q %q", lv["flowHomeText"], lv["flowFvText"])
	}
	live.BatteryPower = 0.9
	s = dashboardSignals("es", dashboardModel{Live: live})
	if s["live"].(map[string]any)["batCharging"] != true {
		t.Error("batCharging debe ser true cargando")
	}
}
