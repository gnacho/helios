package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestNavDirFrom: la direccion del deslizamiento lateral movil sale del
// Referer comparado con la pagina actual en el orden del menu; cruzar entre el
// tablero del hub y una instalacion va hacia delante o hacia atras (#450).
func TestNavDirFrom(t *testing.T) {
	req := func(referer string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "https://helios.example/history", nil)
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		return r
	}
	cases := []struct {
		name string
		p    pageProps
		ref  string
		want string
	}{
		{"menu hacia adelante", pageProps{Path: "/history"}, "https://helios.example/", "forward"},
		{"menu hacia atras", pageProps{Path: "/"}, "https://helios.example/history", "back"},
		{"misma pagina", pageProps{Path: "/history"}, "https://helios.example/history", ""},
		{"sin referer", pageProps{Path: "/history"}, "", ""},
		{"otro host", pageProps{Path: "/history"}, "https://otro.example/", ""},
		{"hub tablero a instalacion", pageProps{Path: "/hub/mandor", HubOnly: true}, "https://helios.example/hub", "forward"},
		{"hub instalacion a tablero", pageProps{Path: "/hub", HubOnly: true}, "https://helios.example/hub/mandor", "back"},
		{"hub subpagina de instalacion", pageProps{Path: "/hub/mandor/history", SiteBase: "/hub/mandor", HubOnly: true}, "https://helios.example/hub/mandor", "forward"},
		{"hub subpagina hacia atras", pageProps{Path: "/hub/mandor", SiteBase: "/hub/mandor", HubOnly: true}, "https://helios.example/hub/mandor/history", "back"},
	}
	for _, c := range cases {
		if got := navDirFrom(c.p, req(c.ref)); got != c.want {
			t.Errorf("%s: NavDir = %q, esperado %q", c.name, got, c.want)
		}
	}
}
