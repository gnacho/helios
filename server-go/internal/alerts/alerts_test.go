package alerts

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/ha"
	"helios-server/internal/install"
	"helios-server/internal/push"
)

type fakeHA struct {
	states map[string]ha.EntityState
}

func newFake() *fakeHA {
	return &fakeHA{states: map[string]ha.EntityState{}}
}

func (f *fakeHA) set(id, state string) {
	f.states[id] = ha.EntityState{State: state, Attributes: map[string]any{}}
}

func (f *fakeHA) setAttrs(id string, attrs map[string]any) {
	st := f.states[id]
	st.Attributes = attrs
	f.states[id] = st
}

func (f *fakeHA) GetState(id string) (ha.EntityState, bool) {
	st, ok := f.states[id]
	return st, ok
}

func (f *fakeHA) IsConnected() bool { return true }

type recorder struct {
	mu     sync.Mutex
	events []string
	datos  []push.Datos
}

func (r *recorder) notify(tipo string, datos push.Datos, opts push.Options) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, tipo)
	r.datos = append(r.datos, datos)
}

func (r *recorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.events...)
}

func newEngine(t *testing.T, live LiveSnapshot) (*Engine, *fakeHA, *recorder) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	f := newFake()
	f.set("sun.sun", "above_horizon")
	f.setAttrs("sun.sun", map[string]any{"elevation": float64(30)})
	f.setAttrs("sensor.solis_scraper", map[string]any{
		"inverterOnline": float64(1),
		"lastUpdate":     time.Now().UTC().Format(time.RFC3339),
	})
	f.set("sensor.solis_potencia_actual", "2")
	f.set("sensor.almacen_pinza_power_b", "1")

	rec := &recorder{}
	e := New(d, f, install.NewStore(), rec.notify)
	e.LiveFn = func(HA) LiveSnapshot { return live }
	return e, f, rec
}

func TestInversorOfflineNeedsTwoTicks(t *testing.T) {
	e, f, rec := newEngine(t, LiveSnapshot{Soc: 50})
	f.setAttrs("sensor.solis_scraper", map[string]any{
		"inverterOnline": float64(0),
		"lastUpdate":     time.Now().UTC().Format(time.RFC3339),
	})

	e.Tick()
	if len(rec.list()) != 0 {
		t.Fatalf("no debería alertar al primer tick: %v", rec.list())
	}
	e.Tick()
	if len(rec.list()) != 1 || rec.list()[0] != "inversor_offline" {
		t.Fatalf("eventos = %v", rec.list())
	}
	// Persistente: no repite.
	e.Tick()
	if len(rec.list()) != 1 {
		t.Fatalf("no debería repetir: %v", rec.list())
	}
	// Recuperación.
	f.setAttrs("sensor.solis_scraper", map[string]any{
		"inverterOnline": float64(1),
		"lastUpdate":     time.Now().UTC().Format(time.RFC3339),
	})
	e.Tick()
	events := rec.list()
	if len(events) != 2 || events[1] != "inversor_ok" {
		t.Fatalf("eventos = %v", events)
	}
}

func TestInversorOfflineNotAtNight(t *testing.T) {
	e, f, rec := newEngine(t, LiveSnapshot{Soc: 50})
	f.set("sun.sun", "below_horizon")
	f.setAttrs("sensor.solis_scraper", map[string]any{
		"inverterOnline": float64(0),
		"lastUpdate":     time.Now().UTC().Format(time.RFC3339),
	})

	for i := 0; i < 5; i++ {
		e.Tick()
	}
	if len(rec.list()) != 0 {
		t.Fatalf("de noche no debe alertar: %v", rec.list())
	}
}

