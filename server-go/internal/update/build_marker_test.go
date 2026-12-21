package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestStatusFlagsHandCopiedBuild: una instalación respondió
// {"build":"1.7.1","version":"0.0.0-dev-274"}, es decir, un binario de
// desarrollo copiado a mano sobre un deploy cuyo marcador seguía nombrando la
// release. El actualizador comparaba solo el marcador contra releases/latest y
// decía "estás al día" sobre código que no era esa release (#279).
func TestStatusFlagsHandCopiedBuild(t *testing.T) {
	d := testDB(t)
	dir := t.TempDir()

	marker := filepath.Join(dir, ".release-id")
	if err := os.WriteFile(marker, []byte("1.7.1\n"), 0o644); err != nil {
		t.Fatalf("marker: %v", err)
	}
	old := Marker
	Marker = marker
	t.Cleanup(func() { Marker = old })

	// Caché de releases/latest: la release publicada es la misma que el marcador.
	raw, _ := json.Marshal(releaseEntry{At: time.Now().UnixMilli(), ID: "1.7.1"})
	if err := d.KVSet(cacheKey, string(raw)); err != nil {
		t.Fatalf("kv: %v", err)
	}

	oldBuilt := BuiltVersion
	t.Cleanup(func() { BuiltVersion = oldBuilt })

	BuiltVersion = "0.0.0-dev-274"
	st, err := GetStatus(d, dir)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !st.Mismatch {
		t.Fatalf("un binario dev sobre el marcador 1.7.1 no se señaló: %+v", st)
	}
	if !st.Available {
		t.Fatal("con el binario fuera de sitio hay algo que instalar: la release")
	}
	if st.Built != "0.0.0-dev-274" {
		t.Fatalf("built = %q", st.Built)
	}

	// Mismo escenario con el binario de la release: nada que señalar.
	BuiltVersion = "1.7.1"
	st, err = GetStatus(d, dir)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.Mismatch || st.Available {
		t.Fatalf("una instalación sana no debería señalar nada: %+v", st)
	}
}

func TestMarkerMismatch(t *testing.T) {
	cases := []struct {
		marker, built string
		want          bool
	}{
		{"1.7.1", "1.7.1", false},
		{"v1.7.1", "1.7.1", false},   // el prefijo v no es una discrepancia
		{" 1.7.1\n", "1.7.1", false}, // ni los espacios del fichero
		{"1.7.1", "0.0.0-dev-274", true},
		{"1.7.0", "1.7.1", true},
		{"", "1.7.1", false}, // sin marcador no hay nada que comparar
		{"1.7.1", "", false},
	}
	for _, c := range cases {
		if got := MarkerMismatch(c.marker, c.built); got != c.want {
			t.Fatalf("MarkerMismatch(%q, %q) = %v, esperado %v", c.marker, c.built, got, c.want)
		}
	}
}
