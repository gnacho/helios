package solar

import (
	"testing"

	"helios-server/internal/ha"
	"helios-server/internal/install"
)

// Un sensor con signo publica la descarga en negativo. La curva la perdía y se
// quedaba solo con la carga.
func TestDaySeriesSignedBattery(t *testing.T) {
	cases := []struct {
		name string
		rows []float64
		want []float64
	}{
		{"positivo al cargar", []float64{0, 1300, 1500, 0, -1800, -2000, -900}, []float64{0, 1.3, 1.5, 0, -1.8, -2, -0.9}},
		{"positivo al descargar", []float64{0, -1300, -1500, 0, 1800, 2000, 900}, []float64{0, 1.3, 1.5, 0, -1.8, -2, -0.9}},
		{"sin signo", []float64{0, 1300, 1500, 0, 1800, 2000, 900}, []float64{0, 1.3, 1.5, 0, -1.8, -2, -0.9}},
	}
	socs := []float64{40, 50, 60, 60, 50, 40, 35}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var pow, soc []ha.StatsRow
			for i, v := range c.rows {
				pow = append(pow, statsRow(600+i*5, v))
				soc = append(soc, statsRow(600+i*5, socs[i]))
			}
			res := batteryTopo(install.UnitW).BuildDaySeries(ha.Stats{"sensor.bat_potencia": pow, "sensor.bat_soc": soc}, "2026-10-22", nil)
			if len(res.Points) != len(c.want) {
				t.Fatalf("points = %d (esperado %d)", len(res.Points), len(c.want))
			}
			for i, p := range res.Points {
				if p.BatteryPower != c.want[i] {
					t.Errorf("punto %d = %v (esperado %v)", i, p.BatteryPower, c.want[i])
				}
			}
		})
	}
}

// Un sensor con signo no depende del SOC: con la batería en el mismo porcentaje
// dos buckets seguidos la potencia sigue contando.
func TestDaySeriesSignedBatteryFlatSoc(t *testing.T) {
	res := batteryTopo(install.UnitW).BuildDaySeries(ha.Stats{
		"sensor.bat_potencia": {statsRow(600, -1000), statsRow(605, -1000), statsRow(610, -1000)},
		"sensor.bat_soc":      {statsRow(600, 50), statsRow(605, 48), statsRow(610, 48)},
	}, "2026-10-22", nil)
	for i, p := range res.Points {
		if p.BatteryPower != -1 {
			t.Errorf("punto %d = %v (esperado -1)", i, p.BatteryPower)
		}
	}
}

// En vivo el sentido lo da la entidad de estado: un sensor con signo no puede
// darle la vuelta.
func TestLiveSignedBattery(t *testing.T) {
	for _, c := range []struct {
		raw, state string
		want       float64
	}{
		{"-1800", "discharging", -1.8},
		{"1800", "discharging", -1.8},
		{"1300", "charging", 1.3},
		{"-1300", "charging", 1.3},
	} {
		f := newFake()
		f.set("sensor.bat_potencia", c.raw)
		f.set("sensor.bat_estado", c.state)
		f.set("sensor.bat_soc", "60")
		s := batteryTopo(install.UnitW)
		topo := s.Store.Get()
		topo.Batteries[0].DischargingStates = []string{"discharging"}
		s.Store.Set(topo)
		if got := s.ComputeLive(f).BatteryPower; got != c.want {
			t.Errorf("%s %s = %v (esperado %v)", c.raw, c.state, got, c.want)
		}
	}
}
