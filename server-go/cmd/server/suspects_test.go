package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"helios-server/internal/db"
)

func TestListChargerDuplicatesOnlyReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helios.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for day, kwh := range map[string]float64{"2026-03-29": 12, "2026-03-30": 8, "2026-03-31": 20} {
		if err := d.AddChargerKwh(day, "main", kwh, 0); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runListChargerDuplicates([]string{"-db", path}, &out); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "sospechosos: 1") || !strings.Contains(s, "2026-03-31 main: 20.00 kWh") {
		t.Errorf("output:\n%s", s)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("the database changed (%v)", err)
	}

	ro, err := db.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err := ro.KVSet("x", "y"); err == nil {
		t.Error("the read only database accepts writes")
	}
}

// Una ruta mal escrita no debe crear una base vacía y decir que no hay nada.
func TestListChargerDuplicatesMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no.db")
	if err := runListChargerDuplicates([]string{"-db", path}, &bytes.Buffer{}); err == nil {
		t.Fatal("a missing database must fail")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the database was created")
	}
}
