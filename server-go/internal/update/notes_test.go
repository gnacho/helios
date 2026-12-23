package update

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func changelogScript(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs("../../../deploy/changelog-section.sh")
	if err != nil {
		t.Fatalf("abs script: %v", err)
	}
	return path
}

func changelogPath(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs("../../../CHANGELOG.md")
	if err != nil {
		t.Fatalf("abs changelog: %v", err)
	}
	return path
}

// The release body is what the update dialog shows the user before they accept
// installing a version, and every release published so far had an empty one:
// the workflow uploaded the binaries and never set a body (#366). The notes
// exist, written with care in CHANGELOG.md, so the only thing missing was
// carrying them across, which is what this script does.
func TestTheChangelogSectionIsExtractedForATag(t *testing.T) {
	out, err := exec.Command(changelogScript(t), "v1.11.0", changelogPath(t)).Output()
	if err != nil {
		t.Fatalf("el extractor falló sobre el CHANGELOG real: %v", err)
	}
	notes := string(out)

	if !strings.Contains(notes, "Un total de periodo se anunciaba como la cifra del periodo") {
		t.Fatal("la sección no trae el contenido de su versión")
	}
	// The release page already shows the tag as its title, so repeating the
	// heading is noise, and a heading leaking through would mean the section
	// ran past its own boundary.
	if strings.Contains(notes, "## [") {
		t.Fatalf("se coló un encabezado de versión:\n%s", firstLines(notes, 3))
	}
	// 1.10.0 is the section right below: if it appears, the boundary failed.
	if strings.Contains(notes, "El hub enseña cada instalación entera") {
		t.Fatal("la sección invadió la versión siguiente")
	}
	if strings.HasPrefix(notes, "\n") || strings.HasSuffix(notes, "\n\n") {
		t.Fatal("la sección llega con líneas en blanco pegadas a los extremos")
	}
}

// A release without notes is a mistake in the version cut, not something to
// publish quietly: the workflow has to stop there instead of shipping a mute
// release like the eleven before it.
//
// It checks the exit code and the reason, not merely that something failed.
// The first cut of this test accepted any error and CI proved how little that
// says: the executable bit was missing from the commit, every other test in
// here died with "permission denied", and this one went green because a script
// that cannot run also fails to find a section.
func TestAMissingSectionFailsTheRelease(t *testing.T) {
	cmd := exec.Command(changelogScript(t), "v9.9.9", changelogPath(t))
	var stderr strings.Builder
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		t.Fatal("una versión sin sección en el CHANGELOG tiene que salir con error")
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("el script ni siquiera llegó a ejecutarse: %v", err)
	}
	if exit.ExitCode() != 1 {
		t.Fatalf("salida %d: 1 es \"no hay sección\", 2 es \"me has llamado mal\"; stderr: %s",
			exit.ExitCode(), strings.TrimSpace(stderr.String()))
	}
	if !strings.Contains(stderr.String(), "no hay sección para la version") {
		t.Fatalf("falló por otra cosa, no por la sección que falta: %s", strings.TrimSpace(stderr.String()))
	}
}

// The release job runs the script directly, so the executable bit is part of
// the fix and not a detail of the working copy. It was missing from the first
// commit and CI caught it with "permission denied" on every test here.
func TestTheExtractorIsExecutable(t *testing.T) {
	info, err := os.Stat(changelogScript(t))
	if err != nil {
		t.Fatalf("stat script: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("el script no es ejecutable (%v): el paso de la release lo invoca directamente", info.Mode().Perm())
	}
}

// Both spellings have to work: the tag carries the v, the heading does not, and
// the workflow passes GITHUB_REF_NAME straight through.
func TestTheTagAndThePlainVersionGiveTheSameNotes(t *testing.T) {
	withV, err := exec.Command(changelogScript(t), "v1.10.0", changelogPath(t)).Output()
	if err != nil {
		t.Fatalf("con v: %v", err)
	}
	withoutV, err := exec.Command(changelogScript(t), "1.10.0", changelogPath(t)).Output()
	if err != nil {
		t.Fatalf("sin v: %v", err)
	}
	if string(withV) != string(withoutV) {
		t.Fatal("v1.10.0 y 1.10.0 tienen que dar la misma sección")
	}
}

// The workflow step has to exist and has to feed the release body, otherwise
// the script is dead code and the dialog goes back to being empty.
func TestTheReleaseWorkflowFeedsTheBodyFromTheChangelog(t *testing.T) {
	path, err := filepath.Abs("../../../.github/workflows/release.yml")
	if err != nil {
		t.Fatalf("abs workflow: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read workflow: %v", err)
	}
	wf := string(raw)
	for _, want := range []string{
		"deploy/changelog-section.sh",
		"body_path:",
		"actions/checkout@", // sin checkout no hay CHANGELOG que leer
	} {
		if !strings.Contains(wf, want) {
			t.Fatalf("el workflow de release no contiene %q", want)
		}
	}
}

// The dialog paints the body with whitespace-pre-line and no Markdown
// renderer, so what travels as `- **El total**` has to arrive as readable text.
func TestTheNotesArriveWithoutMarkdownPlumbing(t *testing.T) {
	md := "## [1.0.0] - 2026-01-01\n\n### Fixed\n\n- **Un total** se anunciaba con `production_kwh` y un [enlace](https://ejemplo/x).\n\n\n\n- Otro *matiz* mas.\n"
	got := plainNotes(md)

	for _, bad := range []string{"**", "`", "](", "###", "## "} {
		if strings.Contains(got, bad) {
			t.Fatalf("queda fontanería de Markdown (%q) en:\n%s", bad, got)
		}
	}
	for _, want := range []string{"Un total", "production_kwh", "enlace", "Fixed", "matiz"} {
		if !strings.Contains(got, want) {
			t.Fatalf("se perdió %q al limpiar:\n%s", want, got)
		}
	}
	if strings.Contains(got, "https://ejemplo") {
		t.Fatal("la URL no sirve en un recuadro que nadie puede pulsar")
	}
	if strings.Contains(got, "\n\n\n") {
		t.Fatal("quedan huecos de tres líneas en blanco")
	}
	if strings.TrimSpace(plainNotes("   \n  \n")) != "" {
		t.Fatal("un cuerpo en blanco tiene que quedarse en vacío, no en espacios")
	}
}

func firstLines(s string, n int) string {
	parts := strings.SplitN(s, "\n", n+1)
	if len(parts) > n {
		parts = parts[:n]
	}
	return strings.Join(parts, "\n")
}
