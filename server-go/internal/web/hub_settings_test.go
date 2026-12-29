package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/hub"
)

// settingsJSON is what a remote installation answers on GET /api/settings. The
// topology and extensions are empty: the page renders fine with them, and the
// name/location/prices/HA state are the fields the tests assert on.
const settingsJSON = `{"installName":"Casa","installLocation":"Madrid","installLat":"40.416800","installLon":"-3.703800","priceImport":0.15,"priceExport":0.06,"co2Factor":0.2,"topology":{},"extensions":{},"autoUpdate":true,"resumenHora":"08:00","haConnected":true,"version":"1.13.0"}`

// settingsSite is a fake installation that reports its settings and records
// the forms it receives (with the Authorization header).
type settingsSite struct {
	mu         sync.Mutex
	getStatus  int // nonzero forces the answer of GET /api/settings
	postStatus int // nonzero forces the answer of POST (e.g. 403 read-only token)
	auth       []string
	forms      []url.Values
	sections   []string
}

// settingsFlag maps a section to the PRG flag a real installation answers.
func settingsFlag(section string) string {
	switch section {
	case "summary-time":
		return "resumenhora"
	case "auto-update":
		return "autoupdate"
	default:
		return section
	}
}

func (s *settingsSite) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		if s.getStatus != 0 {
			w.WriteHeader(s.getStatus)
			_, _ = w.Write([]byte(`{"error":"ruta no encontrada"}`))
			return
		}
		_, _ = w.Write([]byte(settingsJSON))
	})
	mux.HandleFunc("POST /api/settings/{section}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		_ = r.ParseForm()
		s.forms = append(s.forms, r.PostForm)
		section := r.PathValue("section")
		s.sections = append(s.sections, section)
		if s.postStatus != 0 {
			w.WriteHeader(s.postStatus)
			_, _ = w.Write([]byte(`{"ok":false,"error":"el token no tiene permiso de escritura"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"flag":"` + settingsFlag(section) + `"}`))
	})
	return httptest.NewServer(mux)
}

// hubSettingsSetup builds a hub-mode router with one registered installation
// (Montesol) served by the fake, and returns it plus the UI and the site id.
func hubSettingsSetup(t *testing.T, site *settingsSite) (*chi.Mux, *UI, string) {
	t.Helper()
	u := hubTestUI(t)
	u.HubMode = true
	r := hubRouter(u)
	srv := site.server(t)
	t.Cleanup(srv.Close)
	v, err := u.HubSites.Create(hub.SaveInput{Name: "Montesol", URL: srv.URL, Token: "hx_a_b", Enabled: true})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return r, u, v.ID
}

// The settings page of a hub admin shows the remote data and every form posts
// through the hub, never to a local route.
func TestHubSiteSettingsPage(t *testing.T) {
	r, _, _ := hubSettingsSetup(t, &settingsSite{})
	admin := doLoginAs(t, r, "nacho", "password1")
	body := html.UnescapeString(ajustesGetPath(t, r, admin, "/hub/montesol/settings").Body.String())

	// The name field shows what the hub displays (the registry name), not what
	// the installation reports (#4), and the location comes from the site.
	if !strings.Contains(body, `value="Montesol"`) {
		t.Fatalf("el campo nombre debe mostrar el nombre del hub (Montesol)")
	}
	if !strings.Contains(body, `value="Madrid"`) {
		t.Fatalf("el campo ubicación debe traer la ubicación remota (Madrid)")
	}
	// Remote price/version/HA state reach the page.
	for _, want := range []string{`value="0,15"`, "1.13.0", "Ajustes"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en la página de ajustes del hub", want)
		}
	}
	// The forms post through the hub.
	for _, want := range []string{
		`action="/hub/montesol/settings/prices"`,
		`action="/hub/montesol/settings/install"`,
		`action="/hub/montesol/settings/topology"`,
		`action="/hub/montesol/settings/extensions"`,
		`action="/hub/montesol/settings/auto-update"`,
		`action="/hub/montesol/settings/summary-time"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q (formulario sin base del sitio)", want)
		}
	}
}

// No form or @post in the hub branch may point at a local route of the hub.
func TestHubSiteSettingsNoLocalRouteLeak(t *testing.T) {
	r, _, _ := hubSettingsSetup(t, &settingsSite{})
	admin := doLoginAs(t, r, "nacho", "password1")
	body := html.UnescapeString(ajustesGetPath(t, r, admin, "/hub/montesol/settings").Body.String())

	for _, leak := range []string{
		`action="/settings/`,
		`@post('/settings/install')`,
		`@get('/ui/municipios`,
		`@get('/api/solar/live')`,
		`@post('/api/byd/action')`,
	} {
		if strings.Contains(body, leak) {
			t.Fatalf("la página de ajustes del hub usa una ruta local: %q", leak)
		}
	}
}

