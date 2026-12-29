package main

import (
	"context"
	"net/http"
	"testing"
	"time"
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

type fakeTimeZone struct {
	tz    string
	err   error
	calls int
}

func (f *fakeTimeZone) TimeZone() (string, error) {
	f.calls++
	return f.tz, f.err
}

// TestApplyHATimeZoneFromHA (#426): la zona de Home Assistant se instala en
// time.Local para que días, backfill y etiquetas no vayan una hora antes en un
// host UTC.
func TestApplyHATimeZoneFromHA(t *testing.T) {
	oldLocal := time.Local
	t.Cleanup(func() { time.Local = oldLocal })
	t.Setenv("TZ", "")

	f := &fakeTimeZone{tz: "Europe/Madrid"}
	applyHATimeZone(f)
	if got := time.Local.String(); got != "Europe/Madrid" {
		t.Fatalf("time.Local = %q, want Europe/Madrid", got)
	}
	if f.calls != 1 {
		t.Fatalf("TimeZone calls = %d, want 1", f.calls)
	}
}

func TestApplyHATimeZoneRespectsTZ(t *testing.T) {
	oldLocal := time.Local
	t.Cleanup(func() { time.Local = oldLocal })
	t.Setenv("TZ", "UTC")

	f := &fakeTimeZone{tz: "Europe/Madrid"}
	applyHATimeZone(f)
	if time.Local != oldLocal {
		t.Fatalf("TZ should override HA timezone, got %q", time.Local.String())
	}
	if f.calls != 0 {
		t.Fatalf("TZ set should not ask HA, calls = %d", f.calls)
	}
}

func TestApplyHATimeZoneFallsBackOnError(t *testing.T) {
	oldLocal := time.Local
	t.Cleanup(func() { time.Local = oldLocal })
	t.Setenv("TZ", "")

	f := &fakeTimeZone{err: context.Canceled}
	applyHATimeZone(f)
	if time.Local != oldLocal {
		t.Fatalf("failed HA config should keep the host zone, got %q", time.Local.String())
	}
}

func TestApplyHATimeZoneRejectsBadLocation(t *testing.T) {
	oldLocal := time.Local
	t.Cleanup(func() { time.Local = oldLocal })
	t.Setenv("TZ", "")

	f := &fakeTimeZone{tz: "No/Existe"}
	applyHATimeZone(f)
	if time.Local != oldLocal {
		t.Fatalf("invalid location should keep the host zone, got %q", time.Local.String())
	}
}
