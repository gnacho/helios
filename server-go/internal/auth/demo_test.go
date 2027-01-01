package auth

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"helios-server/internal/db"
)

func newDemoTestAuth(t *testing.T) *Auth {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "demo.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return &Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret", DemoUser: "demo"}
}

func TestEnsureDemoUserCreatesAndRepairs(t *testing.T) {
	a := newDemoTestAuth(t)
	if changed, err := a.EnsureDemoUser("demo", "demo1234"); err != nil || !changed {
		t.Fatalf("create: changed=%v err=%v", changed, err)
	}
	u, _ := a.DB.GetUserByUsername("demo")
	if u == nil || u.Role != "user" {
		t.Fatalf("demo account should be a plain user, got %+v", u)
	}
	if changed, err := a.EnsureDemoUser("demo", "demo1234"); err != nil || changed {
		t.Fatalf("second run should be a no-op: changed=%v err=%v", changed, err)
	}

	// Someone made it admin and changed the password: startup repairs both.
	if _, err := a.DB.Exec(`UPDATE users SET role = 'admin' WHERE id = ?`, u.ID); err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("hijacked"), 4)
	if err := a.DB.UpdateUserPasswordAndRevokeSessions(u.ID, string(hash), ""); err != nil {
		t.Fatal(err)
	}
	if changed, err := a.EnsureDemoUser("demo", "demo1234"); err != nil || !changed {
		t.Fatalf("repair: changed=%v err=%v", changed, err)
	}
	u, _ = a.DB.GetUserByUsername("demo")
	if u.Role != "user" {
		t.Fatalf("role not repaired: %s", u.Role)
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("demo1234")) != nil {
		t.Fatal("password not restored")
	}
}

func TestDemoFrozenBlocksOnlyTheDemoAccount(t *testing.T) {
	a := newDemoTestAuth(t)
	if _, err := a.EnsureDemoUser("demo", "demo1234"); err != nil {
		t.Fatal(err)
	}
	demo, _ := a.DB.GetUserByUsername("demo")
	other, err := a.RegisterUser("alice", "alice1234", "", "user")
	if err != nil || other == nil {
		t.Fatalf("register: %v", err)
	}
	reached := false
	h := a.DemoFrozen(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusNoContent)
	}))
	call := func(path, userID string) *httptest.ResponseRecorder {
		reached = false
		r := httptest.NewRequest("POST", path, nil)
		r = r.WithContext(withUserID(r.Context(), userID))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := call("/api/auth/password", demo.ID); w.Code != http.StatusForbidden || reached {
		t.Fatalf("API demo: code=%d reached=%v", w.Code, reached)
	}
	if w := call("/settings/password", demo.ID); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/settings?err=demo" || reached {
		t.Fatalf("UI demo: code=%d loc=%q reached=%v", w.Code, w.Header().Get("Location"), reached)
	}
	if w := call("/api/auth/password", other.ID); w.Code != http.StatusNoContent || !reached {
		t.Fatalf("other user must pass: code=%d reached=%v", w.Code, reached)
	}

	// Demo mode off: nobody is frozen.
	a.DemoUser = ""
	if w := call("/settings/password", demo.ID); w.Code != http.StatusNoContent || !reached {
		t.Fatalf("demo off must pass: code=%d", w.Code)
	}
}
