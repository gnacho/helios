//go:build linux

package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runUpdateScript runs the real script against a temporary layout, with curl
// and logger replaced by stubs: curl fails, so a run that gets past the
// auto-update gate stops at the version lookup instead of reaching GitHub.
func runUpdateScript(t *testing.T, flags ...string) (string, int) {
	t.Helper()
	root := t.TempDir()
	opt := filepath.Join(root, "opt")
	bin := filepath.Join(root, "bin")
	for _, d := range []string{filepath.Join(opt, "data"), filepath.Join(opt, "server"), bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range flags {
		if err := os.WriteFile(filepath.Join(opt, "data", f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"curl": "exit 6", "logger": "exit 0"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", scriptPath(t))
	vars := []string{"PATH=" + bin + ":/usr/bin:/bin", "HELIOS_OPT_DIR=" + opt, "TMPDIR=" + root}
	cmd.Env = vars
	out, _ := cmd.CombinedOutput()
	return string(out), cmd.ProcessState.ExitCode()
}

// A timer run must not install anything once the admin has turned automatic
// updates off; a run the admin asked for from the app still goes ahead.
func TestDeployScriptHonoursAutoUpdateOff(t *testing.T) {
	out, code := runUpdateScript(t, ".auto-update-off")
	if code != 0 || !strings.Contains(out, "autoactualizar desactivado") {
		t.Fatalf("pasada del timer con autoactualizar desactivado: exit %d, salida %q", code, out)
	}

	out, code = runUpdateScript(t, ".auto-update-off", ".update-requested")
	if strings.Contains(out, "autoactualizar desactivado") || code == 0 {
		t.Fatalf("una petición desde la app debe seguir adelante: exit %d, salida %q", code, out)
	}

	out, code = runUpdateScript(t)
	if strings.Contains(out, "autoactualizar desactivado") || code == 0 {
		t.Fatalf("sin fichero el timer debe intentar actualizar: exit %d, salida %q", code, out)
	}
}
