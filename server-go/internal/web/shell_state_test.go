package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// shellPost posts like Datastar does: the state in the query and the header
// that asks for a patch stream instead of a redirect.
func shellPost(t *testing.T, r *chi.Mux, cookie *http.Cookie, path string, extra ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, nil)
	req.Header.Set("Datastar-Request", "true")
	req.Header.Set("Accept", "text/event-stream")
	req.AddCookie(cookie)
	for _, c := range extra {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// TestSidebarTogglePatchesInPlace: colapsar la barra lateral era un form post
// con redirect, así que la página entera se recargaba y perdía el scroll, los
// paneles abiertos y el estado de las gráficas (#272).
func TestSidebarTogglePatchesInPlace(t *testing.T) {
	u, r, _ := testUI(t)
	_ = u
	cookie := doLoginAs(t, r, "nacho", "password1")

	rec := shellPost(t, r, cookie, "/sidebar?next=%2Fhistory")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (un redirect recargaría la página)", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content-type = %q, esperado un stream de patches", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "nav-primary") {
		t.Fatalf("el patch no trae la barra lateral: %s", firstBytes(body))
	}
	// La cookie se sigue escribiendo: la siguiente carga sale ya colapsada.
	var sidebar *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "helios_sidebar" {
			sidebar = c
		}
	}
	if sidebar == nil || sidebar.Value != "1" {
		t.Fatalf("cookie helios_sidebar = %+v", sidebar)
	}
	// El aside parcheado es ya el colapsado, no el que el usuario deja atrás.
	expand, collapse := T("es", "nav.expand"), T("es", "nav.collapse")
	if !strings.Contains(body, expand) {
		t.Fatalf("el patch no trae el botón de desplegar (%q): %s", expand, firstBytes(body))
	}
	if strings.Contains(body, collapse) {
		t.Fatalf("el patch sigue ofreciendo plegar (%q), o sea el estado anterior", collapse)
	}
}

// TestSidebarToggleStillRedirectsWithoutJS: sin Datastar (sin JS, o con el
// bundle aún cargando) el formulario tiene que seguir funcionando.
func TestSidebarToggleStillRedirectsWithoutJS(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	req := httptest.NewRequest("POST", "/sidebar", strings.NewReader("next=%2Fhistory"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, esperado 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/history" {
		t.Fatalf("location = %q", loc)
	}
}

// TestThemePatchesInPlace: cambiar de tema tampoco debe navegar. El servidor
// sigue escribiendo la cookie, que es lo que hace que la siguiente carga salga
// ya en su tema sin fogonazo.
func TestThemePatchesInPlace(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	rec := shellPost(t, r, cookie, "/theme?theme=dark&next=%2F")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var theme *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == themeCookie {
			theme = c
		}
	}
	if theme == nil || theme.Value != "dark" {
		t.Fatalf("cookie de tema = %+v", theme)
	}
	if !strings.Contains(rec.Body.String(), "page-head") {
		t.Fatalf("el patch no trae las regiones del shell: %s", firstBytes(rec.Body.String()))
	}
}

// TestThemeAutoClearsTheCookie: "auto" borra el override, y el re-render del
// patch no puede seguir viendo el tema que se acaba de quitar.
func TestThemeAutoClearsTheCookie(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	rec := shellPost(t, r, cookie, "/theme?theme=auto", &http.Cookie{Name: themeCookie, Value: "dark"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == themeCookie && c.MaxAge >= 0 {
			t.Fatalf("el override debería borrarse: %+v", c)
		}
	}
	if body := rec.Body.String(); strings.Contains(body, `aria-checked="true" aria-label="Oscuro"`) {
		t.Fatalf("el patch sigue marcando oscuro: %s", firstBytes(body))
	}
}

// TestSetCookieOnReplacesOnlyOne: el re-render del patch necesita la cookie
// nueva sin perder la sesión ni el resto de preferencias.
func TestSetCookieOnReplacesOnlyOne(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "helios_session", Value: "abc"})
	req.AddCookie(&http.Cookie{Name: "helios_sidebar", Value: "0"})
	req.AddCookie(&http.Cookie{Name: "helios_accent", Value: "verde"})

	setCookieOn(req, "helios_sidebar", "1")

	got := map[string]string{}
	for _, c := range req.Cookies() {
		got[c.Name] = c.Value
	}
	if got["helios_session"] != "abc" || got["helios_accent"] != "verde" {
		t.Fatalf("se perdió alguna cookie: %+v", got)
	}
	if got["helios_sidebar"] != "1" {
		t.Fatalf("helios_sidebar = %q", got["helios_sidebar"])
	}

	setCookieOn(req, "helios_sidebar", "")
	for _, c := range req.Cookies() {
		if c.Name == "helios_sidebar" {
			t.Fatal("un valor vacío debe quitar la cookie del re-render")
		}
	}
}

