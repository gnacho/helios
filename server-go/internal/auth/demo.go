package auth

import (
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"helios-server/internal/lang"
)

// Demo mode (#415). A public demo shares one account whose credentials are
// shown on the login page, so that account is a plain "user" (admin-only
// settings are already refused for that role) and the few things a user can
// still change about itself are frozen: password, profile, avatar and API
// tokens. Otherwise the first visitor could lock everyone else out.

// IsDemoUser reports whether userID is the shared demo account.
func (a *Auth) IsDemoUser(userID string) bool {
	if a.DemoUser == "" || userID == "" {
		return false
	}
	u, err := a.DB.GetUserByID(userID)
	return err == nil && u != nil && u.Username == a.DemoUser
}

// DemoFrozen refuses the wrapped route for the demo account: 403 JSON on the
// API, a redirect to the settings page with an explanatory flag on the UI.
// It must run after RequireAuth / RequireAuthRedirect.
func (a *Auth) DemoFrozen(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if uid, _ := UserIDFrom(r.Context()); a.IsDemoUser(uid) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "demo"})
				return
			}
			http.Redirect(w, r, "/settings?err=demo", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// EnsureDemoUser creates the demo account, or repairs it: role back to
// "user" and the published password restored. Run at startup so the demo
// heals itself on every restart.
func (a *Auth) EnsureDemoUser(username, password string) (changed bool, err error) {
	existing, err := a.DB.GetUserByUsername(username)
	if err != nil {
		return false, err
	}
	if existing == nil {
		_, err := a.RegisterUser(username, password, lang.Default, "user")
		return err == nil, err
	}
	if existing.Role != "user" {
		if _, err := a.DB.Exec(`UPDATE users SET role = 'user' WHERE id = ?`, existing.ID); err != nil {
			return false, err
		}
		changed = true
	}
	if bcrypt.CompareHashAndPassword([]byte(existing.PasswordHash), []byte(password)) != nil {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), 10)
		if err != nil {
			return changed, err
		}
		if err := a.DB.UpdateUserPasswordAndRevokeSessions(existing.ID, string(hash), ""); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}
