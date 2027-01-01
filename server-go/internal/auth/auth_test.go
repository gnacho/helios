package auth

import (
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"helios-server/internal/db"
)

func TestLoginRateLimitCannotBeBypassedWithXFF(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	a := &Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}

	for i := 0; i < 5; i++ {
		r := httptest.NewRequest("POST", "/api/auth/login", nil)
		r.RemoteAddr = "198.51.100.7:4321"
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", 10+i))
		if err := a.RegisterLoginFail(r, "nacho"); err != nil {
			t.Fatalf("register failure %d: %v", i, err)
		}
	}

	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = "198.51.100.7:4321"
	r.Header.Set("X-Forwarded-For", "203.0.113.99")
	if !a.LoginRateLimited(r) {
		t.Fatal("login rate limit bypassed by changing X-Forwarded-For")
	}
}

func TestRegisterLoginFailPrunesStaleAttempts(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	staleIP := "198.51.100.10"
	stale := time.Now().Add(-25 * time.Hour).UnixMilli()
	if _, err := d.Exec(`INSERT INTO login_attempts (ip, attempts, locked_until) VALUES (?, 2, ?)`, staleIP, stale); err != nil {
		t.Fatalf("insert stale attempt: %v", err)
	}

	a := &Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = "198.51.100.11:4321"
	if err := a.RegisterLoginFail(r, "nacho"); err != nil {
		t.Fatalf("register failure: %v", err)
	}

	var count int
	if err := d.QueryRow(`SELECT COUNT(*) FROM login_attempts WHERE ip = ?`, staleIP).Scan(&count); err != nil {
		t.Fatalf("count stale attempts: %v", err)
	}
	if count != 0 {
		t.Fatalf("stale login attempts = %d, want 0", count)
	}
}

func TestLoginRateLimitResetsAfterWindow(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	ip := "198.51.100.12"
	expired := time.Now().Add(-time.Minute).UnixMilli()
	if _, err := d.Exec(`INSERT INTO login_attempts (ip, attempts, locked_until) VALUES (?, 5, ?)`, ip, expired); err != nil {
		t.Fatalf("insert expired attempt: %v", err)
	}

	a := &Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = ip + ":4321"
	if a.LoginRateLimited(r) {
		t.Fatal("expired window still locked")
	}
	if err := a.RegisterLoginFail(r, "nacho"); err != nil {
		t.Fatalf("register failure: %v", err)
	}
	if a.LoginRateLimited(r) {
		t.Fatal("one failure after expiry immediately re-locked the IP")
	}
}

func TestClientIPUsesForwardedForBehindTrustedProxy(t *testing.T) {
	networks, err := ParseTrustedProxies([]string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("parse trusted proxies: %v", err)
	}
	a := &Auth{TrustedProxies: networks}
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = "127.0.0.1:4321"
	r.Header.Set("X-Forwarded-For", "198.51.100.7")

	if got := a.clientIP(r); got != "198.51.100.7" {
		t.Fatalf("clientIP = %q, want %q", got, "198.51.100.7")
	}
}

func TestClientIPSkipsTrustedProxyHops(t *testing.T) {
	networks, err := ParseTrustedProxies([]string{"127.0.0.1", "10.0.0.0/8"})
	if err != nil {
		t.Fatalf("parse trusted proxies: %v", err)
	}
	a := &Auth{TrustedProxies: networks}
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = "127.0.0.1:4321"
	r.Header.Set("X-Forwarded-For", "198.51.100.7, 10.1.2.3")

	if got := a.clientIP(r); got != "198.51.100.7" {
		t.Fatalf("clientIP = %q, want %q", got, "198.51.100.7")
	}
}

func TestClientIPFallsBackOnMalformedChain(t *testing.T) {
	networks, err := ParseTrustedProxies([]string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("parse trusted proxies: %v", err)
	}
	a := &Auth{TrustedProxies: networks}
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = "127.0.0.1:4321"
	r.Header.Set("X-Forwarded-For", "198.51.100.7, not-an-ip")

	if got := a.clientIP(r); got != "127.0.0.1" {
		t.Fatalf("clientIP = %q, want %q", got, "127.0.0.1")
	}
}

