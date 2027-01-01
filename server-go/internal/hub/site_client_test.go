package hub

import (
	"context"
	"errors"
	"fmt"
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
		_, _ = w.Write([]byte(`{"date":"2026-12-22","estimated":false,"points":[{"t":600,"solis":1.2,"production":1.2,"consumption":0.9,"soc":55}]}`))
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
	// The payload is solar.DayPoint itself: the minute is "t" and the power is
	// "production". Decoding it by eye would leave a series of silent zeros.
	if series.Points[0].T != 600 || series.Points[0].Production != 1.2 {
		t.Fatalf("punto mal decodificado: %+v", series.Points[0])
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

// The history endpoint answers camelCase keys, which are not the snake_case
// shape db.DailyRow serialises to: decoding it straight would silently produce
// a row of zeros.
func TestSiteClientHistoryDecodesCamelCase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("from") == "" || r.URL.Query().Get("to") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"total":1,"days":[{"date":"2026-12-21","productionKwh":18.3,` +
			`"consumptionKwh":12.1,"gridImportKwh":3.4,"gridExportKwh":7.2,` +
			`"batteryChargedKwh":5.1,"batteryDischargedKwh":4.8,"solisKwh":18.3,"foxKwh":0}]}`))
	}))
	defer srv.Close()

	rows, err := NewSiteClient(srv.URL, "t").History(context.Background(), "2026-12-01", "2026-12-21")
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("filas: %d", len(rows))
	}
	r0 := rows[0]
	if r0.Date != "2026-12-21" {
		t.Fatalf("fecha: %q", r0.Date)
	}
	if r0.ProductionKwh == nil || *r0.ProductionKwh != 18.3 {
		t.Fatalf("producción mal decodificada: %+v", r0.ProductionKwh)
	}
	if r0.BatteryDischargedKwh == nil || *r0.BatteryDischargedKwh != 4.8 {
		t.Fatalf("descarga mal decodificada: %+v", r0.BatteryDischargedKwh)
	}
}

// A long history arrives in pages: stopping at the first one would silently cut
// the year view short.
func TestSiteClientHistoryFollowsPagination(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		offset := r.URL.Query().Get("offset")
		if offset == "0" {
			var b strings.Builder
			b.WriteString(`{"total":1001,"days":[`)
			for i := 0; i < 1000; i++ {
				if i > 0 {
					b.WriteByte(',')
				}
				fmt.Fprintf(&b, `{"date":"2024-01-01","productionKwh":%d}`, i)
			}
			b.WriteString(`]}`)
			_, _ = w.Write([]byte(b.String()))
			return
		}
		_, _ = w.Write([]byte(`{"total":1001,"days":[{"date":"2026-12-21","productionKwh":1}]}`))
	}))
	defer srv.Close()

	rows, err := NewSiteClient(srv.URL, "t").History(context.Background(), "2024-01-01", "2026-12-21")
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(rows) != 1001 {
		t.Fatalf("filas: %d (esperadas 1001)", len(rows))
	}
	if calls != 2 {
		t.Fatalf("peticiones: %d (esperadas 2)", calls)
	}
}

// The euros and the CO2 of an installation must be computed with that
// installation's tariffs: reading them is what makes that possible.
func TestSiteClientInstallReadsPrices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"topology":{"inverters":[{"key":"fox","name":"Fox"}]},` +
			`"priceImportEur":0.21,"priceExportEur":0.07,"co2KgPerKwh":0.25}`))
	}))
	defer srv.Close()

	in, err := NewSiteClient(srv.URL, "t").Install(context.Background())
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if in.Prices.PriceImport != 0.21 || in.Prices.PriceExport != 0.07 || in.Prices.Co2PerKwh != 0.25 {
		t.Fatalf("tarifas: %+v", in.Prices)
	}
	if len(in.Topology.Inverters) != 1 {
		t.Fatalf("topología: %+v", in.Topology.Inverters)
	}
}

// The pages use the charger and inverter keys as signal names, so a key that
// an installation would never publish is refused.
func TestSiteClientRefusesUnknownKeyFormat(t *testing.T) {
	const bad = `x'+y`
	mux := http.NewServeMux()
	mux.HandleFunc("/api/charger/state", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"active":true,"chargers":[{"key":"main"},{"key":%q}]}`, bad)
	})
	mux.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"topology":{"inverters":[{"key":"solis"},{"key":%q}]}}`, bad)
	})
	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"topology":{"inverters":[{"key":%q}]}}`, bad)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewSiteClient(srv.URL, "t")

	if st, err := c.ChargerState(context.Background()); err == nil {
		t.Errorf("charger state accepted: %+v", st)
	}
	if in, err := c.Install(context.Background()); err == nil {
		t.Errorf("install accepted: %+v", in.Topology.Inverters)
	}
	if s, err := c.Settings(context.Background()); err == nil {
		t.Errorf("settings accepted: %+v", s.Topology.Inverters)
	}
}
