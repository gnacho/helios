package web

import (
	"path/filepath"

	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLegacyPath(t *testing.T) {
	for in, want := range map[string]string{
		"/bateria":                       "/battery",
		"/inversores/historico":          "/inverters/history",
		"/inversores":                    "/inverters",
		"/cargador/imagen/main":          "/charger/image/main",
		"/ajustes/resumen-hora":          "/settings/summary-time",
		"/ajustes/users/7/delete":        "/settings/users/7/delete",
		"/hub/casa/historico":            "/hub/casa/history",
		"/hub/casa/inversores/historico": "/hub/casa/inverters/history",
		"/hub/casa/cargador/imagen/k":    "/hub/casa/charger/image/k",
		"/bateriax":                      "",
		"/battery":                       "",
		"/hub/bateria":                   "",
		"/api/charger/state":             "",
	} {
		got, ok := legacyPath(in)
		if ok != (want != "") || got != want {
			t.Errorf("legacyPath(%q) = %q,%v; want %q", in, got, ok, want)
		}
	}
}

// TestLegacySlugsRedirect (#384): the Spanish paths answer through the real
// router with 301 for GET (query kept) and 308 for a form post.
func TestLegacySlugsRedirect(t *testing.T) {
	_, r, _ := testUI(t)
	cases := []struct {
		method, path, loc string
		code              int
	}{
		{"GET", "/bateria?day=2026-12-01", "/battery?day=2026-12-01", http.StatusMovedPermanently},
		{"GET", "/hub/casa/inversores/historico", "/hub/casa/inverters/history", http.StatusMovedPermanently},
		{"HEAD", "/ajustes", "/settings", http.StatusMovedPermanently},
		{"POST", "/ajustes/profile", "/settings/profile", http.StatusPermanentRedirect},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.code || rec.Header().Get("Location") != c.loc {
			t.Errorf("%s %s: %d %q; want %d %q", c.method, c.path, rec.Code, rec.Header().Get("Location"), c.code, c.loc)
		}
	}
}

// A page loaded before the update navigates with /ui/nav?path=<old path>.
func TestNavPatchAcceptsLegacyPath(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "nav.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	_, r := buildChargerUI(t, d, extensions.NewStore(), extensions.New(extensions.NewStore(), d, nil))
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))
	req := httptest.NewRequest("GET", "/ui/nav?path=%2Fajustes", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Ajustes") {
		t.Fatalf("status %d", rec.Code)
	}
}
