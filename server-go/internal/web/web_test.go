package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/solar"
)

func testUI(t *testing.T) (*UI, *chi.Mux, *auth.Auth) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "web.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	if _, err := a.RegisterUser("nacho", "password1", "es", "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}
	u := New(a, d, nil, nil, nil, nil, nil, nil, solar.PriceConfig{}, nil)

	r := chi.NewRouter()
	u.Mount(r)
	r.NotFound(u.NotFound)
	return u, r, a
}

func doLogin(t *testing.T, r *chi.Mux, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"username": {username}, "password": {password}}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			return c
		}
	}
	t.Fatalf("no session cookie in login response (status=%d)", rec.Code)
	return nil
}

func TestI18n(t *testing.T) {
	if got := T("es", "login.title"); got != "Helios" {
		t.Fatalf("es login.title = %q", got)
	}
	if got := T("en", "nav.dashboard"); got != "Today" {
		t.Fatalf("en nav.dashboard = %q", got)
	}
	if got := T("zh-CN", "login.title"); got == "login.title" {
		t.Fatalf("zh-CN login.title missing")
	}
	if got := T("fr", "login.title"); got != "Helios" {
		t.Fatalf("fallback es for unknown lang = %q", got)
	}
	if got := T("es", "login.missing_key"); got != "login.missing_key" {
		t.Fatalf("missing key should return the key, got %q", got)
	}
	if got := T("es", "footer.line1", map[string]string{"version": "9.9.9"}); !strings.Contains(got, "9.9.9") {
		t.Fatalf("version replacement failed: %q", got)
	}
	// El aviso de binario fuera de sitio (#279) se pinta en los tres catálogos.
	for _, lang := range []string{"es", "en", "zh-CN"} {
		if got := T(lang, "ajustes.about.buildMismatch"); got == "ajustes.about.buildMismatch" || got == "" {
			t.Fatalf("%s ajustes.about.buildMismatch sin traducir", lang)
		}
	}
}

func TestLoginPageAnonymous(t *testing.T) {
	_, r, _ := testUI(t)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/login", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`action="/login"`, `name="username"`, `name="password"`, "Helios", `lang="es"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("login page missing %q", want)
		}
	}
}

func TestLoginSubmitOK(t *testing.T) {
	_, r, _ := testUI(t)
	rec := doLogin(t, r, "nacho", "password1")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/" {
		t.Fatalf("location = %q", loc)
	}
	if sessionCookie(t, rec) == nil {
		t.Fatal("no session cookie")
	}
}

func TestLoginSubmitBad(t *testing.T) {
	_, r, _ := testUI(t)
	rec := doLogin(t, r, "nacho", "wrong-password")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Usuario o contraseña incorrectos", `value="nacho"`, `value="wrong-password"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("login fallido sin %q", want)
		}
	}
}

// TestLoginKeepsTypedCredentialsAndShowsPasswordToggle is #432: the form keeps
// the exact typed values on a failed sign-in and offers an eye toggle.
func TestLoginKeepsTypedCredentialsAndShowsPasswordToggle(t *testing.T) {
	_, r, _ := testUI(t)
	page := getPath(t, r, "/login").Body.String()
	for _, want := range []string{
		`data-signals="{showPass:false}"`,
		`data-attr:type="$showPass ? 'text' : 'password'"`,
		`data-on:click="$showPass = !$showPass"`,
		`aria-label="Mostrar contraseña"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("login sin toggle de contraseña: falta %q", want)
		}
	}

	rec := doLogin(t, r, " NaCho ", `Clave "rara"`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`value=" NaCho "`, `value="Clave &#34;rara&#34;"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("no conserva lo escrito: falta %q", want)
		}
	}

	legacy := getPath(t, r, "/login?err=1").Body.String()
	if !strings.Contains(legacy, "Usuario o contraseña incorrectos") {
		t.Fatal("GET /login?err=1 no muestra el error")
	}
}

