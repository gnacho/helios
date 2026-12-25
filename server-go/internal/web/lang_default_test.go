package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	langpkg "helios-server/internal/lang"
)

// TestMain pins the suite to Spanish: the tests check Spanish copy, and the
// product default (English, #383) is covered on its own below.
func TestMain(m *testing.M) {
	langpkg.Default = "es"
	os.Exit(m.Run())
}

// TestSignInFollowsTheDefaultLanguage: with the product default the sign-in
// page is English, and HELIOS_DEFAULT_LANG=es (what FromEnv reads) gives
// Spanish back.
func TestSignInFollowsTheDefaultLanguage(t *testing.T) {
	defer func(prev string) { langpkg.Default = prev }(langpkg.Default)
	for env, want := range map[string]string{"": `lang="en"`, "es": `lang="es"`} {
		langpkg.Default = langpkg.FromEnv(env)
		u := hubTestUI(t)
		r := hubRouter(u)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("HELIOS_DEFAULT_LANG=%q: el login debería llevar %s", env, want)
		}
	}
}