func TestParseTrustedProxiesRejectsInvalidEntry(t *testing.T) {
	if _, err := ParseTrustedProxies([]string{"not-an-ip"}); err == nil {
		t.Fatal("ParseTrustedProxies accepted an invalid entry")
	}
}

// TestLoginLockLastsFiveMinutesFromFifthFailure: even when the 5 failures
// happen at the very end of the counting window, the block lasts 5 minutes
// from the 5th one (#432).
func TestLoginLockLastsFiveMinutesFromFifthFailure(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	ip := "198.51.100.30"
	r := httptest.NewRequest("POST", "/login", nil)
	r.RemoteAddr = ip + ":4321"
	a := &Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	for i := 0; i < 4; i++ {
		if err := a.RegisterLoginFail(r, "nacho"); err != nil {
			t.Fatalf("fail %d: %v", i, err)
		}
	}
	// The counting window is about to expire: the old code left the lock with
	// almost no time left. 30 s of margin (against the 5-minute window) keeps
	// the 5th failure inside the window even on a slow -race run.
	now := time.Now().UnixMilli()
	if _, err := d.Exec(`UPDATE login_attempts SET locked_until = ? WHERE ip = ?`, now+30*1000, ip); err != nil {
		t.Fatalf("update window: %v", err)
	}
	if err := a.RegisterLoginFail(r, "nacho"); err != nil {
		t.Fatalf("fifth fail: %v", err)
	}
	if !a.LoginRateLimited(r) {
		t.Fatal("the 5th failure did not lock the IP")
	}
	var lockedUntil int64
	if err := d.QueryRow(`SELECT locked_until FROM login_attempts WHERE ip = ?`, ip).Scan(&lockedUntil); err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if lockedUntil < now+4*60*1000 {
		t.Fatalf("lock ends too soon: %d ms from now", lockedUntil-now)
	}
}

// A successful sign-in only forgets the failures of that account: those of
// others from the same address still add up to the lock.
func TestLoginOkKeepsFailuresOfOtherAccounts(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	a := &Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = "198.51.100.7:4321"
	fail := func(username string, n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			if err := a.RegisterLoginFail(r, username); err != nil {
				t.Fatalf("fail: %v", err)
			}
		}
	}
	ok := func(username string) {
		t.Helper()
		if err := a.LoginOk(r, username); err != nil {
			t.Fatalf("ok: %v", err)
		}
	}

	// Own mistakes are forgotten, as many times as needed.
	for i := 0; i < 3; i++ {
		fail("ana", 4)
		ok("ana")
		if a.LoginRateLimited(r) {
			t.Fatal("locked by failures the same account already cleared")
		}
	}

	fail("luis", 4)
	fail("ana", 0)
	ok("ana")
	if a.LoginRateLimited(r) {
		t.Fatal("locked before the limit")
	}
	fail("luis", 1)
	if !a.LoginRateLimited(r) {
		t.Fatal("another account signing in cleared the failures")
	}
}

// The failures of an account that the address window already forgot must not be
// taken off the new window.
func TestLoginOkOnlyTakesOffTheCurrentWindow(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	a := &Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	const ip = "198.51.100.7"
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.RemoteAddr = ip + ":4321"
	fail := func(u string, n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			if err := a.RegisterLoginFail(r, u); err != nil {
				t.Fatal(err)
			}
		}
	}
	fail("luis", 1)
	fail("ana", 3)
	// The address window ends; the one of ana started later and is still open.
	if _, err := d.Exec(`UPDATE login_attempts SET locked_until = ? WHERE ip = ?`, time.Now().UnixMilli()-1, ip); err != nil {
		t.Fatal(err)
	}
	fail("luis", 4)
	if err := a.LoginOk(r, "ana"); err != nil {
		t.Fatal(err)
	}
	fail("luis", 1)
	if !a.LoginRateLimited(r) {
		t.Fatal("five failures in the window and not locked")
	}
}