func TestLoginRateLimited(t *testing.T) {
	_, r, _ := testUI(t)
	for i := 0; i < 5; i++ {
		doLogin(t, r, "nacho", "wrong-password")
	}
	rec := doLogin(t, r, "nacho", "password1")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d (esperado 429)", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Demasiados intentos") {
		t.Fatalf("body sin mensaje de rate limit: %s", body[:min(300, len(body))])
	}
	for _, want := range []string{`value="nacho"`, `value="password1"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("el 429 no conserva lo escrito: falta %q", want)
		}
	}
}

func TestLoginPageWithSessionRedirects(t *testing.T) {
	_, r, _ := testUI(t)
	rec := doLogin(t, r, "nacho", "password1")
	cookie := sessionCookie(t, rec)

	req := httptest.NewRequest("GET", "/login", nil)
	req.AddCookie(cookie)
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusFound || rec2.Header().Get("Location") != "/" {
		t.Fatalf("status=%d location=%q", rec2.Code, rec2.Header().Get("Location"))
	}
}

func TestRequirePageRedirect(t *testing.T) {
	_, r, _ := testUI(t)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/charger", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/login?next=") || !strings.Contains(loc, "%2Fcharger") {
		t.Fatalf("location = %q", loc)
	}
}

func TestStubPages(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	// /settings is a real page since phase 5 (covered by ajustes_test): the
	// nav has no stub left; it must render the real page, not the placeholder.
	req := httptest.NewRequest("GET", "/settings", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Ajustes") {
		t.Fatalf("falta el título %q", "Ajustes")
	}
	if strings.Contains(body, "Esta vista está en construcción") {
		t.Fatal("/settings ya no es un stub")
	}
}

// TestInversoresPage: the real page renders without HA/install (empty
// fallback topology) with tabs, hero and charts.
func TestInversoresPage(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	cases := []struct {
		name string
		url  string
		want []string
	}{
		{"compare por defecto", "/inverters", []string{"Comparativa", "Solis", "Fox", "Métricas de hoy", "Reparto de hoy", "grad-cmp-solis"}},
		{"tab por inversor", "/inverters?inv=solis", []string{"Solis S5-EH1P5K-L", "Produciendo ahora", "Últimos 14 días", "grad-inv-solis"}},
		{"alias tab=", "/inverters?tab=fox", []string{"Fox H1-3.0-E", "grad-inv-fox"}},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", c.url, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: status = %d", c.name, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range c.want {
			if !strings.Contains(body, want) {
				t.Fatalf("%s: falta %q", c.name, want)
			}
		}
	}
}

// TestBateriaPage: gauge and charts render without HA data; the donut only
// appears with consumption (covered by buildDonut unit tests).
func TestBateriaPage(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/battery", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"En reposo",    // chip inicial sin live
		"Cargada hoy",  // stats
		"grad-soc-day", // curva SOC
		"Reserva",      // gauge tick
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en /battery", want)
		}
	}
	if strings.Contains(body, "¿De dónde vino tu energía?") {
		t.Fatal("el donut no debería renderizar sin datos de consumo")
	}
}

func TestLanguageFromProfile(t *testing.T) {
	u, r, a := testUI(t)
	if _, err := a.RegisterUser("carlos", "password1", "en", "user"); err != nil {
		t.Fatalf("register: %v", err)
	}
	cookie := sessionCookie(t, doLogin(t, r, "carlos", "password1"))

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, "Today") {
		t.Fatalf("la página no está en inglés según el perfil: %s", body[:min(400, len(body))])
	}
	if strings.Contains(body, "Hoy") {
		t.Fatalf("aparece el título en español con perfil en")
	}
	_ = u
}

func TestNotFoundPage(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/no-existe", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "La vista que buscas no existe.") {
		t.Fatal("falta el texto 404")
	}

	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, httptest.NewRequest("GET", "/no-existe", nil))
	if rec2.Code != http.StatusFound {
		t.Fatalf("anónimo: status = %d (esperado redirect a login)", rec2.Code)
	}
}

func TestThemeToggle(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	form := url.Values{"theme": {"dark"}, "next": {"/"}}
	req := httptest.NewRequest("POST", "/theme", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	var themeSet *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == themeCookie {
			themeSet = c
		}
	}
	if themeSet == nil || themeSet.Value != "dark" {
		t.Fatal("no se fijó la cookie de tema")
	}

	req2 := httptest.NewRequest("GET", "/", nil)
	req2.AddCookie(cookie)
	req2.AddCookie(themeSet)
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if !strings.Contains(rec2.Body.String(), `class="dark"`) {
		t.Fatal("el html no lleva la clase dark")
	}
}

func TestSystemThemeScriptListensForChanges(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	// Tema "auto" (sin cookie): el script inline debe suscribirse a los
	// cambios de prefers-color-scheme para alternar .dark sin recargar.
	if !strings.Contains(rec.Body.String(), `addEventListener("change"`) {
		t.Fatal("el script de tema no escucha cambios del esquema del sistema")
	}
}

func TestPaletteFollowsThemeInAuto(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()

	// Tema "auto": la paleta no puede pintar hexes lado servidor (el server
	// no ve el esquema del SO). Debe emitir var(--c-*) y dejar el lado
	// claro/oscuro en la hoja de estilos.
	if !strings.Contains(body, "var(--c-solar)") {
		t.Fatal("el dashboard no emite var(--c-solar) en tema auto")
	}
	if strings.Contains(body, "#F59E0B1F") {
		t.Fatal("el dashboard lleva un hex literal con alpha (paleta clara fija)")
	}
}

func TestLogout(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("POST", "/logout", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("la cookie de sesión no se limpió")
	}

	req2 := httptest.NewRequest("GET", "/", nil)
	req2.AddCookie(cookie)
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusFound {
		t.Fatalf("la sesión sigue viva tras logout (status %d)", rec2.Code)
	}
}

func TestAssetsServed(t *testing.T) {
	_, r, _ := testUI(t)
	cases := []struct {
		path    string
		ctPart  string
		bodyHas string
	}{
		{"/assets/css/app.build.css", "text/css", "helios-card"},
		{"/assets/js/datastar.js", "javascript", "Datastar"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", c.path, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: status = %d", c.path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, c.ctPart) {
			t.Fatalf("%s: content-type = %q", c.path, ct)
		}
		if !strings.Contains(rec.Body.String(), c.bodyHas) {
			t.Fatalf("%s: body sin %q", c.path, c.bodyHas)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age") {
			t.Fatalf("%s: sin cache-control", c.path)
		}
	}
}

func TestPrivateHTMLIsNotCacheable(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	for _, tc := range []struct {
		name   string
		path   string
		cookie *http.Cookie
	}{
		{name: "dashboard autenticado", path: "/", cookie: cookie},
		{name: "login anónimo", path: "/login"},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		if tc.cookie != nil {
			req.AddCookie(tc.cookie)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("%s: Cache-Control = %q, esperado no-store", tc.name, cc)
		}
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"":                    "/",
		"/charger":            "/charger",
		"//evil.com":          "/",
		"http://x":            "/",
		"/a?b=c":              "/a?b=c",
		"/\t/evil.example":    "/",
		"/\n/evil.example":    "/",
		"/\r/evil.example":    "/",
		"/\\evil.example":     "/",
		"/%2F%2Fevil.example": "/",
		"/%5Cevil.example":    "/",
		"/charger?tab=1#top":  "/charger?tab=1#top",
	}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Fatalf("safeNext(%q) = %q (esperado %q)", in, got, want)
		}
	}
}

func TestLoginRedirectRejectsControlCharacters(t *testing.T) {
	_, r, _ := testUI(t)
	login := doLogin(t, r, "nacho", "password1")
	cookie := sessionCookie(t, login)

	req := httptest.NewRequest("GET", "/login?next=/%09/evil.example", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, esperado %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/" {
		t.Fatalf("location = %q, esperado %q", loc, "/")
	}
}

// TestNotFoundRendersOneFooter covers #331: the not-found page wrapped its card
// in shellLayout, which already closes the page with the versioned footer, and
// then added a second one. Any mistyped address or stale bookmark showed the
// footer twice, separator included, on the installation and on the hub.
func TestNotFoundRendersOneFooter(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/una-ruta-que-no-existe", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != 404 {
		t.Fatalf("una ruta inexistente da %d, se espera 404", rec.Code)
	}
	// The footer is the only place that prints the version line.
	body := rec.Body.String()
	if got := strings.Count(body, "border-t border-app pt-4 pb-6"); got != 1 {
		t.Fatalf("la página de no encontrado pinta %d pies, se espera 1", got)
	}
}
