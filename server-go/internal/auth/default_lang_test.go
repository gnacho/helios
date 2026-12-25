package auth

import (
	"path/filepath"
	"testing"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/lang"
)

// A user created without a language gets the installation default (#383),
// and one created with a language keeps it.
func TestRegisterUserUsesTheDefaultLanguage(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	defer func(prev string) { lang.Default = prev }(lang.Default)
	lang.Default = "en"
	a := &Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "s"}
	for name, in := range map[string]string{"sin": "", "con": "es"} {
		u, err := a.RegisterUser(name, "password1", in, "user")
		if err != nil || u == nil {
			t.Fatalf("register %s: %v", name, err)
		}
		got, _ := d.UserLanguage(u.ID)
		want := in
		if want == "" {
			want = "en"
		}
		if got != want {
			t.Errorf("%s: idioma %q, want %q", name, got, want)
		}
	}
}