// TestShellSignalsSeedFromCookies: los signals arrancan en lo que el servidor
// acaba de leer, o el primer clic saltaría al estado contrario.
func TestShellSignalsSeedFromCookies(t *testing.T) {
	got := shellSignals(pageProps{Collapsed: true, Theme: "dark"})
	for _, want := range []string{`"shCollapsed":true`, `"shTheme":"dark"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("signals = %s, falta %s", got, want)
		}
	}
	if got := shellSignals(pageProps{}); !strings.Contains(got, `"shTheme":"auto"`) {
		t.Fatalf("sin cookie el tema es auto: %s", got)
	}
}

func firstBytes(s string) string {
	if len(s) > 400 {
		return s[:400]
	}
	return s
}

// TestSidebarAsideFollowsTheSignal: el aside se renderizaba en dos ramas con
// clases propias, y el patch solo sustituye su interior. Medido en el
// navegador: al colapsar, el contenido del rail caía dentro de una caja de
// 232 px mientras <main> ya se había deslizado a 64 px, así que el menú tapaba
// la página hasta la siguiente recarga.
func TestSidebarAsideFollowsTheSignal(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie)
	r.ServeHTTP(rec, req)
	body := rec.Body.String()

	aside := body[strings.Index(body, `id="nav-primary"`):]
	if i := strings.Index(aside, ">"); i > 0 {
		aside = aside[:i]
	}
	for _, want := range []string{"w-[var(--sb-w,max-content)]", "data-class", "w-16"} {
		if !strings.Contains(aside, want) {
			t.Fatalf("la etiqueta del aside no lleva %q: %s", want, aside)
		}
	}
	// El estado inicial es el expandido: la clase del rail solo puede venir de
	// la expresión del signal, nunca del atributo class.
	cls := aside[strings.Index(aside, `class="`)+7:]
	cls = cls[:strings.Index(cls, `"`)]
	if strings.Contains(cls, "w-16") {
		t.Fatalf("expandido no debería traer w-16 en class: %q", cls)
	}
}

// patchRegion cuts one region out of a Datastar patch stream.
func patchRegion(t *testing.T, body, name string) string {
	t.Helper()
	i := strings.Index(body, "data: selector #"+name)
	if i < 0 {
		t.Fatalf("el patch no trae la región #%s: %s", name, firstBytes(body))
	}
	body = body[i:]
	if end := strings.Index(body, "\n\nevent:"); end > 0 {
		body = body[:end]
	}
	return body
}

// navAnchor returns the opening tag of the side menu's link to href. It looks
// only inside the #nav-primary region of the patch: the page itself can link
// to the same place from a card, and that one says nothing about which entry
// is lit.
func navAnchor(t *testing.T, body, href string) string {
	t.Helper()
	body = patchRegion(t, body, "nav-primary")
	i := strings.Index(body, `<a href="`+href+`"`)
	if i < 0 {
		t.Fatalf("no hay enlace de menú a %q en el patch: %s", href, firstBytes(body))
	}
	j := strings.Index(body[i:], ">")
	if j < 0 {
		t.Fatalf("enlace a %q sin cerrar", href)
	}
	return body[i : i+j]
}

// TestSidebarToggleReadsNextFromTheQuery: the button posts the destination in
// the query string ("@post('/sidebar?next=' + ...)"), not in the body. Reading
// only the body left next empty, so the chrome was re-rendered against "/" and
// the patch came back marking the dashboard as the current page no matter
// where the user was. It is silent damage: the menu does fold, and the wrong
// entry lights up.
func TestSidebarToggleReadsNextFromTheQuery(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	rec := shellPost(t, r, cookie, "/sidebar?next=%2Fhistory")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, esperado 200", rec.Code)
	}
	body := rec.Body.String()
	// La entrada activa se pinta "bg-surface-2 text-brand-ink"; la inactiva es
	// text-muted con hover. El marcador tiene que ser text-brand-ink: buscar
	// bg-surface-2 a secas también casa con el "hover:bg-surface-2/50" de las
	// inactivas y la comprobación pasaría siempre.
	if a := navAnchor(t, body, "/history"); !strings.Contains(a, "text-brand-ink") {
		t.Errorf("histórico debería quedar activo tras plegar estando en él: %s", a)
	}
	if a := navAnchor(t, body, "/"); strings.Contains(a, "text-brand-ink") {
		t.Errorf("el panel no es la página actual y sale activo: %s", a)
	}
	// Y lo peor: el patch toca #page, así que con next vacío plegar el menú
	// cambiaba la página por el panel sin mover la URL.
	if head, want := patchRegion(t, body, "page-head"), T("es", titleKeyFor("/history")); !strings.Contains(head, want) {
		t.Errorf("el patch ha cambiado la página: la cabecera no dice %q: %s", want, firstBytes(head))
	}
}