func TestFoxOfflineNeedsThreeTicks(t *testing.T) {
	e, f, rec := newEngine(t, LiveSnapshot{Soc: 50})
	f.set("sensor.almacen_pinza_power_b", "unavailable")

	e.Tick()
	e.Tick()
	if len(rec.list()) != 0 {
		t.Fatalf("no debería alertar con 2 ticks: %v", rec.list())
	}
	e.Tick()
	events := rec.list()
	if len(events) != 1 || events[0] != "fox_offline" {
		t.Fatalf("eventos = %v", events)
	}
	if rec.datos[0]["nombre"] != "Fox" {
		t.Fatalf("nombre = %v", rec.datos[0]["nombre"])
	}

	// Recuperación.
	f.set("sensor.almacen_pinza_power_b", "1200")
	e.Tick()
	events = rec.list()
	if len(events) != 2 || events[1] != "fox_ok" {
		t.Fatalf("eventos = %v", events)
	}
}

func TestBateriaBajaHysteresis(t *testing.T) {
	e, f, rec := newEngine(t, LiveSnapshot{Soc: 15})

	e.Tick()
	if len(rec.list()) != 1 || rec.list()[0] != "bateria_baja" {
		t.Fatalf("eventos = %v", rec.list())
	}

	// Persistente: no repite.
	e.Tick()
	if len(rec.list()) != 1 {
		t.Fatalf("no debería repetir: %v", rec.list())
	}

	// Sube poco (dentro de histéresis 20+5=25): sigue alertado.
	e.LiveFn = func(HA) LiveSnapshot { return LiveSnapshot{Soc: 24} }
	e.Tick()
	if len(rec.list()) != 1 {
		t.Fatalf("no debería rearmar con SOC 24: %v", rec.list())
	}

	// Por encima de la histéresis: rearma (sin notificar).
	e.LiveFn = func(HA) LiveSnapshot { return LiveSnapshot{Soc: 30} }
	e.Tick()

	// Vuelve a bajar: nueva alerta.
	e.LiveFn = func(HA) LiveSnapshot { return LiveSnapshot{Soc: 18} }
	e.Tick()
	if len(rec.list()) != 2 {
		t.Fatalf("debería volver a alertar: %v", rec.list())
	}
	_ = f
}

func TestBateriaLlenaEdge(t *testing.T) {
	e, _, rec := newEngine(t, LiveSnapshot{Soc: 100})

	e.Tick()
	if len(rec.list()) != 1 || rec.list()[0] != "bateria_llena" {
		t.Fatalf("eventos = %v", rec.list())
	}

	// Oscila en 99: no repite.
	e.LiveFn = func(HA) LiveSnapshot { return LiveSnapshot{Soc: 99} }
	e.Tick()
	if len(rec.list()) != 1 {
		t.Fatalf("no debería repetir en 99: %v", rec.list())
	}

	// Baja de 95: rearma y vuelve a avisar al llegar a 100.
	e.LiveFn = func(HA) LiveSnapshot { return LiveSnapshot{Soc: 90} }
	e.Tick()
	e.LiveFn = func(HA) LiveSnapshot { return LiveSnapshot{Soc: 100} }
	e.Tick()
	if len(rec.list()) != 2 {
		t.Fatalf("debería avisar de nuevo: %v", rec.list())
	}
}

func TestProximoEnvioResumenPorDefecto(t *testing.T) {
	e, _, _ := newEngine(t, LiveSnapshot{})

	// Al mediodía el siguiente es la medianoche siguiente (00:05 por defecto).
	ahora := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	next := e.ProximoEnvioResumen(ahora)
	if h, m := next.Hour(), next.Minute(); h != 0 || m != 5 {
		t.Fatalf("hora = %02d:%02d (esperado 00:05)", h, m)
	}
	if next.Day() != 30 || !next.After(ahora) {
		t.Fatalf("siguiente = %s (esperado el día 30)", next)
	}

	// Justo pasada la hora, salta al día siguiente.
	late := time.Date(2026, 11, 29, 0, 6, 0, 0, time.Local)
	if got := e.ProximoEnvioResumen(late); got.Day() != 30 {
		t.Fatalf("día = %d (esperado 30)", got.Day())
	}
}

