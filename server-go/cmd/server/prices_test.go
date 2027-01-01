package main

import (
	"path/filepath"
	"testing"

	"helios-server/internal/db"
	"helios-server/internal/solar"
)

func TestStoredPrices(t *testing.T) {
	defaults := solar.PriceConfig{PriceImport: 0.15, PriceExport: 0.08, Co2PerKwh: 0.25}
	for stored, want := range map[string]solar.PriceConfig{
		"0":    {},
		"0.3":  {PriceImport: 0.3, PriceExport: 0.3, Co2PerKwh: 0.3},
		"":     defaults,
		"-1":   defaults,
		"NaN":  defaults,
		"+Inf": defaults,
		"x":    defaults,
	} {
		d, err := db.Open(filepath.Join(t.TempDir(), "helios.db"))
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"priceImportEur", "priceExportEur", "co2Factor"} {
			if err := d.KVSet(key, stored); err != nil {
				t.Fatal(err)
			}
		}
		got := defaults
		applyStoredPrices(d, &got)
		if got != want {
			t.Errorf("stored %q: %+v, want %+v", stored, got, want)
		}
		d.Close()
	}
}
