package web

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/hub"
)

// controlSite is an installation that reports its charger controls and takes
// actions: the switch follows the last on/off it receives, and status forces
// the answer of the action route (a read-only token gets 403 there).
type controlSite struct {
	mu      sync.Mutex
	on      bool
	actions []hub.ChargerAction
	images  []string
	auth    []string
	status  int
}

func (cs *controlSite) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := solarSiteMux()
	mux.HandleFunc("/api/charger/state", func(w http.ResponseWriter, r *http.Request) {
		cs.mu.Lock()
		on := cs.on
		cs.mu.Unlock()
		sw := "false"
		if on {
			sw = "true"
		}
		_, _ = w.Write([]byte(`{"active":true,"chargers":[{"key":"main","name":"Coche","charging":false,"connected":true,"powerKw":0,"powerKnown":true,` +
			`"switchOn":` + sw + `,"amps":10,"ampMin":6,"ampMax":16,"ampStep":2,` +
			`"controls":{"switch":true,"amps":true,"timed":false,"schedule":true}}]}`))
	})
	mux.HandleFunc("/api/charger/day", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-12-22","points":[],"day_kwh":0,"total_kwh":10}`))
	})
	mux.HandleFunc("/api/charger/history", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"from":"","to":"","days":[],"times":{}}`))
	})
	mux.HandleFunc("POST /api/charger/action", func(w http.ResponseWriter, r *http.Request) {
		var a hub.ChargerAction
		_ = json.NewDecoder(r.Body).Decode(&a)
		cs.mu.Lock()
		defer cs.mu.Unlock()
		cs.actions = append(cs.actions, a)
		cs.auth = append(cs.auth, r.Header.Get("Authorization"))
		if cs.status != 0 {
			w.WriteHeader(cs.status)
			_, _ = w.Write([]byte(`{"error":"el token no tiene permiso de escritura"}`))
			return
		}
		if a.Action == "on" || a.Action == "off" {
			cs.on = a.Action == "on"
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("PUT /api/charger/image/{key}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Image string `json:"image"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		cs.mu.Lock()
		defer cs.mu.Unlock()
		cs.images = append(cs.images, r.PathValue("key")+"|"+body.Image)
		cs.auth = append(cs.auth, r.Header.Get("Authorization"))
		if cs.status != 0 {
			w.WriteHeader(cs.status)
			_, _ = w.Write([]byte(`{"error":"el token no tiene permiso de escritura"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	return httptest.NewServer(mux)
}

func hubControlSetup(t *testing.T, cs *controlSite) *chi.Mux {
	t.Helper()
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	site := cs.server(t)
	t.Cleanup(site.Close)
	if _, err := u.HubSites.Create(hub.SaveInput{Name: "Montesol", URL: site.URL, Token: "hx_a_b", Enabled: true}); err != nil {
		t.Fatalf("create: %v", err)
	}
	return r
}

func hubPostJSON(t *testing.T, r *chi.Mux, cookie *http.Cookie, path, body string) string {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	out, _ := io.ReadAll(rec.Body)
	return string(out)
}

// A hub admin gets the controls of an installation that reports them, posting
// to the hub and never to a route of the hub's own (local) charger.
func TestHubSiteCargadorControlsForAdmin(t *testing.T) {
	r := hubControlSetup(t, &controlSite{})
	admin := doLoginAs(t, r, "nacho", "password1")
	body := html.UnescapeString(ajustesGetPath(t, r, admin, "/hub/montesol/charger").Body.String())
	for _, want := range []string{
		"@post('/hub/montesol/ui/charger/action')",
		"$action = 'amp'",
		"$action = 'schedule'",
		"@get('/hub/montesol/ui/charger/state')",
		`data-text="$chg.main.powerText"`,
		// #386: the curve refreshes, the panel swaps and the photo uploads
		// through the hub too.
		"@get('/hub/montesol/ui/chg-curve?key=main')",
		"@get('/hub/montesol/ui/chg?",
		`action="/hub/montesol/charger/charger-image"`,
		`type="file"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en la página del cargador del hub", want)
		}
	}
	for _, leak := range []string{"@post('/ui/charger/action')", "@get('/ui/chg-curve", "@get('/ui/chg?", `action="/charger/charger-image"`} {
		if strings.Contains(body, leak) {
			t.Fatalf("la página del hub usa una ruta local: %q", leak)
		}
	}

	user := doLoginAs(t, r, "pepe", "password2")
	body = ajustesGetPath(t, r, user, "/hub/montesol/charger").Body.String()
	if strings.Contains(body, "charger/action") || strings.Contains(body, `type="file"`) {
		t.Fatal("un usuario sin rol admin no debe ver los controles ni la subida de la foto")
	}
}

// The action goes to the installation with the site token and the answer
// carries the new state the installation reports.
func TestHubSiteChargerActionForwards(t *testing.T) {
	cs := &controlSite{}
	r := hubControlSetup(t, cs)
	admin := doLoginAs(t, r, "nacho", "password1")

	out := hubPostJSON(t, r, admin, "/hub/montesol/ui/charger/action", `{"charger":"main","action":"on"}`)
	cs.mu.Lock()
	n, auth := len(cs.actions), strings.Join(cs.auth, ",")
	cs.mu.Unlock()
	if n != 1 || cs.actions[0].Action != "on" || cs.actions[0].Charger != "main" {
		t.Fatalf("la instalación debía recibir una acción on de main: %+v", cs.actions)
	}
	if auth != "Bearer hx_a_b" {
		t.Fatalf("la acción debe ir con el token del sitio, fue %q", auth)
	}
	if !strings.Contains(out, `"switchOn":true`) || !strings.Contains(out, `"error":""`) {
		t.Fatalf("la respuesta debe traer el estado nuevo y sin error: %s", out)
	}

	// A user without the admin role never reaches the installation.
	user := doLoginAs(t, r, "pepe", "password2")
	hubPostJSON(t, r, user, "/hub/montesol/ui/charger/action", `{"charger":"main","action":"off"}`)
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if len(cs.actions) != 1 {
		t.Fatalf("una acción de un usuario sin rol admin llegó a la instalación: %+v", cs.actions)
	}
}

// A token without write scope is explained, not reported as a bare error.
func TestHubSiteChargerActionReadOnlyToken(t *testing.T) {
	old := remoteChargerWait
	remoteChargerWait = 100 * time.Millisecond
	t.Cleanup(func() { remoteChargerWait = old })

	r := hubControlSetup(t, &controlSite{status: http.StatusForbidden})
	admin := doLoginAs(t, r, "nacho", "password1")
	out := hubPostJSON(t, r, admin, "/hub/montesol/ui/charger/action", `{"charger":"main","action":"on"}`)
	if !strings.Contains(out, "permiso de escritura de un administrador") {
		t.Fatalf("debe explicar que el token no permite manejar el cargador: %s", out)
	}
}