func TestResumenDiarioCubreDiaCerrado(t *testing.T) {
	e, _, rec := newEngine(t, LiveSnapshot{})
	var pedidas []string
	kpis := func(dateStr string) (KpisResumen, error) {
		pedidas = append(pedidas, dateStr)
		return KpisResumen{ProductionKwh: 12.5, ConsumptionKwh: 15.25, AutoconsumoPct: 81.4}, nil
	}

	ahora := time.Date(2026, 11, 29, 0, 10, 0, 0, time.Local)
	ok, _, err := e.EjecutarResumenSiToca(kpis, ahora)
	if err != nil || !ok {
		t.Fatalf("primero: enviado=%v err=%v", ok, err)
	}
	if len(pedidas) != 1 || pedidas[0] != "2026-11-28" {
		t.Fatalf("fecha pedida = %v (esperado el día anterior)", pedidas)
	}
	if got := rec.list(); len(got) != 1 || got[0] != "resumen_diario" {
		t.Fatalf("eventos = %v", got)
	}
	if rec.datos[0]["fecha"] != "2026-11-28" {
		t.Fatalf("datos fecha = %v", rec.datos[0]["fecha"])
	}
	if rec.datos[0]["autoconsumo"] != float64(81) {
		t.Fatalf("autoconsumo = %v", rec.datos[0]["autoconsumo"])
	}

	// No se duplica dentro del mismo día.
	rep, _, err := e.EjecutarResumenSiToca(kpis, ahora.Add(10*time.Minute))
	if err != nil || rep {
		t.Fatalf("segundo: no debería enviar (enviado=%v err=%v)", rep, err)
	}
	if len(rec.list()) != 1 {
		t.Fatalf("no debería duplicar: %v", rec.list())
	}

	// Al día siguiente vuelve a enviar, ahora con el día 29.
	manana := time.Date(2026, 11, 30, 0, 10, 0, 0, time.Local)
	if ok, _, err := e.EjecutarResumenSiToca(kpis, manana); err != nil || !ok {
		t.Fatalf("al día siguiente: enviado=%v err=%v", ok, err)
	}
	if pedidas[1] != "2026-11-29" {
		t.Fatalf("fecha pedida al día siguiente = %v", pedidas[1])
	}
}

func TestResumenDiarioRespetaHoraConfigurada(t *testing.T) {
	e, _, rec := newEngine(t, LiveSnapshot{})
	if err := e.DB.KVSet(kvResumenHora, "09:30"); err != nil {
		t.Fatalf("kv: %v", err)
	}
	kpis := func(string) (KpisResumen, error) { return KpisResumen{}, nil }

	if h, m := e.HoraResumen(); h != 9 || m != 30 {
		t.Fatalf("hora configurada = %02d:%02d", h, m)
	}

	antes := time.Date(2026, 11, 29, 9, 0, 0, 0, time.Local)
	if ok, _, err := e.EjecutarResumenSiToca(kpis, antes); err != nil || ok {
		t.Fatalf("antes de la hora no debe enviar (enviado=%v err=%v)", ok, err)
	}
	despues := time.Date(2026, 11, 29, 9, 31, 0, 0, time.Local)
	if ok, _, err := e.EjecutarResumenSiToca(kpis, despues); err != nil || !ok {
		t.Fatalf("tras la hora debe enviar (enviado=%v err=%v)", ok, err)
	}
	if got := rec.list(); len(got) != 1 {
		t.Fatalf("eventos = %v", got)
	}
}

func TestResumenDiarioFueraDeVentanaNoEnvia(t *testing.T) {
	e, _, rec := newEngine(t, LiveSnapshot{})
	kpis := func(string) (KpisResumen, error) {
		t.Fatal("no debería pedir KPIs un informe caducado")
		return KpisResumen{}, nil
	}

	// Hora por defecto 00:05: a las 14:00 el informe del día anterior ya no vale.
	tarde := time.Date(2026, 11, 29, 14, 0, 0, 0, time.Local)
	if ok, _, err := e.EjecutarResumenSiToca(kpis, tarde); err != nil || ok {
		t.Fatalf("fuera de ventana no debe enviar (enviado=%v err=%v)", ok, err)
	}
	if len(rec.list()) != 0 {
		t.Fatalf("eventos = %v", rec.list())
	}
}

