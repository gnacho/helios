package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/ha"
)

// bydTestUI arma la UI con el módulo BYD activado (perfil LegacyByd) y, si se
// le pasan estados, un HA fijo para ComputeBydLive.
func bydTestUI(t *testing.T, states map[string]ha.EntityState) (*UI, *chi.Mux) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "byd.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	cfg := extensions.Config{Enabled: true}
	cfg.Byd = extensions.LegacyByd
	cfg.Byd.Enabled = true
	extStore := extensions.NewStore()
	extStore.Set(cfg)
	ext := extensions.New(extStore, d, nil)

	u, r := buildChargerUI(t, d, extStore, ext)
	if states != nil {
		u.ExtHA = stubChargerHA{states: states}
	}
	return u, r
}

func TestBydSignalMapSkeleton(t *testing.T) {
	s := bydSignalMap("es", nil)
	if s["stateText"] != "Sin conexión" {
		t.Fatalf("stateText = %v", s["stateText"])
	}
	if s["socText"] != "-" || s["mapSrc"] != "" || s["online"] != false {
		t.Fatalf("esqueleto con datos: %v %v %v", s["socText"], s["mapSrc"], s["online"])
	}
}

func TestBydSignalMapFormatting(t *testing.T) {
	soc, rangeKm, odo, power := 72.4, 410.0, 12345.0, 45.3
	locked := false
	ctf := true
	lat, lon := 39.47, -0.75
	start := "08:00:00"
	fl, fr, rl, rr := 2.45, 2.5, 2.4, 2.48
	cons := 15.3
	live := extensions.BydLive{
		Online: true, Charging: true,
		Soc: &soc, RangeKm: &rangeKm, OdometerKm: &odo, PowerKw: &power,
		Locked: &locked, ChargeToFullOn: &ctf,
		Lat: &lat, Lon: &lon,
		ScheduleStart:     &start,
		Tires:             extensions.BydTires{Fl: &fl, Fr: &fr, Rl: &rl, Rr: &rr},
		ConsumptionRecent: &cons,
	}
	s := bydSignalMap("es", &live)
	if s["stateText"] != "Cargando · 45,30 kW" {
		t.Fatalf("stateText = %v", s["stateText"])
	}
	if s["socText"] != "72 %" {
		t.Fatalf("socText = %v", s["socText"])
	}
	if s["schedStart"] != "08:00" {
		t.Fatalf("schedStart = %v", s["schedStart"])
	}
	if s["lockText"] != "Abierto" {
		t.Fatalf("lockText = %v", s["lockText"])
	}
	if s["ctf"] != true {
		t.Fatalf("ctf = %v", s["ctf"])
	}
	ms, _ := s["mapSrc"].(string)
	if !strings.Contains(ms, "openstreetmap.org/export/embed.html") || !strings.Contains(ms, "marker=39.47000%2C-0.75000") {
		t.Fatalf("mapSrc = %q", ms)
	}
	if s["tireAvgText"] != "2,5 bar" {
		t.Fatalf("tireAvgText = %v", s["tireAvgText"])
	}
	if s["consRecent"] != "15,3 kWh/100" {
		t.Fatalf("consRecent = %v", s["consRecent"])
	}
}

