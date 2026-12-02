package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"helios-server/internal/auth"
	"helios-server/internal/extensions"
	"helios-server/internal/hub"
	"helios-server/internal/install"
	"helios-server/internal/secrets"
	"helios-server/internal/solar"
	"helios-server/internal/web"
)

// Token de mentira, de entropía baja a propósito: no es un secreto y no debe
// parecerlo a un escáner.
var hubToken = "hx_" + strings.Repeat("ab", 6) + "_" + strings.Repeat("cd", 12)

// fakeInstallation answers the summary contract and checks the bearer token.
func fakeInstallation(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/site/summary" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+hubToken {
			http.Error(w, `{"error":"no autorizado"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"contract": 1,
			"generated_at": "2026-12-02T14:00:00+01:00",
			"site": {"name": "Casa", "version": "1.4.0"},
			"today": {"date": "2026-12-02", "production_kwh": 7.5, "consumption_kwh": 9.2,
			          "grid_import_kwh": 3.1, "grid_export_kwh": 1.4,
			          "battery_charged_kwh": 0.4, "battery_discharged_kwh": 0.6,
			          "autoconsumo_pct": 81.3, "autosuficiencia_pct": 66.3},
			"live": {"production_kw": 1.2, "consumption_kw": 0.8, "grid_kw": -0.4,
			         "battery_kw": 0.0, "soc": 76, "battery_status": "idle",
			         "inverter_online": true, "ha_online": true, "at": "14:00"},
			"windows": {"7": {"from": "2026-11-26", "to": "2026-12-02", "production_kwh": 52.1,
			                  "consumption_kwh": 64.3, "grid_import_kwh": 22.2, "grid_export_kwh": 10.0,
			                  "days_with_data": 7, "daily": [{"date": "2026-12-01", "production_kwh": 6.1, "consumption_kwh": 8.0}]},
			            "30": {"from": "2026-11-03", "to": "2026-12-02", "production_kwh": 220.5,
			                  "consumption_kwh": 300.2, "grid_import_kwh": 120.1, "grid_export_kwh": 40.0,
			                  "days_with_data": 30, "daily": []}}
		}`))
	}))
}

func hubServer(t *testing.T) (*Server, *auth.Auth) {
	t.Helper()
	d := testDB(t)
	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "hub-test-secret"}
	if _, err := a.RegisterUser("hubadmin", "hub-password-1", "es", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RegisterUser("hubuser", "hub-password-2", "es", "user"); err != nil {
		t.Fatal(err)
	}
	installStore := install.NewStore()
	installStore.Set(install.ResolveInstall(d))
	extStore := extensions.NewStore()
	extStore.Set(extensions.ResolveConfig(d))
	sol := solar.New(nil, d)
	ext := extensions.New(extStore, d, nil)
	srv := NewServer(a, d, t.TempDir(), sol, nil, ext, extStore, nil, solar.PriceConfig{}, installStore)
	srv.SSE = httpNoop()
	srv.UI = web.New(a, d, sol, nil, installStore, extStore, ext, nil, solar.PriceConfig{}, nil)

	key := make([]byte, 32)
	cipher, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	srv.Hub = &hub.Registry{DB: d, Cipher: cipher}
	srv.Board = hub.NewBoard()
	srv.Board.CacheTTL = 0
	return srv, a
}