func TestHoraResumenInvalidaCaeAlDefecto(t *testing.T) {
	e, _, _ := newEngine(t, LiveSnapshot{})
	for _, raw := range []string{"25:00", "12:99", "mediodía", "", "9"} {
		e.DB.KVSet(kvResumenHora, raw)
		if h, m := e.HoraResumen(); h != 0 || m != 5 {
			t.Fatalf("raw %q -> %02d:%02d (esperado 00:05)", raw, h, m)
		}
	}
}

func TestParseHoraMin(t *testing.T) {
	casos := []struct {
		raw  string
		h, m int
		ok   bool
	}{
		{"00:05", 0, 5, true},
		{"23:59", 23, 59, true},
		{" 9:07 ", 9, 7, true},
		{"24:00", 0, 0, false},
		{"12:60", 0, 0, false},
		{"12", 0, 0, false},
		{"a:b", 0, 0, false},
	}
	for _, c := range casos {
		h, m, ok := ParseHoraMin(c.raw)
		if ok != c.ok || (ok && (h != c.h || m != c.m)) {
			t.Fatalf("%q -> (%d,%d,%v), esperado (%d,%d,%v)", c.raw, h, m, ok, c.h, c.m, c.ok)
		}
	}
}

func TestResumenAnochecerLlevaHoraDeCorte(t *testing.T) {
	e, _, rec := newEngine(t, LiveSnapshot{})
	kpis := func(dateStr string) (KpisResumen, error) {
		if dateStr != "" {
			t.Fatalf("el avance del día debe pedir hoy (vacío), pidió %q", dateStr)
		}
		return KpisResumen{ProductionKwh: 9.5, ConsumptionKwh: 7, AutoconsumoPct: 61.6}, nil
	}
	corte := time.Date(2026, 11, 29, 17, 48, 0, 0, time.Local)
	if err := e.EnviarResumenAnochecer(kpis, corte); err != nil {
		t.Fatalf("err: %v", err)
	}
	if got := rec.list(); len(got) != 1 || got[0] != "resumen_anochecer" {
		t.Fatalf("eventos = %v", got)
	}
	if rec.datos[0]["hasta"] != "17:48" {
		t.Fatalf("hasta = %v", rec.datos[0]["hasta"])
	}
}

func TestProximoEnvioAnochecerUsaElSol(t *testing.T) {
	e, f, _ := newEngine(t, LiveSnapshot{})
	atardecer := time.Date(2026, 11, 29, 16, 49, 0, 0, time.UTC)
	f.setAttrs("sun.sun", map[string]any{"next_setting": atardecer.Format(time.RFC3339)})

	ahora := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	next, disponible := e.ProximoEnvioAnochecer(ahora)
	if !disponible {
		t.Fatal("debería usar la hora del sol")
	}
	if !next.Equal(atardecer.Add(ResumenOffsetMin * time.Minute)) {
		t.Fatalf("next = %s (esperado atardecer + %d min)", next, ResumenOffsetMin)
	}

	// Sin next_setting cae a 21:10 local.
	f.setAttrs("sun.sun", map[string]any{"elevation": float64(10)})
	next2, disponible2 := e.ProximoEnvioAnochecer(ahora)
	if disponible2 {
		t.Fatal("sin next_setting no debe decir que hay sol")
	}
	if h, m := next2.Hour(), next2.Minute(); h != HoraResumenAnochecer || m != ResumenOffsetMin {
		t.Fatalf("fallback = %02d:%02d", h, m)
	}
}

