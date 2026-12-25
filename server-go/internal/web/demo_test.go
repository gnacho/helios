package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestLoginShowsDemoCredentials is #415: on a public demo the login page
// publishes and prefills the shared account, and nowhere else.
func TestLoginShowsDemoCredentials(t *testing.T) {
	u, r := ajustesTestUI(t)

	plain := getPath(t, r, "/login").Body.String()
	if strings.Contains(plain, "Demo pública") {
		t.Fatal("a normal installation must not show demo credentials")
	}

	u.DemoUser, u.DemoPass = "pepe", "password2"
	u.Auth.DemoUser = "pepe"
	body := getPath(t, r, "/login").Body.String()
	for _, want := range []string{"Demo pública", `value="pepe"`, `value="password2"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("demo login lacks %q", want)
		}
	}
}

// TestDemoAccountCannotChangeItself: the shared account keeps its password,
// while other accounts are untouched by demo mode.
func TestDemoAccountCannotChangeItself(t *testing.T) {
	u, r := ajustesTestUI(t)
	u.DemoUser, u.DemoPass = "pepe", "password2"
	u.Auth.DemoUser = "pepe"

	cookie := doLoginAs(t, r, "pepe", "password2")
	form := url.Values{"current": {"password2"}, "password": {"newpass12"}, "confirm": {"newpass12"}}
	rec := ajustesPostForm(t, r, cookie, "/settings/password", form)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings?err=demo" {
		t.Fatalf("demo password change: status=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	// The old password still works.
	doLoginAs(t, r, "pepe", "password2")

	page := ajustesGetPath(t, r, cookie, "/settings?err=demo").Body.String()
	if !strings.Contains(page, "cuenta compartida de la demo") {
		t.Fatal("the settings page does not explain why the change was refused")
	}

	admin := doLoginAs(t, r, "nacho", "password1")
	rec = ajustesPostForm(t, r, admin, "/settings/password", url.Values{"current": {"password1"}, "password": {"newpass12"}, "confirm": {"newpass12"}})
	if loc := rec.Header().Get("Location"); strings.Contains(loc, "err=demo") {
		t.Fatalf("a non-demo account was frozen: %q", loc)
	}
}
