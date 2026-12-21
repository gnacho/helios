//go:build linux

package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// El rollback movia el backup sobre el binario vivo sin devolverle el modo. Los
// backups se crean a proposito en 0700 root:root para que el servicio no pueda
// tocarlos, asi que cualquier rollback dejaba corriendo un binario que un
// servicio no-root no puede ejecutar: la vuelta atras no podia funcionar.
func TestDeployScriptRestoresBinaryModeOnRollback(t *testing.T) {
	src := readScript(t)
	idx := strings.Index(src, "ROLLBACK")
	if idx < 0 {
		t.Fatal("no se encuentra el bloque de rollback")
	}
	rollback := src[idx:]
	if !strings.Contains(rollback, "ensure_bin_access") {
		t.Fatal("el rollback no restaura los modos del binario y el marcador")
	}
}

// Un rollback que no levanta el servicio deja la instalacion caida y en
// silencio: tiene que quedar dicho en el log.
func TestDeployScriptChecksServiceAfterRollback(t *testing.T) {
	src := readScript(t)
	rollback := src[strings.Index(src, "ROLLBACK"):]
	if !strings.Contains(rollback, "is-active") {
		t.Fatal("el rollback no comprueba que el servicio haya vuelto a arrancar")
	}
}

// El chmod 0750 del directorio del binario solo deja pasar al servicio cuando el
// grupo es el suyo. Darlo por hecho dejaba al usuario del servicio sin acceso a
// su propio WorkingDirectory (systemd falla con 200/CHDIR).
func TestDeployScriptSetsBinDirGroupToServiceGroup(t *testing.T) {
	src := readScript(t)
	if !strings.Contains(src, "svc_group") {
		t.Fatal("el script no resuelve el grupo del servicio")
	}
	if !strings.Contains(src, "chown \"root:$_group\" \"$OPT_DIR/server\"") {
		t.Fatal("el directorio del binario no se asigna al grupo del servicio antes del chmod 0750")
	}
	if !strings.Contains(src, "check_bin_access") {
		t.Fatal("el script no comprueba que el servicio pueda ejecutar el binario instalado")
	}
}

// Comprobacion funcional de ensure_bin_access: con el binario y el directorio
// en 0700 root:root (el estado en el que los dejaba un rollback), la funcion
// tiene que devolverlos a 0755/0750.
func TestEnsureBinAccessFixesModes(t *testing.T) {
	script := scriptPath(t)
	root := t.TempDir()
	serverDir := filepath.Join(root, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	bin := filepath.Join(serverDir, "helios-go")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatalf("write bin: %v", err)
	}
	marker := filepath.Join(root, ".release-id")
	if err := os.WriteFile(marker, []byte("1.0.0"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	// Se carga solo la parte de funciones del script (hasta el primer comando
	// ejecutable) y se invoca ensure_bin_access con un usuario de servicio
	// simulado, sin systemd ni root.
	prelude := `
OPT_DIR=` + root + `
BIN=` + bin + `
MARKER=` + marker + `
ROOT_OWNED_MODE=0755
SERVICE_NAME=helios-go
svc_user() { printf '%s' helios; }
svc_group() { printf '%s' helios; }
`
	body := extractFunc(t, readScript(t), "ensure_bin_access")
	cmd := exec.Command("sh", "-c", prelude+body+"\nensure_bin_access\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ensure_bin_access: %v\n%s (script %s)", err, out, script)
	}

	di, err := os.Stat(serverDir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if di.Mode().Perm() != 0o750 {
		t.Fatalf("directorio del binario = %o, esperado 750", di.Mode().Perm())
	}
	bi, err := os.Stat(bin)
	if err != nil {
		t.Fatalf("stat bin: %v", err)
	}
	if bi.Mode().Perm() != 0o755 {
		t.Fatalf("binario = %o, esperado 755: un servicio no-root no puede ejecutarlo", bi.Mode().Perm())
	}
	mi, err := os.Stat(marker)
	if err != nil {
		t.Fatalf("stat marker: %v", err)
	}
	if mi.Mode().Perm() != 0o644 {
		t.Fatalf("marcador = %o, esperado 644: el servicio no puede leer su propia version", mi.Mode().Perm())
	}
}

// extractFunc devuelve el cuerpo de una funcion sh del script, de su cabecera
// hasta la primera linea que cierra con "}" en la columna cero.
func extractFunc(t *testing.T, src, name string) string {
	t.Helper()
	start := strings.Index(src, name+"() {")
	if start < 0 {
		t.Fatalf("funcion %s no encontrada en el script", name)
	}
	rest := src[start:]
	end := strings.Index(rest, "\n}\n")
	if end < 0 {
		t.Fatalf("no se encuentra el final de %s", name)
	}
	return rest[:end+3]
}
