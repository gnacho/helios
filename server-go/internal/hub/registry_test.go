package hub

import (
	"path/filepath"
	"strings"
	"testing"

	"helios-server/internal/db"
	"helios-server/internal/secrets"
)

func testRegistry(t *testing.T) *Registry {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "helios.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	key := make([]byte, 32)
	for i := range key {
		key[i] = 11
	}
	cipher, err := secrets.New(key)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	return &Registry{DB: d, Cipher: cipher}
}

func TestRegistryCreateSealsToken(t *testing.T) {
	r := testRegistry(t)
	v, err := r.Create(SaveInput{Name: "Casa", URL: "http://192.168.1.226", Token: "hx_abc_def", Enabled: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if v.ID == "" || !v.HasToken {
		t.Fatalf("vista = %+v", v)
	}
	stored, err := r.DB.GetHubSite(v.ID)
	if err != nil || stored == nil {
		t.Fatalf("GetHubSite: %v, %v", stored, err)
	}
	if stored.Token == "hx_abc_def" || !strings.HasPrefix(stored.Token, "v1:") {
		t.Fatalf("el token no está cifrado en disco: %q", stored.Token)
	}
	url, token, err := r.Credentials(v.ID)
	if err != nil || token != "hx_abc_def" || url != "http://192.168.1.226" {
		t.Fatalf("Credentials = %q, %q, %v", url, token, err)
	}
}

func TestRegistryValidatesInput(t *testing.T) {
	r := testRegistry(t)
	cases := []SaveInput{
		{Name: "Sin URL", URL: "", Token: "t"},
		{Name: "Otro esquema", URL: "ftp://host", Token: "t"},
		{Name: "Sin host", URL: "http://", Token: "t"},
	}
	for _, in := range cases {
		if _, err := r.Create(in); err == nil {
			t.Fatalf("%q debería rechazarse", in.URL)
		}
	}
	if _, err := r.Create(SaveInput{Name: "Sin token", URL: "http://host"}); err == nil {
		t.Fatal("se ha aceptado una instalación sin token")
	}
}

func TestRegistryUpdateKeepsTokenWhenEmpty(t *testing.T) {
	r := testRegistry(t)
	v, err := r.Create(SaveInput{Name: "Casa", URL: "http://host", Token: "hx_abc_def", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Update(v.ID, SaveInput{Name: "Vivienda", URL: "http://host:8080", Enabled: false})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Name != "Vivienda" || got.URL != "http://host:8080" || got.Enabled || !got.HasToken {
		t.Fatalf("vista actualizada = %+v", got)
	}
	if _, token, err := r.Credentials(v.ID); err != nil || token != "hx_abc_def" {
		t.Fatalf("el token se ha perdido: %q, %v", token, err)
	}

	if _, err := r.Update(v.ID, SaveInput{Name: "Otra", URL: "http://host:8080", Token: "hx_nuevo_token", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, token, _ := r.Credentials(v.ID); token != "hx_nuevo_token" {
		t.Fatalf("token = %q, quiero el nuevo", token)
	}
}

func TestRegistryDuplicateURL(t *testing.T) {
	r := testRegistry(t)
	if _, err := r.Create(SaveInput{Name: "A", URL: "http://host", Token: "t", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Create(SaveInput{Name: "B", URL: "http://host/", Token: "t", Enabled: true}); err == nil {
		t.Fatal("se ha registrado dos veces la misma URL")
	}
}

func TestRegistryTargetsSkipsDisabled(t *testing.T) {
	r := testRegistry(t)
	if _, err := r.Create(SaveInput{Name: "Casa", URL: "http://a", Token: "t1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Create(SaveInput{Name: "Alquiler", URL: "http://b", Token: "t2", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	targets, err := r.Targets()
	if err != nil || len(targets) != 1 {
		t.Fatalf("Targets = %+v, %v", targets, err)
	}
	if targets[0].Name != "Casa" || targets[0].Token != "t1" {
		t.Fatalf("target = %+v", targets[0])
	}
}

func TestRegistryDelete(t *testing.T) {
	r := testRegistry(t)
	v, _ := r.Create(SaveInput{Name: "Casa", URL: "http://host", Token: "t", Enabled: true})
	if err := r.Delete(v.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Count(); n != 0 {
		t.Fatalf("quedan %d instalaciones", n)
	}
	if v, _ := r.Get(v.ID); v != nil {
		t.Fatalf("sigue existiendo: %+v", v)
	}
}

// TestUpdatePushToPullNeedsToken: un sitio creado en modo push no tiene token
// de API, así que pasarlo a pull sin dar uno dejaba un objetivo que el tablero
// llamaba sin credencial (tarjeta "respuesta HTTP 401" y ninguna pista).
func TestUpdatePushToPullNeedsToken(t *testing.T) {
	r := testRegistry(t)
	v, err := r.Create(SaveInput{Name: "Remota", Mode: db.ModePush, Enabled: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := r.Update(v.ID, SaveInput{
		Name: "Remota", URL: "https://remota.example.org", Mode: db.ModePull, Enabled: true,
	}); err == nil {
		t.Fatal("pull sin token aceptado")
	}

	got, err := r.Update(v.ID, SaveInput{
		Name: "Remota", URL: "https://remota.example.org", Token: "hx_a_b",
		Mode: db.ModePull, Enabled: true,
	})
	if err != nil {
		t.Fatalf("Update con token: %v", err)
	}
	if !got.HasToken || got.IsPush() {
		t.Fatalf("vista = %+v", got)
	}
}

// TestLeavingPushRevokesCredential: salir del modo push revoca la credencial,
// para que no quede un secreto dormido que vuelva a valer si el sitio regresa
// a push.
func TestLeavingPushRevokesCredential(t *testing.T) {
	r := testRegistry(t)
	v, err := r.Create(SaveInput{Name: "Remota", Mode: db.ModePush, Enabled: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	plain, err := r.IssuePushToken(v.ID)
	if err != nil {
		t.Fatalf("IssuePushToken: %v", err)
	}
	if _, err := r.AuthenticatePush(plain); err != nil {
		t.Fatalf("la credencial recién emitida no autentica: %v", err)
	}

	after, err := r.Update(v.ID, SaveInput{
		Name: "Remota", URL: "https://remota.example.org", Token: "hx_a_b",
		Mode: db.ModePull, Enabled: true,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if after.HasPushToken {
		t.Fatal("la vista sigue diciendo que hay credencial de push")
	}
	stored, err := r.DB.GetHubSite(v.ID)
	if err != nil || stored == nil {
		t.Fatalf("GetHubSite: %v, %v", stored, err)
	}
	if stored.PushPrefix != "" || stored.PushHash != "" {
		t.Fatalf("credencial de push sin revocar: prefix=%q hash=%q", stored.PushPrefix, stored.PushHash)
	}
	if _, err := r.AuthenticatePush(plain); err == nil {
		t.Fatal("la credencial anterior sigue autenticando tras volver a pull")
	}
}
