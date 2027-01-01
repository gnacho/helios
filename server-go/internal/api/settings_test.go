package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/install"
	"helios-server/internal/solar"
	"helios-server/internal/web"
)

// settingsServer builds an API server with an admin and a user, install and
// extension stores, and a UI (so the shared Apply* methods are reachable).
func settingsServer(t *testing.T) (http.Handler, *db.DB, *db.UserView, *db.UserView) {
	t.Helper()
	d := testDB(t)
	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "settings-test-secret"}
	admin, err := a.RegisterUser("nacho", "password1", "es", "admin")
	if err != nil {
		t.Fatalf("register admin: %v", err)
	}
	user, err := a.RegisterUser("pepe", "password2", "es", "user")
	if err != nil {
		t.Fatalf("register user: %v", err)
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
	return srv.Routes(), d, admin, user
}

// makeToken stores a token for userID with the given scopes and returns the
// wire form (hx_<prefix>_<secret>).
func makeToken(t *testing.T, d *db.DB, userID, scopes string) string {
	t.Helper()
	prefix := strings.Repeat("ab", 6)
	secret := strings.Repeat("cd", 12)
	if _, err := d.CreateAPIToken(userID, "test", prefix, auth.HashTokenSecret(secret), scopes, 0); err != nil {
		t.Fatalf("token: %v", err)
	}
	return "hx_" + prefix + "_" + secret
}

func assertNoSecretKeys(t *testing.T, v any, path string) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			lk := strings.ToLower(k)
			if strings.Contains(lk, "token") || strings.Contains(lk, "secret") || strings.Contains(lk, "password") {
				t.Fatalf("clave sensible %q en %s", k, path)
			}
			assertNoSecretKeys(t, val, path+"."+k)
		}
	case []any:
		for _, val := range x {
			assertNoSecretKeys(t, val, path+"[]")
		}
	}
}

// G4: GET /api/settings nunca expone un secreto, y reporta el estado de HA
// como booleano (sin URL ni token de Home Assistant).
func TestGetSettingsNoSecret(t *testing.T) {
	router, d, admin, _ := settingsServer(t)
	tok := makeToken(t, d, admin.ID, "read")

	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json: %v", err)
	}
	if _, ok := body["haConnected"].(bool); !ok {
		t.Fatalf("haConnected debe ser booleano, fue %T", body["haConnected"])
	}
	assertNoSecretKeys(t, body, "")
	if strings.Contains(rec.Body.String(), "hx_") {
		t.Fatalf("el cuerpo no debe contener un token: %s", rec.Body.String())
	}
}

func TestGetSettingsRequiresAuth(t *testing.T) {
	router, _, _, _ := settingsServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, quiero 401", rec.Code)
	}
}

// Un token de solo lectura no puede escribir (403 del middleware).
func TestPostSettingsReadTokenForbidden(t *testing.T) {
	router, d, admin, _ := settingsServer(t)
	tok := makeToken(t, d, admin.ID, "read")

	form := url.Values{"price_import": {"0.15"}, "price_export": {"0.06"}, "co2_factor": {"0.2"}}
	req := httptest.NewRequest(http.MethodPost, "/api/settings/prices", strings.NewReader(form.Encode()))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, quiero 403 (token sin escritura)", rec.Code)
	}
}

// Un token con escritura cuyo dueño no es admin no puede guardar (403).
func TestPostSettingsNonAdminForbidden(t *testing.T) {
	router, d, _, user := settingsServer(t)
	tok := makeToken(t, d, user.ID, "read,write")

	form := url.Values{"price_import": {"0.15"}, "price_export": {"0.06"}, "co2_factor": {"0.2"}}
	req := httptest.NewRequest(http.MethodPost, "/api/settings/prices", strings.NewReader(form.Encode()))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, quiero 403 (usuario no admin)", rec.Code)
	}
}

// Un admin con token de escritura guarda y recibe el flag del guardado.
func TestPostSettingsAdminSaves(t *testing.T) {
	router, d, admin, _ := settingsServer(t)
	tok := makeToken(t, d, admin.ID, "read,write")

	form := url.Values{"price_import": {"0.15"}, "price_export": {"0.06"}, "co2_factor": {"0.2"}}
	req := httptest.NewRequest(http.MethodPost, "/api/settings/prices", strings.NewReader(form.Encode()))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json: %v", err)
	}
	if body["ok"] != true || body["flag"] != "prices" {
		t.Fatalf("respuesta inesperada: %v", body)
	}
	if got, _ := d.KVGet("priceImportEur"); got != "0.15" {
		t.Fatalf("priceImportEur = %q, quiero 0.15", got)
	}
}

// Una sección desconocida responde 404 con error "unknown".
func TestPostSettingsUnknownSection(t *testing.T) {
	router, d, admin, _ := settingsServer(t)
	tok := makeToken(t, d, admin.ID, "read,write")

	req := httptest.NewRequest(http.MethodPost, "/api/settings/nope", strings.NewReader(""))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, quiero 404", rec.Code)
	}
}

// Prices saved from Settings must reach the API without a restart.
func TestSavedPricesReachTheAPI(t *testing.T) {
	h, d, admin, _ := settingsServer(t)
	tok := makeToken(t, d, admin.ID, "read,write")
	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d: %s", method, path, rec.Code, rec.Body.String())
		}
		return rec
	}
	form := url.Values{"price_import": {"0.31"}, "price_export": {"0.11"}, "co2_factor": {"0.17"}}
	do(http.MethodPost, "/api/settings/prices", form.Encode())

	var got struct {
		PriceImport float64 `json:"priceImport"`
		PriceExport float64 `json:"priceExport"`
		Co2Factor   float64 `json:"co2Factor"`
	}
	rec := do(http.MethodGet, "/api/settings", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.PriceImport != 0.31 || got.PriceExport != 0.11 || got.Co2Factor != 0.17 {
		t.Fatalf("prices = %+v, want the saved ones", got)
	}
}
