package update

import (
	"os"
	"path/filepath"
	"testing"
)

// Sin fichero, activado: las instalaciones que ya existían siguen
// actualizándose solas tras recibir el interruptor.
func TestAutoUpdateDefaultsOnAndToggles(t *testing.T) {
	dir := t.TempDir()
	if !AutoEnabled(dir) {
		t.Fatal("sin fichero el autoactualizar debe estar activado")
	}
	if err := SetAuto(dir, false); err != nil {
		t.Fatalf("desactivar: %v", err)
	}
	if AutoEnabled(dir) {
		t.Fatal("tras desactivarlo sigue activado")
	}
	if _, err := os.Stat(filepath.Join(dir, ".auto-update-off")); err != nil {
		t.Fatalf("el script lee el fichero .auto-update-off y no está: %v", err)
	}
	if err := SetAuto(dir, true); err != nil {
		t.Fatalf("activar: %v", err)
	}
	if !AutoEnabled(dir) {
		t.Fatal("tras activarlo sigue desactivado")
	}
	// Activar dos veces no es un error.
	if err := SetAuto(dir, true); err != nil {
		t.Fatalf("activar de nuevo: %v", err)
	}
}
