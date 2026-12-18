package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/hub"
)

// pushSummary is what an installation sends. It is the same contract the pull
// path uses, so the board does not care how it arrived.
func pushSummary() []byte {
	body, _ := json.Marshal(hub.Summary{
		Contract:    hub.Contract,
		GeneratedAt: "2026-12-18T15:00:00+01:00",
		Site:        hub.SiteInfo{Name: "Montesol", Version: "1.6.1"},
		Today: &hub.Day{
			Date: "2026-12-18", ProductionKwh: 8.4, ConsumptionKwh: 11.2,
			AutoconsumoPct: 84.5, AutosuficienciaPct: 63.4,
		},
		Windows: map[string]hub.Window{
			"7": {From: "2026-12-12", To: "2026-12-18", ProductionKwh: 44.7, DaysWithData: 7},
		},
	})
	return body
}

// postPush sends a summary the way an installation does: no cookie, no browser,
// just the credential. It is the only thing the installation needs to reach the
// hub from a network that accepts no inbound connections.
func postPush(t *testing.T, router chi.Router, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/hub/push", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// createPushSite registers an installation in push mode and issues its
// credential, returning the site id and the plain token.
func createPushSite(t *testing.T, router chi.Router, cookie *http.Cookie, name string) (string, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"name": name, "mode": "push", "enabled": true})
	rec := securityRequest(t, router, http.MethodPost, "/api/hub/sites", cookie, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("alta push = %d: %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["mode"] != "push" || created["has_push_token"] != false {
		t.Fatalf("alta = %v", created)
	}
	id, _ := created["id"].(string)

	rec = securityRequest(t, router, http.MethodPost, "/api/hub/sites/"+id+"/push-token", cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("emitir credencial = %d: %s", rec.Code, rec.Body.String())
	}
	var issued map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	token, _ := issued["token"].(string)
	if token == "" {
		t.Fatalf("respuesta sin token: %v", issued)
	}
	return id, token
}