// TestHubSidebarToggleStillPatches: a hub has no dashboard of its own, so
// pageHandler("/") is nil there. The fallback used to ask for exactly that and
// answered 400, which meant the fold patch never arrived: the aside shrank to
// 64px by itself while keeping the long labels inside it, which is the "it
// does something odd" the hub was reported for.
func TestHubSidebarToggleStillPatches(t *testing.T) {
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	cookie := doLoginAs(t, r, "nacho", "password1")

	for _, next := range []string{"/hub", "/", ""} {
		path := "/sidebar"
		if next != "" {
			path += "?next=" + url.QueryEscape(next)
		}
		rec := shellPost(t, r, cookie, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("next=%q: status = %d, esperado 200 (%s)", next, rec.Code, firstBytes(rec.Body.String()))
		}
		if body := rec.Body.String(); !strings.Contains(body, "datastar-patch-elements") {
			t.Fatalf("next=%q: la respuesta no es un patch: %s", next, firstBytes(body))
		}
	}
}

// TestShellPatchNeedsASession: /sidebar y /theme viven fuera del grupo
// autenticado (la pantalla de login también cambia de tema) y, en modo patch,
// renderizaban la página de next sin mirar la sesión: una petición sin cookie
// se llevaba el contenido entero. Con sesión, el render no tenía usuario y el
// chip perdía el nombre tras plegar el menú (#396).
func TestShellPatchNeedsASession(t *testing.T) {
	_, r, _ := testUI(t)
	for _, path := range []string{"/sidebar?next=%2Fhistory", "/theme?theme=dark&next=%2Fhistory"} {
		req := httptest.NewRequest("POST", path, nil)
		req.Header.Set("Datastar-Request", "true")
		req.Header.Set("Accept", "text/event-stream")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s sin sesión: status = %d, esperado 204", path, rec.Code)
		}
		if body := rec.Body.String(); body != "" {
			t.Fatalf("%s sin sesión devolvió contenido: %s", path, firstBytes(body))
		}
		if len(rec.Result().Cookies()) == 0 {
			t.Fatalf("%s sin sesión dejó de guardar la cookie", path)
		}
	}

	cookie := doLoginAs(t, r, "nacho", "password1")
	for _, path := range []string{"/sidebar?next=%2Fhistory", "/theme?theme=dark&next=%2Fhistory"} {
		rec := shellPost(t, r, cookie, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s con sesión: status = %d", path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), ">nacho<") {
			t.Fatalf("%s: el patch se renderizó sin usuario (falta el nombre en el chip)", path)
		}
	}
}