func bydStubStates() map[string]ha.EntityState {
	return map[string]ha.EntityState{
		"sensor.byd_atto_3_nivel_de_bateria":                      {State: "72.4"},
		"sensor.byd_atto_3_autonomia":                             {State: "410"},
		"sensor.byd_atto_3_cuentakilometros":                      {State: "12345.6"},
		"sensor.byd_atto_3_battery_power":                         {State: "45300"},
		"binary_sensor.byd_atto_3_cargando":                       {State: "on"},
		"binary_sensor.byd_atto_3_enchufe":                        {State: "on"},
		"binary_sensor.byd_atto_3_en_linea":                       {State: "on"},
		"binary_sensor.byd_atto_3_bloqueado":                      {State: "off"},
		"binary_sensor.byd_atto_3_puertas_abiertas":               {State: "off"},
		"binary_sensor.byd_atto_3_ventanas_abiertas":              {State: "off"},
		"sensor.byd_atto_3_temperatura_de_la_cabina":              {State: "21.5"},
		"sensor.byd_atto_3_temperatura_exterior":                  {State: "14.2"},
		"sensor.byd_atto_3_presion_neumatico_delantero_izquierdo": {State: "2.45"},
		"sensor.byd_atto_3_presion_neumatico_delantero_derecho":   {State: "2.5"},
		"sensor.byd_atto_3_presion_neumatico_trasero_izquierdo":   {State: "2.4"},
		"sensor.byd_atto_3_presion_neumatico_trasero_derecho":     {State: "2.48"},
		"device_tracker.byd_atto_3_ubicacion":                     {State: "home", Attributes: map[string]any{"latitude": 39.47, "longitude": -0.75}},
		"time.byd_atto_3_start_time":                              {State: "08:00:00"},
		"switch.byd_atto_3_charge_to_full":                        {State: "off"},
	}
}

func TestHandleCocheRedirectWhenInactive(t *testing.T) {
	// El arnés del cargador activa solo el cargador: BYD off → redirect.
	_, r := chargerTestUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))
	req := httptest.NewRequest("GET", "/coche", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/" {
		t.Fatalf("Location = %q", loc)
	}
}

func TestCochePageRendersWithLive(t *testing.T) {
	_, r := bydTestUI(t, bydStubStates())
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/coche", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String()[:min(400, len(rec.Body.String()))])
	}
	body := rec.Body.String()

	// Señales iniciales con datos reales del stub.
	if !strings.Contains(body, "&#34;byd&#34;") && !strings.Contains(body, `"byd"`) {
		t.Fatal("faltan las señales $byd en data-signals")
	}
	// Chip de estado cargando y gauge.
	if !strings.Contains(body, "Cargando · 45,30 kW") {
		t.Fatal("falta el chip Cargando con potencia")
	}
	if !strings.Contains(body, "72&nbsp;%") && !strings.Contains(body, "72 %") {
		t.Fatal("falta el SOC en el gauge")
	}
	// Nav con la entrada del coche.
	if !strings.Contains(body, `href="/coche"`) {
		t.Fatal("falta /coche en la navegación")
	}
	// Acciones de admin (nacho es admin): prensas + programación.
	if !strings.Contains(body, "Forzar sondeo") || !strings.Contains(body, "Cerrar ventanas") {
		t.Fatal("faltan botones de acción")
	}
	if !strings.Contains(body, `type="time"`) {
		t.Fatal("faltan los inputs de horario")
	}
	// Mapa con el embed de OSM.
	if !strings.Contains(body, "openstreetmap.org/export/embed.html") {
		t.Fatal("falta el iframe del mapa")
	}
	// Presiones con texto formateado.
	if !strings.Contains(body, "2,45 bar") {
		t.Fatal("falta la presión FL")
	}
	// El stream parchea la señal byd: la vista pide /ui/stream.
	if !strings.Contains(body, "/ui/stream") {
		t.Fatal("la página no se suscribe al stream")
	}
}

func TestCochePageRendersSkeletonWithoutHA(t *testing.T) {
	_, r := bydTestUI(t, nil)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/coche", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Sin conexión") {
		t.Fatal("falta el estado offline")
	}
	if strings.Contains(body, "openstreetmap.org/export/embed.html") {
		t.Fatal("sin GPS no debería haber iframe de mapa")
	}
}

func TestNavEntriesIncludeCoche(t *testing.T) {
	if got := navEntriesFor(false, false, false, false); len(got) != 4 {
		t.Fatalf("sin módulos: %d entradas", len(got))
	}
	items := navEntriesFor(false, true, false, false)
	last := items[len(items)-1]
	if last.Path != "/coche" || last.IconKey != "carSide" {
		t.Fatalf("última entrada = %+v", last)
	}
	if iconForNav("carSide", "") == nil {
		t.Fatal("falta el icono carSide")
	}
}
