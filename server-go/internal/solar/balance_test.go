package solar

import (
	"testing"

	"helios-server/internal/install"
)

// TestReadLivePowerAvailability covers #346: an inverter whose power entity is
// unavailable/unknown used to be indistinguishable from one producing zero at
// night, because ReadLivePower always wrote a number. The Available flag must
// keep the two apart: a zero reading is a reading, a missing entity is not.
func TestReadLivePowerAvailability(t *testing.T) {
	topo := func() install.Topology {
		tp := install.GenericTopology
		tp.Inverters = []install.Inverter{
			{Key: "solis", Name: "Solis", PowerID: "sensor.solis_power"},
			{Key: "fox", Name: "Fox", PowerID: "sensor.fox_power"},
		}
		tp.Grid = install.GridConfig{}
		return tp
	}

	t.Run("unavailable no es lectura", func(t *testing.T) {
		f := newFake()
		f.set("sensor.solis_power", "unavailable")
		f.set("sensor.fox_power", "0")
		p := ReadLivePower(topo(), f)
		if len(p.Inverters) != 2 {
			t.Fatalf("inverters = %d", len(p.Inverters))
		}
		if p.Inverters[0].Available {
			t.Fatal("unavailable debería ser no disponible")
		}
		if !p.Inverters[1].Available {
			t.Fatal("una lectura a cero de noche sigue siendo lectura")
		}
	})

	t.Run("cero de noche sigue siendo lectura", func(t *testing.T) {
		f := newFake()
		f.set("sensor.solis_power", "0")
		f.set("sensor.fox_power", "0")
		p := ReadLivePower(topo(), f)
		for _, inv := range p.Inverters {
			if !inv.Available {
				t.Fatalf("%s debería estar disponible con lectura 0", inv.Key)
			}
		}
	})

	t.Run("entidad sin registrar no es lectura", func(t *testing.T) {
		f := newFake()
		f.set("sensor.solis_power", "0")
		p := ReadLivePower(topo(), f)
		if !p.Inverters[0].Available {
			t.Fatal("solis debería estar disponible")
		}
		if p.Inverters[1].Available {
			t.Fatal("fox sin entidad no debería estar disponible")
		}
	})
}
