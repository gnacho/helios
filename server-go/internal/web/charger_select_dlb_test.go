package web

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/ha"
	"helios-server/internal/solar"
)

func TestChargerDLBChipRendered(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "chgdlb.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	cfg := extensions.Config{Enabled: true}
	cfg.CarCharger.Enabled = true
	cfg.CarCharger.Chargers = []extensions.Charger{{
		Key: "main", Name: "Pared", PowerID: "sensor.p", AmpID: "number.amp",
		SwitchID: "select.ctrl", SwitchOnOption: "Cargar", SwitchOffOption: "Parar", DLB: true,
	}}
	extStore := extensions.NewStore()
	extStore.Set(cfg)
	ext := extensions.New(extStore, d, nil)

	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	if _, err := a.RegisterUser("nacho", "dlb-pass", "es", "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}
	fa := stubChargerHA{states: map[string]ha.EntityState{
		"sensor.p":    {State: "0.0", Attributes: map[string]any{}},
		"number.amp":  {State: "19", Attributes: map[string]any{"min": 6.0, "max": 32.0, "step": 1.0}},
		"select.ctrl": {State: "Cargar", Attributes: map[string]any{"options": []any{"Cargar", "Parar"}}},
	}}
	u := New(a, d, nil, nil, nil, extStore, ext, fa, solar.PriceConfig{}, nil)
	r := chi.NewRouter()
	u.Mount(r)
	r.NotFound(u.NotFound)

	cookie := sessionCookie(t, doLogin(t, r, "nacho", "dlb-pass"))
	req := httptest.NewRequest("GET", "/charger", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{">DLB<", "Balanceo dinámico de carga", "Apagar"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en la página del cargador", want)
		}
	}
}

func TestChargerStateMatchesSelectSwitch(t *testing.T) {
	ch := extensions.Charger{SwitchID: "select.ctrl", SwitchOnOption: "Cargar", SwitchOffOption: "Parar"}
	if !chargerStateMatches(ch, "Cargar", "on", nil) {
		t.Fatal("Cargar debería confirmar on")
	}
	if chargerStateMatches(ch, "Parar", "on", nil) {
		t.Fatal("Parar no debería confirmar on")
	}
	if !chargerStateMatches(ch, "Parar", "off", nil) {
		t.Fatal("Parar debería confirmar off")
	}
	if !chargerStateMatches(extensions.Charger{SwitchID: "switch.ctrl"}, "on", "on", nil) {
		t.Fatal("el switch clásico debe seguir confirmando on")
	}
}