func TestTickSkipsWhenDisconnected(t *testing.T) {
	e, _, rec := newEngine(t, LiveSnapshot{Soc: 10})
	// HA desconectado
	e.HA = &disconnectedHA{}
	e.Tick()
	if len(rec.list()) != 0 {
		t.Fatalf("sin HAOS no debe evaluar: %v", rec.list())
	}
}

type disconnectedHA struct{}

func (d *disconnectedHA) GetState(string) (ha.EntityState, bool) { return ha.EntityState{}, false }
func (d *disconnectedHA) IsConnected() bool                      { return false }

// Regresión 1.3.0: la clave heredada `resumen_ultimo_envio` guardaba la fecha de
// envío con la semántica vieja. Tras el salto coincidía con el día a informar y
// el primer informe se dio por enviado sin salir. La clave nueva no colisiona.
func TestResumenDiarioIgnoraLaClaveHeredada(t *testing.T) {
	e, _, rec := newEngine(t, LiveSnapshot{})
	if err := e.DB.KVSet("resumen_ultimo_envio", "2026-11-29"); err != nil {
		t.Fatalf("kv: %v", err)
	}
	kpis := func(string) (KpisResumen, error) { return KpisResumen{ProductionKwh: 1}, nil }

	ahora := time.Date(2026, 11, 30, 0, 10, 0, 0, time.Local)
	ok, motivo, err := e.EjecutarResumenSiToca(kpis, ahora)
	if err != nil || !ok {
		t.Fatalf("debe enviar pese a la clave vieja (ok=%v motivo=%q err=%v)", ok, motivo, err)
	}
	if got := rec.list(); len(got) != 1 {
		t.Fatalf("eventos = %v", got)
	}

	// Y ahora sí queda marcado: un segundo intento no repite.
	ok2, motivo2, err2 := e.EjecutarResumenSiToca(kpis, ahora)
	if err2 != nil || ok2 {
		t.Fatalf("no debe repetir (ok=%v motivo=%q err=%v)", ok2, motivo2, err2)
	}
	if motivo2 != "ya enviado el 2026-11-29" {
		t.Fatalf("motivo = %q", motivo2)
	}
}

// Without a reading the charge arrives as 0: that is not a discharge, and the
// battery must not be announced as full again when the sensor comes back.
func TestBateriaLlenaIgnoraLaFaltaDeDato(t *testing.T) {
	soc := 100.0
	e, _, rec := newEngine(t, LiveSnapshot{})
	e.LiveFn = func(HA) LiveSnapshot { return LiveSnapshot{Soc: soc} }

	for _, soc = range []float64{100, 0, 100} {
		e.Tick()
	}
	if got := rec.list(); len(got) != 1 {
		t.Fatalf("avisos = %v, esperaba uno", got)
	}
}

// A report that fails is tried again until it goes out, not left for the next
// day, which reports another date.
func TestResumenDiarioReintentaHastaEnviar(t *testing.T) {
	e, _, rec := newEngine(t, LiveSnapshot{Soc: 50})
	fallos := 3
	kpis := func(string) (KpisResumen, error) {
		if fallos > 0 {
			fallos--
			return KpisResumen{}, errors.New("sin datos")
		}
		return KpisResumen{ProductionKwh: 5}, nil
	}

	ahora := time.Date(2026, 12, 10, 0, 5, 0, 0, time.Local)
	for i := 0; i < 3; i++ {
		espera := e.pasoResumen(kpis, ahora)
		if espera != resumenReintento {
			t.Fatalf("intento %d: espera %s, esperaba %s", i+1, espera, resumenReintento)
		}
		ahora = ahora.Add(espera)
	}
	espera := e.pasoResumen(kpis, ahora)
	if got := rec.list(); len(got) != 1 || got[0] != "resumen_diario" {
		t.Fatalf("avisos = %v", got)
	}
	if next := ahora.Add(espera); !next.Equal(time.Date(2026, 12, 11, 0, 5, 0, 0, time.Local)) {
		t.Fatalf("siguiente envío %s", next)
	}
}