// Saving a section forwards the form to the installation with the site token
// and redirects back with the saved flag.
func TestHubSiteSettingsPostForwards(t *testing.T) {
	site := &settingsSite{}
	r, _, _ := hubSettingsSetup(t, site)
	admin := doLoginAs(t, r, "nacho", "password1")

	form := url.Values{"price_import": {"0.15"}, "price_export": {"0.06"}, "co2_factor": {"0.2"}}
	rec := ajustesPostForm(t, r, admin, "/hub/montesol/settings/prices", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, quiero 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/hub/montesol/settings?saved=prices" {
		t.Fatalf("Location = %q", loc)
	}
	site.mu.Lock()
	defer site.mu.Unlock()
	if len(site.forms) != 1 || site.sections[0] != "prices" {
		t.Fatalf("la instalación debía recibir la sección prices: %+v", site.sections)
	}
	if strings.Join(site.auth, ",") != "Bearer hx_a_b" {
		t.Fatalf("el formulario debe ir con el token del sitio: %q", site.auth)
	}
	if site.forms[0].Get("price_import") != "0.15" {
		t.Fatalf("el formulario reenviado perdió campos: %v", site.forms[0])
	}
}

// A read-only token (or a token of a non-admin) comes back as 403 and is
// explained, not reported as a bare failure.
func TestHubSiteSettingsReadOnlyToken(t *testing.T) {
	site := &settingsSite{postStatus: http.StatusForbidden}
	r, _, _ := hubSettingsSetup(t, site)
	admin := doLoginAs(t, r, "nacho", "password1")

	rec := ajustesPostForm(t, r, admin, "/hub/montesol/settings/prices", url.Values{"price_import": {"0.15"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, quiero 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/hub/montesol/settings?err=token" {
		t.Fatalf("Location = %q, quiero err=token", loc)
	}
}

// An installation too old for /api/settings explains it instead of breaking.
func TestHubSiteSettingsOldInstallation(t *testing.T) {
	site := &settingsSite{getStatus: http.StatusNotFound}
	r, _, _ := hubSettingsSetup(t, site)
	admin := doLoginAs(t, r, "nacho", "password1")
	body := html.UnescapeString(ajustesGetPath(t, r, admin, "/hub/montesol/settings").Body.String())
	for _, want := range []string{"no admite", "ajustes remotos"} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en el aviso de instalación antigua", want)
		}
	}
}

// Saving the name from the hub also updates the registry entry so they stay in
// step, and the redirect follows the new slug.
func TestHubSiteSettingsNameUpdatesRegistry(t *testing.T) {
	site := &settingsSite{}
	r, u, id := hubSettingsSetup(t, site)
	admin := doLoginAs(t, r, "nacho", "password1")

	rec := ajustesPostForm(t, r, admin, "/hub/montesol/settings/install", url.Values{"install_name": {"Renombrada"}, "install_location": {"Madrid"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, quiero 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/hub/renombrada/settings?saved=install" {
		t.Fatalf("Location = %q, quiero la ruta con el slug nuevo", loc)
	}
	v, err := u.HubSites.Get(id)
	if err != nil || v == nil {
		t.Fatalf("get site: %v", err)
	}
	if v.Name != "Renombrada" {
		t.Fatalf("el registro del hub quedó con nombre %q, quiero Renombrada", v.Name)
	}
}

// A user without the admin role never reaches the installation.
func TestHubSiteSettingsNonAdminBlocked(t *testing.T) {
	site := &settingsSite{}
	r, _, _ := hubSettingsSetup(t, site)
	user := doLoginAs(t, r, "pepe", "password2")

	rec := ajustesPostForm(t, r, user, "/hub/montesol/settings/prices", url.Values{"price_import": {"0.15"}})
	if loc := rec.Header().Get("Location"); loc != "/hub/montesol/settings?err=forbidden" {
		t.Fatalf("Location = %q, quiero err=forbidden", loc)
	}
	site.mu.Lock()
	defer site.mu.Unlock()
	if len(site.forms) != 0 {
		t.Fatalf("un usuario sin rol admin envió un formulario a la instalación: %+v", site.forms)
	}
	// The menu entry only exists for an admin (the site switcher still links to
	// this same page of other installations, which is expected). El selector
	// vive antes del menu, asi que se mira desde <nav> en adelante.
	menuOnly := func(html string) string {
		if i := strings.Index(html, "<nav data-sb="); i >= 0 {
			return html[i:]
		}
		return html
	}
	nav := fragment(ajustesGetPath(t, r, user, "/hub/montesol/settings").Body.String(), "nav-primary")
	if strings.Contains(menuOnly(nav), `href="/hub/montesol/settings"`) {
		t.Fatalf("un usuario sin rol admin no debe ver la entrada Ajustes del menú")
	}
	// An admin does see it.
	admin := doLoginAs(t, r, "nacho", "password1")
	adminNav := fragment(ajustesGetPath(t, r, admin, "/hub/montesol/settings").Body.String(), "nav-primary")
	if !strings.Contains(menuOnly(adminNav), `href="/hub/montesol/settings"`) {
		t.Fatalf("un admin del hub debe ver la entrada Ajustes del menú")
	}
}
