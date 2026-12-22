package update

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// startLatestServers points WebBase and APIBase at two fake servers and restores
// the globals when the test ends. The web server answers the /releases/latest
// redirect with a Location ending in /releases/tag/v1.4.0; the API server runs
// the handler under test.
func startLatestServers(t *testing.T, handler http.HandlerFunc) (web, api *httptest.Server) {
	t.Helper()
	web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gnacho/helios/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Location", "https://github.com/gnacho/helios/releases/tag/v1.4.0")
		w.WriteHeader(http.StatusFound)
	}))
	api = httptest.NewServer(handler)
	oldWeb, oldAPI := WebBase, APIBase
	WebBase, APIBase = web.URL, api.URL
	t.Cleanup(func() {
		WebBase, APIBase = oldWeb, oldAPI
		web.Close()
		api.Close()
	})
	return web, api
}

// A stale cache with the same tag the redirect resolves must be reused without
// spending any API call: the "up to date" path costs zero quota.
func TestLatestReleaseReusesCacheWithoutAPI(t *testing.T) {
	d := testDB(t)

	raw, _ := json.Marshal(releaseEntry{
		At:   time.Now().Add(-10 * time.Minute).UnixMilli(),
		ID:   "1.4.0",
		Body: "notas viejas",
	})
	if err := d.KVSet(cacheKey, string(raw)); err != nil {
		t.Fatalf("kv: %v", err)
	}

	var webCalls, apiCalls int
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webCalls++
		w.Header().Set("Location", "https://github.com/gnacho/helios/releases/tag/v1.4.0")
		w.WriteHeader(http.StatusFound)
	}))
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls++
		w.WriteHeader(http.StatusOK)
	}))
	defer web.Close()
	defer api.Close()

	oldWeb, oldAPI := WebBase, APIBase
	WebBase, APIBase = web.URL, api.URL
	t.Cleanup(func() { WebBase, APIBase = oldWeb, oldAPI })

	entry, err := LatestRelease(d)
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if entry.ID != "1.4.0" {
		t.Fatalf("ID = %q, esperado 1.4.0", entry.ID)
	}
	if entry.Body != "notas viejas" {
		t.Fatalf("Body = %q, esperado reutilizar las notas cacheadas", entry.Body)
	}
	if webCalls != 1 {
		t.Fatalf("la web se consultó %d veces, esperado 1", webCalls)
	}
	if apiCalls != 0 {
		t.Fatalf("la API se llamó %d veces, esperado 0", apiCalls)
	}
}

// A new tag must fetch the notes from the API exactly once.
func TestLatestReleaseFetchesNotesOnceForNewTag(t *testing.T) {
	d := testDB(t)
	raw, _ := json.Marshal(releaseEntry{
		At:   time.Now().Add(-10 * time.Minute).UnixMilli(),
		ID:   "1.3.0",
		Body: "viejas",
	})
	if err := d.KVSet(cacheKey, string(raw)); err != nil {
		t.Fatalf("kv: %v", err)
	}

	var apiCalls int
	startLatestServers(t, func(w http.ResponseWriter, r *http.Request) {
		apiCalls++
		if r.URL.Path != "/repos/gnacho/helios/releases/tags/v1.4.0" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"tag_name":"v1.4.0","body":"  notas nuevas  "}`))
	})

	entry, err := LatestRelease(d)
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if entry.ID != "1.4.0" {
		t.Fatalf("ID = %q, esperado 1.4.0", entry.ID)
	}
	if entry.Body != "notas nuevas" {
		t.Fatalf("Body = %q, esperado 'notas nuevas'", entry.Body)
	}
	if apiCalls != 1 {
		t.Fatalf("la API se llamó %d veces, esperado 1", apiCalls)
	}
}

// When the notes API fails for a reason other than quota, the new tag is still
// returned without notes.
func TestLatestReleaseReturnsTagWithoutNotesOnFailure(t *testing.T) {
	d := testDB(t)

	startLatestServers(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	entry, err := LatestRelease(d)
	if err != nil {
		t.Fatalf("un fallo de notas no debe ser un error: %v", err)
	}
	if entry.ID != "1.4.0" {
		t.Fatalf("ID = %q, esperado 1.4.0", entry.ID)
	}
	if entry.Body != "" {
		t.Fatalf("Body = %q, esperado vacío al fallar las notas", entry.Body)
	}
}

// A 403 with x-ratelimit-remaining: 0 must surface as an error carrying the
// reset time, and GetStatus must propagate it instead of the generic "no
// published version" lie.
func TestLatestReleaseReportsRateLimit(t *testing.T) {
	d := testDB(t)
	reset := time.Now().Add(time.Hour).Unix()

	startLatestServers(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-ratelimit-remaining", "0")
		w.Header().Set("x-ratelimit-reset", strconv.FormatInt(reset, 10))
		w.WriteHeader(http.StatusForbidden)
	})

	_, err := LatestRelease(d)
	if err == nil {
		t.Fatal("se esperaba un error de cuota")
	}
	if !strings.Contains(err.Error(), "límite de peticiones de GitHub alcanzado") {
		t.Fatalf("error = %q, falta el motivo del límite", err)
	}
	if !strings.Contains(err.Error(), "se reinicia a las") {
		t.Fatalf("error = %q, falta la hora de reinicio", err)
	}

	old := Marker
	Marker = filepath.Join(t.TempDir(), "no-existe")
	t.Cleanup(func() { Marker = old })

	st, err := GetStatus(d, t.TempDir())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if strings.Contains(st.Error, "no devolvió ninguna versión publicada") {
		t.Fatalf("Error = %q, no debe mentir con el mensaje genérico", st.Error)
	}
	if !strings.Contains(st.Error, "límite de peticiones de GitHub alcanzado") {
		t.Fatalf("Error = %q, no propaga el límite", st.Error)
	}
}
