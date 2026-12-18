package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"helios-server/internal/db"
)

func TestPushTokenRoundTrip(t *testing.T) {
	plain, prefix, hash, err := NewPushToken()
	if err != nil {
		t.Fatalf("NewPushToken: %v", err)
	}
	gotPrefix, secret, ok := ParsePushToken(plain)
	if !ok || gotPrefix != prefix {
		t.Fatalf("ParsePushToken(%q) = %q, %v", plain, gotPrefix, ok)
	}
	if !MatchPushSecret(secret, hash) {
		t.Fatal("el secreto no casa con su propia huella")
	}
	if strings.Contains(hash, secret) {
		t.Fatal("la huella contiene el secreto en claro")
	}
}

func TestParsePushTokenRejectsJunk(t *testing.T) {
	cases := []string{
		"", "hpush", "hpush_", "hpush_abc", "otro_abcdef123456_deadbeef",
		"hpush_ZZZZZZZZZZZZ_deadbeefdeadbeef",
		"hpush_abcdef123456_", "hpush_abcdef123456_NOHEX",
	}
	for _, raw := range cases {
		if _, _, ok := ParsePushToken(raw); ok {
			t.Fatalf("%q debería rechazarse", raw)
		}
	}
}

func TestRegistryPushSiteNeedsNoURL(t *testing.T) {
	r := testRegistry(t)
	v, err := r.Create(SaveInput{Name: "Montesol", Mode: db.ModePush, Enabled: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !v.IsPush() || v.HasToken || v.HasPushToken {
		t.Fatalf("vista = %+v", v)
	}
	if v.LinkURL() != "" {
		t.Fatalf("un sitio sin URL pública no debe ofrecer enlace: %q", v.LinkURL())
	}
	// Dos sitios push sin URL no pueden chocar en la columna única.
	if _, err := r.Create(SaveInput{Name: "Oficina", Mode: db.ModePush, Enabled: true}); err != nil {
		t.Fatalf("segundo sitio push: %v", err)
	}
}

func TestRegistryPushRejectsNonHTTPLink(t *testing.T) {
	r := testRegistry(t)
	if _, err := r.Create(SaveInput{Name: "Raro", Mode: db.ModePush, URL: "ftp://host", Enabled: true}); err == nil {
		t.Fatal("se ha aceptado un enlace que no es http(s)")
	}
}

func TestAuthenticatePushAcceptsAndRevokes(t *testing.T) {
	r := testRegistry(t)
	v, err := r.Create(SaveInput{Name: "Montesol", Mode: db.ModePush, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	token, err := r.IssuePushToken(v.ID)
	if err != nil {
		t.Fatalf("IssuePushToken: %v", err)
	}
	site, err := r.AuthenticatePush(token)
	if err != nil || site == nil || site.ID != v.ID {
		t.Fatalf("AuthenticatePush = %+v, %v", site, err)
	}

	// Un token equivocado nunca resuelve.
	if _, err := r.AuthenticatePush(token + "00"); err == nil {
		t.Fatal("se ha aceptado un token manipulado")
	}
	if _, err := r.AuthenticatePush("hpush_abcdef123456_" + strings.Repeat("a", 64)); err == nil {
		t.Fatal("se ha aceptado un prefijo desconocido")
	}

	// Regenerar es revocar: el anterior deja de valer y el nuevo entra.
	fresh, err := r.IssuePushToken(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh == token {
		t.Fatal("la regeneración ha devuelto el mismo token")
	}
	if _, err := r.AuthenticatePush(token); err == nil {
		t.Fatal("el token revocado sigue valiendo")
	}
	if _, err := r.AuthenticatePush(fresh); err != nil {
		t.Fatalf("el token nuevo no vale: %v", err)
	}
}

func TestAuthenticatePushRejectsDisabledOrPullSite(t *testing.T) {
	r := testRegistry(t)
	v, _ := r.Create(SaveInput{Name: "Montesol", Mode: db.ModePush, Enabled: true})
	token, err := r.IssuePushToken(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Update(v.ID, SaveInput{Name: "Montesol", Mode: db.ModePush, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AuthenticatePush(token); err == nil {
		t.Fatal("una instalación desactivada no debe poder enviar")
	}
	if _, err := r.Update(v.ID, SaveInput{Name: "Montesol", URL: "http://host", Token: "hx_a_b", Mode: db.ModePull, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AuthenticatePush(token); err == nil {
		t.Fatal("un sitio en modo consulta no debe aceptar envíos")
	}
}

func TestIssuePushTokenNeedsPushMode(t *testing.T) {
	r := testRegistry(t)
	v, _ := r.Create(SaveInput{Name: "Casa", URL: "http://host", Token: "hx_a_b", Enabled: true})
	if _, err := r.IssuePushToken(v.ID); err == nil {
		t.Fatal("se ha emitido una credencial para un sitio en modo consulta")
	}
}

func sampleSummary() *Summary {
	return &Summary{
		Contract:    Contract,
		GeneratedAt: time.Now().Format(time.RFC3339),
		Site:        SiteInfo{Name: "Montesol", Version: "1.6.1"},
		Today: &Day{
			Date: "2026-12-18", ProductionKwh: 8.4, ConsumptionKwh: 11.2,
			AutoconsumoPct: 84.5, AutosuficienciaPct: 63.4,
		},
		Windows: map[string]Window{
			"7": {From: "2026-12-12", To: "2026-12-18", ProductionKwh: 44.7, DaysWithData: 7},
		},
	}
}

func TestBoardPushStates(t *testing.T) {
	b := NewBoard()
	b.PushFreshFor = 3 * time.Minute
	b.StaleFor = 10 * time.Minute
	target := Target{ID: "s1", Name: "Montesol", Mode: db.ModePush}

	// Sin mensajes: offline, y nunca se llama a nadie.
	b.SetFetch(func(context.Context, *http.Client, string, string) (*Summary, error) {
		t.Fatal("un sitio push no debe consultarse")
		return nil, nil
	})
	cards := b.Snapshot(context.Background(), []Target{target})
	if len(cards) != 1 || cards[0].State != StateOffline {
		t.Fatalf("sin mensajes = %+v", cards)
	}

	// Mensaje reciente: ok con sus cifras.
	b.Accept(target.ID, sampleSummary(), time.Now())
	cards = b.Snapshot(context.Background(), []Target{target})
	if cards[0].State != StateOK || cards[0].Summary == nil || cards[0].Summary.Today.ProductionKwh != 8.4 {
		t.Fatalf("mensaje reciente = %+v", cards[0])
	}

	// Pasada la ventana de frescura pero dentro de la de datos antiguos.
	b.Accept(target.ID, sampleSummary(), time.Now().Add(-5*time.Minute))
	cards = b.Snapshot(context.Background(), []Target{target})
	if cards[0].State != StateStale || cards[0].Summary == nil {
		t.Fatalf("mensaje antiguo = %+v", cards[0])
	}

	// Dejó de enviar: offline y sin cifras, para no pintar lo viejo como actual.
	b.Accept(target.ID, sampleSummary(), time.Now().Add(-30*time.Minute))
	cards = b.Snapshot(context.Background(), []Target{target})
	if cards[0].State != StateOffline || cards[0].Summary != nil {
		t.Fatalf("envíos parados = %+v", cards[0])
	}
	if cards[0].Err == "" {
		t.Fatal("falta el motivo en la tarjeta offline")
	}

	// Al olvidarlo vuelve al estado inicial.
	b.ForgetPush(target.ID)
	if _, ok := b.LastPush(target.ID); ok {
		t.Fatal("ForgetPush no ha borrado el último envío")
	}
}

func TestSendPostsSummary(t *testing.T) {
	var gotAuth, gotPath, gotType string
	var gotContract int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotType = r.Header.Get("Content-Type")
		var in Summary
		_ = json.NewDecoder(r.Body).Decode(&in)
		gotContract = in.Contract
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	if err := Send(context.Background(), srv.Client(), srv.URL, "hpush_abc_def", sampleSummary()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotAuth != "Bearer hpush_abc_def" || gotPath != PushPath || gotContract != Contract {
		t.Fatalf("petición = %q %q contrato %d", gotAuth, gotPath, gotContract)
	}
	if gotType != "application/json" {
		t.Fatalf("content-type = %q", gotType)
	}
}

func TestSendReportsRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"credencial de push no válida"}`))
	}))
	defer srv.Close()

	err := Send(context.Background(), srv.Client(), srv.URL, "hpush_abc_def", sampleSummary())
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("Send = %v, quiero el 401 en el error", err)
	}
	if err := Send(context.Background(), nil, "", "tok", sampleSummary()); err == nil {
		t.Fatal("sin URL de hub debería fallar antes de la red")
	}
	if err := Send(context.Background(), nil, "http://host", "", sampleSummary()); err == nil {
		t.Fatal("sin token debería fallar antes de la red")
	}
}
