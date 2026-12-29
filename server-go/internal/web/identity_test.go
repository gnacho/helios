package web

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func getPath(t *testing.T, r http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// TestHubManifestNamesItself is the point of #256: installing the hub as an app
// must not install, or overwrite, the installation app.
func TestHubManifestNamesItself(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	rec := getPath(t, hubRouter(u), "/manifest.webmanifest")
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/manifest+json" {
		t.Fatalf("content-type = %q", ct)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("json: %v", err)
	}
	if doc["name"] != "Helios Hub" || doc["short_name"] != "Helios Hub" {
		t.Fatalf("nombres = %v / %v", doc["name"], doc["short_name"])
	}
	desc, _ := doc["description"].(string)
	if desc == "" || strings.Contains(desc, "inversores Solis") {
		t.Fatalf("el hub no describe una instalación: %q", desc)
	}
	// Los iconos, el alcance y los colores son los mismos a propósito.
	if doc["start_url"] != "./" || doc["scope"] != "./" {
		t.Fatalf("alcance = %v / %v", doc["start_url"], doc["scope"])
	}
	icons, ok := doc["icons"].([]any)
	if !ok || len(icons) != 2 {
		t.Fatalf("iconos = %v", doc["icons"])
	}
}

// TestInstallationManifestUnchanged guards the other half: an installation must
// keep serving exactly the embedded file.
func TestInstallationManifestUnchanged(t *testing.T) {
	u := hubTestUI(t)
	rec := getPath(t, hubRouter(u), "/manifest.webmanifest")
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest = %d", rec.Code)
	}
	embedded, err := fs.ReadFile(assetsEmbed, "assets/root/manifest.webmanifest")
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if rec.Body.String() != string(embedded) {
		t.Fatal("el manifest de una instalación ha cambiado")
	}
}

func TestHubLoginAndSidebarSayHub(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)

	login := getPath(t, r, "/login").Body.String()
	if !strings.Contains(login, "Helios Hub") {
		t.Fatal("el login del hub no se nombra")
	}
	if !strings.Contains(login, "<title>Helios Hub</title>") {
		t.Fatal("el título del login del hub no se nombra")
	}
	if !strings.Contains(login, "Resumen de tus instalaciones") {
		t.Fatal("falta el subtítulo propio del hub")
	}
	if strings.Contains(login, "Monitor solar de tu casa") {
		t.Fatal("el hub no es el monitor de una casa")
	}

	cookie := doLoginAs(t, r, "nacho", "password1")
	board := ajustesGetPath(t, r, cookie, "/hub").Body.String()
	if !strings.Contains(board, "<title>Hub de instalaciones · Helios Hub</title>") {
		t.Fatal("el título del tablero no nombra al hub")
	}
	// El tablero comparte la barra lateral con las instalaciones (#444): la
	// marca del hub va en el sidebar, no en una cabecera aparte.
	if !strings.Contains(board, `id="nav-primary"`) {
		t.Fatal("el tablero del hub debe llevar barra lateral")
	}
	if !strings.Contains(board, `font-semibold text-app">Helios Hub<`) {
		t.Fatal("la barra lateral del tablero no nombra al hub")
	}
	if strings.Contains(board, ">Monitor Solar<") {
		t.Fatal("el hub no debe usar la coletilla de la instalación")
	}
}

// TestHubSidebarHasNoTagline (#442): la barra lateral del hub solo enseña su
// marca; la frase de "Resumen de instalaciones" ya no aparece.
func TestHubSidebarHasNoTagline(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")
	page := ajustesGetPath(t, r, cookie, "/settings").Body.String()
	if !strings.Contains(page, "Helios Hub") {
		t.Fatal("falta la marca del hub en la barra lateral")
	}
	for _, gone := range []string{"Resumen de instalaciones", "Installations overview", "站点总览"} {
		if strings.Contains(page, gone) {
			t.Fatalf("el sidebar del hub no debe llevar la coletilla %q", gone)
		}
	}
	if strings.Contains(page, ">Monitor Solar<") {
		t.Fatal("el hub no debe usar la coletilla de la instalación")
	}
}

func TestInstallationIdentityUnchanged(t *testing.T) {
	u := hubTestUI(t)
	r := hubRouter(u)

	login := getPath(t, r, "/login").Body.String()
	if !strings.Contains(login, "<title>Helios</title>") {
		t.Fatal("el título del login de una instalación ha cambiado")
	}
	if !strings.Contains(login, "Monitor solar de tu casa") {
		t.Fatal("falta el subtítulo de la instalación")
	}
	if strings.Contains(login, "Helios Hub") {
		t.Fatal("una instalación no debe presentarse como hub")
	}

	cookie := doLoginAs(t, r, "nacho", "password1")
	page := ajustesGetPath(t, r, cookie, "/settings").Body.String()
	if strings.Contains(page, "Helios Hub") {
		t.Fatal("una instalación no debe nombrar al hub en sus páginas")
	}
	if !strings.Contains(page, "Monitor Solar") {
		t.Fatal("falta la coletilla de la instalación en la barra lateral")
	}
}

// TestBrandHelpers pins the decision table, so a future page does not have to
// rediscover which name it belongs to.
func TestBrandHelpers(t *testing.T) {
	inst := pageProps{Lang: "es", Title: "Panel"}
	hubp := pageProps{Lang: "es", Title: "Panel", HubOnly: true}

	if inst.BrandName() != "Helios" || hubp.BrandName() != "Helios Hub" {
		t.Fatalf("marcas = %q / %q", inst.BrandName(), hubp.BrandName())
	}
	if inst.DocTitle() != "Panel" {
		t.Fatalf("título de instalación = %q", inst.DocTitle())
	}
	if hubp.DocTitle() != "Panel · Helios Hub" {
		t.Fatalf("título de hub = %q", hubp.DocTitle())
	}
	// La página cuyo título ya es la marca no la repite.
	onlyBrand := pageProps{Lang: "es", Title: "Helios Hub", HubOnly: true}
	if onlyBrand.DocTitle() != "Helios Hub" {
		t.Fatalf("título repetido = %q", onlyBrand.DocTitle())
	}
	empty := pageProps{Lang: "es", HubOnly: true}
	if empty.DocTitle() != "Helios Hub" {
		t.Fatalf("título vacío = %q", empty.DocTitle())
	}
	// El hub no lleva coletilla en ningún idioma; la instalación conserva la suya.
	for _, lang := range []string{"es", "en", "zh-CN"} {
		p := pageProps{Lang: lang, HubOnly: true}
		if p.BrandName() != "Helios Hub" {
			t.Fatalf("marca en %s = %q", lang, p.BrandName())
		}
		if p.Tagline() != "" {
			t.Fatalf("coletilla de hub en %s = %q, want vacía", lang, p.Tagline())
		}
		if inst := (pageProps{Lang: lang}).Tagline(); inst == "" {
			t.Fatalf("la instalación perdió su coletilla en %s", lang)
		}
	}
}
