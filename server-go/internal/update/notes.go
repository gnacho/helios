package update

import (
	"regexp"
	"strings"
)

// The release body is Markdown, because that is what GitHub renders on the
// release page, but the only consumer inside the app is the update dialog,
// which paints it with whitespace-pre-line and no Markdown renderer at all.
// Sent raw, a changelog entry reads as `- **El total del periodo**` with the
// asterisks and the backticks in plain sight, so it is degraded here, at the
// one place that knows the body is for that box.
var (
	notesHeading   = regexp.MustCompile(`(?m)^#{1,6}\s+`)
	notesBold      = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	notesItalic    = regexp.MustCompile(`(?m)(^|[\s(])\*([^*\n]+)\*`)
	notesCode      = regexp.MustCompile("`([^`\n]+)`")
	notesLink      = regexp.MustCompile(`\[([^\]\n]+)\]\([^)\n]*\)`)
	notesBlankRuns = regexp.MustCompile(`\n{3,}`)
)

// plainNotes turns release notes into something readable in a plain-text box.
// It is deliberately small: the aim is that nobody reads an asterisk, not that
// the dialog becomes a Markdown renderer.
func plainNotes(md string) string {
	if strings.TrimSpace(md) == "" {
		return ""
	}
	out := strings.ReplaceAll(md, "\r\n", "\n")
	// Links first: their text can carry emphasis, and the URL is useless in a
	// box nobody can click.
	out = notesLink.ReplaceAllString(out, "$1")
	out = notesBold.ReplaceAllString(out, "$1")
	out = notesItalic.ReplaceAllString(out, "$1$2")
	out = notesCode.ReplaceAllString(out, "$1")
	// A heading loses its hashes but keeps its line, so "### Fixed" still
	// separates the blocks the way it does on the release page.
	out = notesHeading.ReplaceAllString(out, "")
	out = notesBlankRuns.ReplaceAllString(out, "\n\n")
	return strings.TrimSpace(out)
}
