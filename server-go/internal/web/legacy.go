package web

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// legacySlugs maps the Spanish page paths of up to 1.12 to the English ones
// (#384). Longer prefixes first: /inversores/historico before /inversores.
var legacySlugs = []struct{ old, new string }{
	{"/inversores/historico", "/inverters/history"},
	{"/cargador/imagen", "/charger/image"},
	{"/ajustes/resumen-hora", "/settings/summary-time"},
	{"/inversores", "/inverters"},
	{"/bateria", "/battery"},
	{"/historico", "/history"},
	{"/cargador", "/charger"},
	{"/coche", "/car"},
	{"/ajustes", "/settings"},
}

// legacyPath translates an old path, also inside the hub (/hub/{site}/...).
// It only matches whole segments: /bateriax is not /bateria.
func legacyPath(p string) (string, bool) {
	prefix, rest := "", p
	if strings.HasPrefix(p, "/hub/") {
		if i := strings.IndexByte(p[len("/hub/"):], '/'); i >= 0 {
			cut := len("/hub/") + i
			prefix, rest = p[:cut], p[cut:]
		}
	}
	for _, s := range legacySlugs {
		if rest == s.old || strings.HasPrefix(rest, s.old+"/") {
			return prefix + s.new + rest[len(s.old):], true
		}
	}
	return "", false
}

// handleLegacySlug answers an old path with a permanent redirect so bookmarks,
// installed PWAs and links in past notifications keep working. GET and HEAD get
// a 301; anything else a 308, which keeps the method and the body of a form
// posted from a page loaded before the update.
func (u *UI) handleLegacySlug(w http.ResponseWriter, r *http.Request) {
	target, ok := legacyPath(r.URL.Path)
	if !ok {
		u.NotFound(w, r)
		return
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	code := http.StatusMovedPermanently
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		code = http.StatusPermanentRedirect
	}
	http.Redirect(w, r, target, code)
}

// mountLegacySlugs registers the old paths, outside the auth guard: the
// redirect reveals nothing and the new path asks for the session itself.
func (u *UI) mountLegacySlugs(r chi.Router) {
	for _, root := range []string{"/inversores", "/bateria", "/historico", "/cargador", "/coche", "/ajustes"} {
		for _, p := range []string{root, root + "/*", "/hub/{site}" + root, "/hub/{site}" + root + "/*"} {
			r.HandleFunc(p, u.handleLegacySlug)
		}
	}
}
