package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"helios-server/internal/ha"
)

func TestNewHTTPServerHasResourceLimits(t *testing.T) {
	srv := newHTTPServer(":8080", http.NewServeMux())

	if srv.Addr != ":8080" {
		t.Fatalf("Addr = %q, want %q", srv.Addr, ":8080")
	}
	if srv.ReadHeaderTimeout != 5*time.Second {
		t.Fatalf("ReadHeaderTimeout = %s, want %s", srv.ReadHeaderTimeout, 5*time.Second)
	}
	if srv.ReadTimeout != 60*time.Second {
		t.Fatalf("ReadTimeout = %s, want %s", srv.ReadTimeout, 60*time.Second)
	}
	if srv.IdleTimeout != 60*time.Second {
		t.Fatalf("IdleTimeout = %s, want %s", srv.IdleTimeout, 60*time.Second)
	}
	if srv.MaxHeaderBytes != 64<<10 {
		t.Fatalf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, 64<<10)
	}
	if srv.WriteTimeout != 0 {
		t.Fatalf("WriteTimeout = %s, want 0 for SSE", srv.WriteTimeout)
	}
}

// TestApplyHATimeZoneFromHA (#426): la zona de Home Assistant se instala en
// time.Local para que días, backfill y etiquetas no vayan una hora antes en un
// host UTC.
func TestApplyHATimeZoneFromHA(t *testing.T) {
	oldLocal := time.Local
	t.Cleanup(func() { time.Local = oldLocal })
	t.Setenv("TZ", "")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/config" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "bad", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"time_zone":"Europe/Madrid","location_name":"Casa"}`))
	}))
	defer srv.Close()

	applyHATimeZone(ha.NewClient(srv.URL, "tok"))
	if got := time.Local.String(); got != "Europe/Madrid" {
		t.Fatalf("time.Local = %q, want Europe/Madrid", got)
	}
}

func TestApplyHATimeZoneRespectsTZ(t *testing.T) {
	oldLocal := time.Local
	t.Cleanup(func() { time.Local = oldLocal })
	t.Setenv("TZ", "UTC")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"time_zone":"Europe/Madrid"}`))
	}))
	defer srv.Close()

	applyHATimeZone(ha.NewClient(srv.URL, "tok"))
	if time.Local != oldLocal {
		t.Fatalf("TZ should override HA timezone, got %q", time.Local.String())
	}
}

func TestApplyHATimeZoneFallsBackOnError(t *testing.T) {
	oldLocal := time.Local
	t.Cleanup(func() { time.Local = oldLocal })
	t.Setenv("TZ", "")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	defer srv.Close()

	applyHATimeZone(ha.NewClient(srv.URL, "tok"))
	if time.Local != oldLocal {
		t.Fatalf("failed HA config should keep the host zone, got %q", time.Local.String())
	}
}
