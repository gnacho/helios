package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The update dialog frames its release notes: a rounded box with a border, a
// background and an uppercase "Novedades" above them. With no notes it still
// painted the frame, measured in the browser at 309x42 px of empty box, which
// reads as "this version brings nothing" (#366). An empty body is reachable by
// design, because when the API quota runs out the updater returns the tag
// without its notes on purpose, so the box has to be able to disappear.
//
// It has to disappear with data-show, never by dropping the node: the live
// stream only patches signals, so a node taken out of the DOM does not come
// back until a reload (the trap learned in #355).
func TestTheReleaseNotesBoxDoesNotPaintItselfEmpty(t *testing.T) {
	raw, err := os.ReadFile("ajustes.templ")
	if err != nil {
		t.Fatalf("read ajustes.templ: %v", err)
	}
	src := string(raw)

	bound := regexp.MustCompile(`data-text="\$latestBody"`)
	if !bound.MatchString(src) {
		t.Fatal("el cuerpo de las notas ya no está enlazado a $latestBody: revisa este guardián")
	}

	// The box is the element that carries the title; it is the one that must
	// be conditioned, not just the inner text node, because the frame and the
	// heading are the part that lies when there is nothing to show.
	lines := strings.Split(src, "\n")
	titleAt := -1
	for i, l := range lines {
		if strings.Contains(l, "update.dialog.changelogTitle") {
			titleAt = i
			break
		}
	}
	if titleAt <= 0 {
		t.Fatal("no se encuentra el título del recuadro de novedades")
	}
	box := lines[titleAt-1]
	if !strings.Contains(box, "data-show=\"$latestBody\"") {
		t.Fatalf("el recuadro de novedades se pinta siempre, también vacío:\n  %s", strings.TrimSpace(box))
	}
	if strings.Contains(box, "if ") || strings.Contains(box, "{ if") {
		t.Fatal("condicionado en el servidor: el nodo desaparecería del DOM y el stream no lo devuelve (#355)")
	}
}