func boardCards(t *testing.T, router chi.Router, cookie *http.Cookie) []struct {
	Name  string   `json:"name"`
	Mode  string   `json:"mode"`
	URL   string   `json:"url"`
	State string   `json:"state"`
	Error string   `json:"error"`
	Today *hub.Day `json:"today"`
} {
	t.Helper()
	rec := securityRequest(t, router, http.MethodGet, "/api/hub/summary", cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary = %d: %s", rec.Code, rec.Body.String())
	}
	var board struct {
		Cards []struct {
			Name  string   `json:"name"`
			Mode  string   `json:"mode"`
			URL   string   `json:"url"`
			State string   `json:"state"`
			Error string   `json:"error"`
			Today *hub.Day `json:"today"`
		} `json:"cards"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &board); err != nil {
		t.Fatal(err)
	}
	return board.Cards
}

// TestHubPushReachesBoardWithoutInbound is the acceptance criterion of #250: a
// summary gets to the hub from an installation nobody can call, with no public
// URL and no session.
func TestHubPushReachesBoardWithoutInbound(t *testing.T) {
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubadmin", "hub-password-1")
	_, token := createPushSite(t, router, cookie, "Montesol")

	if rec := postPush(t, router, token, pushSummary()); rec.Code != http.StatusOK {
		t.Fatalf("push = %d: %s", rec.Code, rec.Body.String())
	}

	cards := boardCards(t, router, cookie)
	if len(cards) != 1 {
		t.Fatalf("tarjetas = %+v", cards)
	}
	card := cards[0]
	if card.State != "ok" || card.Mode != "push" || card.Name != "Montesol" {
		t.Fatalf("tarjeta = %+v", card)
	}
	if card.Today == nil || card.Today.ProductionKwh != 8.4 {
		t.Fatalf("today = %+v", card.Today)
	}
	if card.URL != "" {
		t.Fatalf("un sitio sin URL pública no debe ofrecer enlace: %q", card.URL)
	}
}

func TestHubPushRejectsBadCredential(t *testing.T) {
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubadmin", "hub-password-1")
	id, token := createPushSite(t, router, cookie, "Montesol")

	cases := []struct {
		name  string
		token string
	}{
		{"sin credencial", ""},
		{"basura", "no-es-un-token"},
		{"manipulada", token + "00"},
		{"de otro esquema", hubToken},
	}
	for _, tc := range cases {
		if rec := postPush(t, router, tc.token, pushSummary()); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s = %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Regenerar revoca la anterior: la vieja deja de entrar y la nueva sí.
	rec := securityRequest(t, router, http.MethodPost, "/api/hub/sites/"+id+"/push-token", cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("regenerar = %d", rec.Code)
	}
	var issued map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &issued)
	fresh, _ := issued["token"].(string)

	if rec := postPush(t, router, token, pushSummary()); rec.Code != http.StatusUnauthorized {
		t.Fatalf("credencial revocada = %d", rec.Code)
	}
	if rec := postPush(t, router, fresh, pushSummary()); rec.Code != http.StatusOK {
		t.Fatalf("credencial nueva = %d: %s", rec.Code, rec.Body.String())
	}

	// Nada de esto deja el sitio sin datos previos marcado como en línea.
	if cards := boardCards(t, router, cookie); cards[0].State != "ok" {
		t.Fatalf("tarjeta = %+v", cards[0])
	}
}

func TestHubPushRejectsOtherContract(t *testing.T) {
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubadmin", "hub-password-1")
	_, token := createPushSite(t, router, cookie, "Montesol")

	body, _ := json.Marshal(map[string]any{"contract": 99, "site": map[string]string{"name": "Futura"}})
	if rec := postPush(t, router, token, body); rec.Code != http.StatusBadRequest {
		t.Fatalf("contrato futuro = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := postPush(t, router, token, []byte("{no es json")); rec.Code != http.StatusBadRequest {
		t.Fatalf("cuerpo roto = %d", rec.Code)
	}
}

// TestHubPushGoesOfflineWhenPushesStop covers the third criterion: a site that
// stopped sending must not keep showing its last figures as current.
func TestHubPushGoesOfflineWhenPushesStop(t *testing.T) {
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubadmin", "hub-password-1")
	_, token := createPushSite(t, router, cookie, "Montesol")

	srv.Board.PushFreshFor = time.Millisecond
	srv.Board.StaleFor = 2 * time.Millisecond

	if rec := postPush(t, router, token, pushSummary()); rec.Code != http.StatusOK {
		t.Fatalf("push = %d", rec.Code)
	}
	// Se deja pasar más que las dos ventanas: es lo mismo que dejar de enviar.
	time.Sleep(30 * time.Millisecond)

	cards := boardCards(t, router, cookie)
	if cards[0].State != "offline" {
		t.Fatalf("tarjeta = %+v", cards[0])
	}
	if cards[0].Today != nil {
		t.Fatalf("una tarjeta sin envíos recientes no debe llevar cifras: %+v", cards[0])
	}
	if cards[0].Error == "" {
		t.Fatal("falta el motivo en la tarjeta offline")
	}
}

func TestHubPushTokenNeedsAdmin(t *testing.T) {
	srv, _ := hubServer(t)
	router := srv.Routes()
	admin := securityLogin(t, router, "hubadmin", "hub-password-1")
	id, _ := createPushSite(t, router, admin, "Montesol")

	user := securityLogin(t, router, "hubuser", "hub-password-2")
	rec := securityRequest(t, router, http.MethodPost, "/api/hub/sites/"+id+"/push-token", user, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("un usuario normal no debería emitir credenciales: %d", rec.Code)
	}
}

// TestHubPushForgottenOnDelete makes sure a deleted installation leaves nothing
// behind in memory that a reused id could inherit.
func TestHubPushForgottenOnDelete(t *testing.T) {
	srv, _ := hubServer(t)
	router := srv.Routes()
	cookie := securityLogin(t, router, "hubadmin", "hub-password-1")
	id, token := createPushSite(t, router, cookie, "Montesol")

	if rec := postPush(t, router, token, pushSummary()); rec.Code != http.StatusOK {
		t.Fatalf("push = %d", rec.Code)
	}
	if _, ok := srv.Board.LastPush(id); !ok {
		t.Fatal("el envío no se ha guardado")
	}
	rec := securityRequest(t, router, http.MethodDelete, "/api/hub/sites/"+id, cookie, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	if _, ok := srv.Board.LastPush(id); ok {
		t.Fatal("el hub conserva lo enviado por una instalación borrada")
	}
	if rec := postPush(t, router, token, pushSummary()); rec.Code != http.StatusUnauthorized {
		t.Fatalf("la credencial de un sitio borrado sigue valiendo: %d", rec.Code)
	}
}
