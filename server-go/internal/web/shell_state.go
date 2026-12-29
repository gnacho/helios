package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
)

// Shell state that the user flips from the chrome itself: the collapsed rail
// and the theme. Both used to be a form post plus a redirect, so the whole page
// reloaded and lost scroll position, open panels and chart state (#272).
//
// The cookie stays the source of truth, written by the server, because the next
// page load has to come out already in the right shape with no flash. What
// changes is that the browser does not navigate: a signal moves the layout right
// away and the server patches the chrome regions in place, the same mechanism
// that already powers navigation.

// shellSignals seeds the shell signals from the cookies the server just read.
// Prefix "sh" keeps them away from the per-page signals.
func shellSignals(p pageProps) string {
	sig := map[string]any{
		"shCollapsed": p.Collapsed,
		"shTheme":     themeStateName(p.Theme),
	}
	raw, err := json.Marshal(sig)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// sidebarToggleExpr flips the signal and asks the server to repaint the aside.
func sidebarToggleExpr() string {
	return "$shCollapsed = !$shCollapsed; @post('/sidebar?next=' + encodeURIComponent(location.pathname))"
}

// themeSetExpr pins one of the three states. The root classes are applied here
// because <html> is outside every patched region.
func themeSetExpr(key string) string {
	return fmt.Sprintf("$shTheme = %q; heliosTheme(%q); @post('/theme?theme=%s')", key, key, key)
}

// themeCycleExpr is the small-screen button: auto -> light -> dark -> auto.
func themeCycleExpr() string {
	return "$shTheme = $shTheme === 'auto' ? 'light' : ($shTheme === 'light' ? 'dark' : 'auto'); " +
		"heliosTheme($shTheme); @post('/theme?theme=' + $shTheme)"
}

// themeActiveExpr is the condition for one of the three radio buttons.
func themeActiveExpr(key string) string {
	return fmt.Sprintf("$shTheme === %q", key)
}

// themeCheckedExpr is the aria-checked of one radio button. It has to resolve
// to a string: data-attr with a boolean drops the attribute when it is false,
// and a radio with no aria-checked at all is worse than a wrong one (measured
// in the browser: all six buttons lost the attribute).
func themeCheckedExpr(key string) string {
	return fmt.Sprintf("$shTheme === %q ? 'true' : 'false'", key)
}

// themeOptionClassExpr paints the selected state of one of the three buttons.
func themeOptionClassExpr(key string) string {
	return fmt.Sprintf(
		"{'bg-surface-2': $shTheme === %[1]q, 'font-semibold': $shTheme === %[1]q, 'text-app': $shTheme === %[1]q, "+
			"'shadow-inner': $shTheme === %[1]q, 'text-faint': $shTheme !== %[1]q}", key)
}

// isPatchRequest reports whether Datastar made this request, which means the
// answer must be a patch stream and not a redirect. A plain form post (no JS,
// or JS still loading) keeps getting the redirect it always got.
func isPatchRequest(r *http.Request) bool {
	if r.Header.Get("Datastar-Request") != "" {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "text/event-stream")
}

// patchShellWithCookie re-renders the current page as if the given cookie were
// already stored and patches the chrome regions. Without overriding the cookie
// the re-render would paint the state the user just left behind.
func (u *UI) patchShellWithCookie(w http.ResponseWriter, r *http.Request, path, name, value string) {
	// These endpoints live outside the authenticated group because the login
	// page switches theme too. Rendering a page is only for a session: without
	// one the cookie is already stored, so answer with no patch at all (#396).
	authed, ok := u.Auth.WithSessionUser(r)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	r = authed
	// Repuestos en cascada. Un hub no tiene panel propio, así que pedir "/"
	// devolvía nil y la respuesta era un 400: el marco no se parcheaba y el
	// menú se quedaba a medio plegar, con las etiquetas largas dentro del
	// raíl. Su hogar es el resumen.
	candidatos := []string{safeNext(path)}
	if u.HubMode {
		candidatos = append(candidatos, "/hub")
	}
	candidatos = append(candidatos, "/")

	var handler http.HandlerFunc
	target := candidatos[0]
	for _, c := range candidatos {
		if h := u.pageHandler(c); h != nil {
			handler, target = h, c
			break
		}
	}
	if handler == nil {
		http.Error(w, "ruta desconocida", http.StatusBadRequest)
		return
	}
	r2 := r.Clone(r.Context())
	r2.Method = http.MethodGet
	r2.URL.Path = target
	r2.URL.RawQuery = ""
	r2.Body = http.NoBody
	setCookieOn(r2, name, value)

	rec := httptest.NewRecorder()
	handler(rec, r2)
	if rec.Code != http.StatusOK {
		http.Error(w, "error al renderizar", http.StatusInternalServerError)
		return
	}
	u.patchRegions(w, r, rec.Body.String(), false)
}

// setCookieOn replaces one cookie of a cloned request, keeping the rest.
func setCookieOn(r *http.Request, name, value string) {
	kept := make([]string, 0, 4)
	for _, c := range r.Cookies() {
		if c.Name != name {
			kept = append(kept, c.Name+"="+c.Value)
		}
	}
	if value != "" {
		kept = append(kept, name+"="+value)
	}
	r.Header.Del("Cookie")
	if len(kept) > 0 {
		r.Header.Set("Cookie", strings.Join(kept, "; "))
	}
}

// sidebarClassExpr keeps the aside itself in sync with the signal. The patched
// region is its inner HTML, so without this the rail content would land inside
// the expanded box while <main> had already slid to 64px: the menu covered the page
// until the next reload (measured in the browser).
// The fade while the rail markup is on its way is not here: this attribute
// is never re-rendered (only the inner region is patched), so an expression
// keyed on the first render kept sb-fade after the first fold and left the
// rail blank until a reload. The CSS compares data-nav with the data-sb mark of
// the patched <nav> instead.
func sidebarClassExpr() string {
	return "{'w-16': $shCollapsed, 'items-center': $shCollapsed, 'py-3': $shCollapsed, 'w-[var(--sb-w,max-content)]': !$shCollapsed, 'max-w-[280px]': !$shCollapsed}"
}

// sidebarNavAttrExpr keeps data-nav right. The view transition of the active
// item is scoped to [data-nav="side"]: the collapsed rail must not claim it,
// or two elements would share nav-active and the transition is cancelled.
func sidebarNavAttrExpr() string {
	return "$shCollapsed ? 'side-rail' : 'side'"
}

// ajustesThemeOptionClassExpr paints the selected card of the Appearance
// section, which posts to the same /theme endpoint.
func ajustesThemeOptionClassExpr(key string) string {
	return fmt.Sprintf("{'border-brand': $shTheme === %[1]q, 'bg-brand/5': $shTheme === %[1]q, "+
		"'border-app': $shTheme !== %[1]q, 'hover:border-brand/30': $shTheme !== %[1]q}", key)
}

// themeLabelClassExpr is the label colour of one Appearance card.
func themeLabelClassExpr(key string) string {
	return fmt.Sprintf("{'text-brand-ink': $shTheme === %[1]q, 'text-muted': $shTheme !== %[1]q}", key)
}

// loginShowPassExpr is the label of the password visibility button: it names
// the action the next click will do (#432).
func loginShowPassExpr(lang string) string {
	return "$showPass ? '" + jsQuote(T(lang, "login.hidePassword")) + "' : '" + jsQuote(T(lang, "login.showPassword")) + "'"
}
