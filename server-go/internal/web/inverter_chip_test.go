package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInverterChipNotOnlineWithoutHA covers #346: with Home Assistant down (or
// not configured) the inverter cards on /inversores painted a green "Online"
// pill unconditionally. The chip is a state word, not a figure that degrades to
// zero, so it must not claim the inverter is online when nothing answered.
func TestInverterChipNotOnlineWithoutHA(t *testing.T) {
	_, r, _ := testUI(t)
	cookie := sessionCookie(t, doLogin(t, r, "nacho", "password1"))

	req := httptest.NewRequest("GET", "/inversores", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()

	if strings.Contains(body, "Online") {
		t.Fatal("el chip del inversor dice Online sin Home Assistant conectado")
	}
	if !strings.Contains(body, "Sin conexión") {
		t.Fatal("el chip del inversor debería decir Sin conexión sin Home Assistant")
	}
}

// TestInverterChipStates covers the three-state resolution: the pill must not
// merge "Home Assistant did not answer" (no claim) with "the inverter is not
// reporting" (useful, new signal).
func TestInverterChipStates(t *testing.T) {
	cases := []struct {
		name                            string
		connected, available, invOnline bool
		wantText, wantCls               string
	}{
		{"sin conexión", false, false, false, "Sin conexión", invChipOfflineCls},
		{"sin datos por entidad caída", true, false, true, "Sin datos", invChipNoDataCls},
		{"sin datos por scraper", true, true, false, "Sin datos", invChipNoDataCls},
		{"online", true, true, true, "Online", invChipOnlineCls},
	}
	for _, c := range cases {
		chip := inverterChip("es", c.connected, c.available, c.invOnline)
		if chip.Text != c.wantText {
			t.Fatalf("%s: texto = %q (esperado %q)", c.name, chip.Text, c.wantText)
		}
		if chip.Cls != c.wantCls {
			t.Fatalf("%s: cls = %q (esperado %q)", c.name, chip.Cls, c.wantCls)
		}
	}

	// Solo el estado online pulsa el punto.
	if !inverterChip("es", true, true, true).Live {
		t.Fatal("el chip online debería pulsar")
	}
	if inverterChip("es", false, true, true).Live {
		t.Fatal("sin conexión no debería pulsar")
	}
	if inverterChip("es", true, false, true).Live {
		t.Fatal("sin datos no debería pulsar")
	}
}

// TestInverterNoDataKeyInAllLocales guards the i18n parity of the new key. T
// falls back to the next language, so asking T would hide a missing catalog
// entry; reading the JSON files directly catches the hole in any language.
func TestInverterNoDataKeyInAllLocales(t *testing.T) {
	for _, lang := range []string{"es", "en", "zh-CN"} {
		raw, err := os.ReadFile(filepath.Join("locales", lang, "translation.json"))
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		var cat map[string]any
		if err := json.Unmarshal(raw, &cat); err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		inv, _ := cat["inverter"].(map[string]any)
		v, ok := inv["noData"].(string)
		if !ok || v == "" {
			t.Fatalf("%s: falta inverter.noData", lang)
		}
	}
}