func TestHubSiteLifecycleAndSummary(t *testing.T) {
	fake := fakeInstallation(t)
	defer fake.Close()
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubadmin", "hub-password-1")

	body, _ := json.Marshal(map[string]any{
		"name": "Casa", "url": fake.URL, "token": hubToken, "color": "#0af", "enabled": true,
	})
	rec := securityRequest(t, router, http.MethodPost, "/api/hub/sites", cookie, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["has_token"] != true || created["name"] != "Casa" {
		t.Fatalf("respuesta = %v", created)
	}
	if _, leaked := created["token"]; leaked {
		t.Fatal("la respuesta de alta incluye el token")
	}

	rec = securityRequest(t, router, http.MethodGet, "/api/hub/sites", cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d", rec.Code)
	}

	rec = securityRequest(t, router, http.MethodGet, "/api/hub/summary", cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary = %d, body = %s", rec.Code, rec.Body.String())
	}
	var board struct {
		Contract int `json:"contract"`
		Cards    []struct {
			Name    string   `json:"name"`
			State   string   `json:"state"`
			Version string   `json:"version"`
			Today   *hub.Day `json:"today"`
			Windows map[string]struct {
				DaysWithData int `json:"days_with_data"`
			} `json:"windows"`
		} `json:"cards"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &board); err != nil {
		t.Fatalf("json: %v", err)
	}
	if board.Contract != 1 || len(board.Cards) != 1 {
		t.Fatalf("tablero = %+v", board)
	}
	card := board.Cards[0]
	if card.State != "ok" || card.Name != "Casa" || card.Version != "1.4.0" {
		t.Fatalf("tarjeta = %+v", card)
	}
	if card.Today == nil || card.Today.ProductionKwh != 7.5 {
		t.Fatalf("today = %+v", card.Today)
	}
	if card.Windows["7"].DaysWithData != 7 {
		t.Fatalf("ventana 7 = %+v", card.Windows["7"])
	}
}

func TestHubSummaryMarksUnreachableSite(t *testing.T) {
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubadmin", "hub-password-1")

	// Un puerto cerrado: la instalación no responde.
	body, _ := json.Marshal(map[string]any{"name": "Caída", "url": "http://127.0.0.1:1", "token": hubToken, "enabled": true})
	if rec := securityRequest(t, router, http.MethodPost, "/api/hub/sites", cookie, body); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	srv.Board.Timeout = 100 * time.Millisecond

	rec := securityRequest(t, router, http.MethodGet, "/api/hub/summary", cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary = %d", rec.Code)
	}
	var board struct {
		Cards []struct {
			State   string `json:"state"`
			Today   any    `json:"today"`
			Windows any    `json:"windows"`
			Error   string `json:"error"`
		} `json:"cards"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Cards) != 1 || board.Cards[0].State != "offline" {
		t.Fatalf("tarjeta = %+v", board.Cards)
	}
	if board.Cards[0].Today != nil || board.Cards[0].Windows != nil {
		t.Fatalf("una tarjeta caída no debe llevar cifras: %+v", board.Cards[0])
	}
	if board.Cards[0].Error == "" {
		t.Fatal("una tarjeta caída debe explicar el error")
	}
}

func TestHubRequiresAdminToManage(t *testing.T) {
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubuser", "hub-password-2")

	rec := securityRequest(t, router, http.MethodGet, "/api/hub/sites", cookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("un usuario normal no debería leer el registro: %d", rec.Code)
	}
	body, _ := json.Marshal(map[string]any{"name": "X", "url": "http://host", "token": "t"})
	rec = securityRequest(t, router, http.MethodPost, "/api/hub/sites", cookie, body)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("un usuario normal no debería dar de alta: %d", rec.Code)
	}
	// El tablero sí, es el objetivo del hub.
	rec = securityRequest(t, router, http.MethodGet, "/api/hub/summary", cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("el tablero debería ser legible: %d", rec.Code)
	}
}

func TestHubTestEndpoint(t *testing.T) {
	fake := fakeInstallation(t)
	defer fake.Close()
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubadmin", "hub-password-1")

	body, _ := json.Marshal(map[string]any{"url": fake.URL, "token": hubToken})
	rec := securityRequest(t, router, http.MethodPost, "/api/hub/test", cookie, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("test = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["name"] != "Casa" || out["contract"].(float64) != 1 {
		t.Fatalf("respuesta = %v", out)
	}

	body, _ = json.Marshal(map[string]any{"url": fake.URL, "token": "malo"})
	rec = securityRequest(t, router, http.MethodPost, "/api/hub/test", cookie, body)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("token malo = %d", rec.Code)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("malo")) {
		t.Fatal("el error no debe repetir el token")
	}
}
