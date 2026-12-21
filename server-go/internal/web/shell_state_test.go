package web

import (
	"net/http"
	"net/http/httptest"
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

	rec := shellPost(t, r, cookie, "/sidebar?next=%2Fhistorico")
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

	req := httptest.NewRequest("POST", "/sidebar", strings.NewReader("next=%2Fhistorico"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, esperado 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/historico" {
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
	for _, want := range []string{"w-[232px]", "data-class", "w-16"} {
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
