package hub

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeSite serves the three endpoints a detail page reads, recording the
// Authorization header it was given.
func fakeSite(t *testing.T, seen *string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/solar/live", func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.Header.Get("Authorization")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"connected":true,"production":2.5,"soc":78,"batteryPower":-0.4,"at":735}`))
	})
	mux.HandleFunc("/api/solar/day", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("date") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"date":"2026-12-22","estimated":false,"points":[{"min":600,"solis":1.2}]}`))
	})
	mux.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"topology":{"inverters":[{"key":"solis","name":"Solis"}]}}`))
	})
	return httptest.NewServer(mux)
}

func TestSiteClientSendsTokenAndReadsLive(t *testing.T) {
	var auth string
	srv := fakeSite(t, &auth)
	defer srv.Close()

	c := NewSiteClient(srv.URL, "hx_abc_def")
	live, err := c.Live(context.Background())
	if err != nil {
		t.Fatalf("live: %v", err)
	}
	if auth != "Bearer hx_abc_def" {
		t.Fatalf("cabecera enviada %q", auth)
	}
	if !live.Connected {
		t.Fatal("connected debería ser true")
	}
	if live.Live.Production != 2.5 || live.Live.Soc != 78 {
		t.Fatalf("cifras mal decodificadas: %+v", live.Live)
	}
}

func TestSiteClientDayAndTopology(t *testing.T) {
	srv := fakeSite(t, nil)
	defer srv.Close()
	c := NewSiteClient(srv.URL+"/", "t")

	series, err := c.Day(context.Background(), "2026-12-22")
	if err != nil {
		t.Fatalf("day: %v", err)
	}
	if len(series.Points) != 1 {
		t.Fatalf("puntos: %d", len(series.Points))
	}
	topo, err := c.Topology(context.Background())
	if err != nil {
		t.Fatalf("topology: %v", err)
	}
	if len(topo.Inverters) != 1 || topo.Inverters[0].Key != "solis" {
		t.Fatalf("topología: %+v", topo.Inverters)
	}
}

// A trailing slash in the stored URL must not produce a double slash, which
// some reverse proxies answer with a redirect instead of the payload.
func TestSiteClientTrimsTrailingSlash(t *testing.T) {
	c := NewSiteClient("https://example.test/", "t")
	if strings.HasSuffix(c.BaseURL, "/") {
		t.Fatalf("BaseURL conserva la barra: %q", c.BaseURL)
	}
}

func TestSiteClientClassifiesStatus(t *testing.T) {
	cases := []struct {
		status       int
		unauthorized bool
	}{
		{http.StatusUnauthorized, true},
		{http.StatusForbidden, true},
		{http.StatusServiceUnavailable, false},
		{http.StatusInternalServerError, false},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
		}))
		_, err := NewSiteClient(srv.URL, "t").Live(context.Background())
		srv.Close()
		if err == nil {
			t.Fatalf("status %d: se esperaba error", tc.status)
		}
		var httpErr *SiteHTTPError
		if !errors.As(err, &httpErr) {
			t.Fatalf("status %d: error de tipo inesperado %T", tc.status, err)
		}
		if httpErr.Status != tc.status {
			t.Fatalf("status registrado %d, esperado %d", httpErr.Status, tc.status)
		}
		if httpErr.Unauthorized() != tc.unauthorized {
			t.Fatalf("status %d: Unauthorized()=%v", tc.status, httpErr.Unauthorized())
		}
	}
}

func TestSiteClientRejectsGarbage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>no soy json</html>"))
	}))
	defer srv.Close()
	if _, err := NewSiteClient(srv.URL, "t").Live(context.Background()); err == nil {
		t.Fatal("una respuesta que no es JSON debe fallar")
	}
}

func TestSiteClientNeedsAddress(t *testing.T) {
	if _, err := NewSiteClient("", "t").Live(context.Background()); err == nil {
		t.Fatal("sin dirección debe fallar en vez de pedir a localhost")
	}
}
