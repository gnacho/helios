package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The tokens of the app used to be hand-written classes inside
// @layer utilities. In Tailwind v4 @layer is the native CSS at-rule and the
// engine expands nothing inside it, so none of those classes produced a
// variant: the 91 hover: written against bg-surface-2 and text-app were dead
// markup and the whole chrome ignored the pointer (#308). Nothing in the build
// failed, which is why it survived so long: the class was in the HTML and the
// rule simply did not exist.
//
// This walks the templates, collects every hover class and demands a rule for
// it in the compiled stylesheet.
func TestEveryHoverClassHasARule(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.build.css"))
	if err != nil {
		t.Fatalf("hoja compilada: %v", err)
	}
	sheet := string(css)

	files, err := filepath.Glob("*.templ")
	if err != nil || len(files) == 0 {
		t.Fatalf("plantillas: %v (%d)", err, len(files))
	}
	var markup strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		markup.Write(b)
	}

	// Tailwind escapes : [ ] . / when it writes the selector.
	escaper := strings.NewReplacer(":", `\:`, "[", `\[`, "]", `\]`, ".", `\.`, "/", `\/`)
	uses := regexp.MustCompile(`(?:^|[^\w:-])((?:group-)?hover:[a-zA-Z0-9:\[\]./_-]+)`)

	seen := map[string]bool{}
	var dead []string
	for _, m := range uses.FindAllStringSubmatch(markup.String(), -1) {
		class := strings.TrimRight(m[1], ".")
		if seen[class] {
			continue
		}
		seen[class] = true
		if !strings.Contains(sheet, "."+escaper.Replace(class)) {
			dead = append(dead, class)
		}
	}
	if len(seen) < 20 {
		t.Fatalf("solo %d clases hover encontradas: el patron ha dejado de leer las plantillas", len(seen))
	}
	if len(dead) > 0 {
		t.Fatalf("clases hover sin regla en app.build.css (declaralas con @utility o como color de @theme, no en @layer utilities): %v", dead)
	}
}

// Collapsing the menu changed the width of the aside and the margin of the
// content in one frame, with no transition anywhere, so it read as a jolt
// rather than as the panel folding (#309).
func TestCollapsingTheMenuIsAnimated(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.build.css"))
	if err != nil {
		t.Fatalf("hoja compilada: %v", err)
	}
	for _, want := range []string{`.transition-\[width\]`, `.transition-\[margin-left\]`} {
		if !strings.Contains(string(css), want) {
			t.Fatalf("falta la regla %s: el plegado vuelve a saltar", want)
		}
	}

	layout, err := os.ReadFile("layout.templ")
	if err != nil {
		t.Fatalf("layout: %v", err)
	}
	body := string(layout)
	// The aside animates its width; the content and the top bar follow it by
	// the left margin, and the three have to move together.
	for _, want := range []string{
		`bg-surface transition-[width] duration-200 ease-out lg:flex`,
		`pt-4 transition-[margin-left] duration-200 ease-out md:ml-16`,
		`backdrop-blur-[16px] transition-[margin-left] duration-200 ease-out md:flex`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("layout.templ ya no lleva %q", want)
		}
	}
}

// The theme fade used to live inside every colour utility, and that is why a
// hover took 0.45s to answer: the shorthand of .bg-surface overrode the 150ms
// of transition-colors. It now lives in a class that heliosTheme() keeps for
// half a second, so this checks both ends of the move.
func TestThemeFadeIsNotBakedIntoTheColourUtilities(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatalf("fuente css: %v", err)
	}
	app := string(src)
	if !strings.Contains(app, "html.theming *") {
		t.Fatal("falta la regla del fundido de tema (html.theming)")
	}
	if strings.Contains(app, "@layer utilities {") {
		t.Fatal("@layer utilities vuelve a estar: dentro no se generan variantes, usa @utility")
	}
	// Any colour utility that bakes a transition back in reintroduces the bug.
	for _, block := range strings.Split(app, "@utility ")[1:] {
		head := block[:strings.Index(block, "}")]
		if strings.Contains(head, "transition") {
			name := strings.Fields(head)[0]
			t.Fatalf("la utilidad %s vuelve a traer su propia transicion: pisara el hover", name)
		}
	}

	layout, err := os.ReadFile("layout.templ")
	if err != nil {
		t.Fatalf("layout: %v", err)
	}
	if !strings.Contains(string(layout), `el.classList.add("theming")`) {
		t.Fatal("heliosTheme ya no marca el fundido: el cambio de tema seria instantaneo")
	}
}

// Declaring a utility with @utility is not free of consequences: if @theme
// already carries a token of the same name, Tailwind merges both definitions
// into a single rule and writes the theme's declaration last, so the theme
// wins. That is how #308 broke the secondary text: .text-muted ended up with
// "color: var(--text-muted); color: var(--color-muted)", and --muted is a
// background tone, almost white, which left 167 uses of text-muted unreadable.
//
// Nothing fails when it happens, the class is there and the colour is simply
// the wrong one, so the check is mechanical: no rule of an app utility may
// declare the same property twice.
func TestNoAppUtilityCollidesWithAThemeToken(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatalf("fuente css: %v", err)
	}
	names := regexp.MustCompile(`(?m)^@utility\s+([a-zA-Z0-9_-]+)`).FindAllStringSubmatch(string(src), -1)
	if len(names) < 5 {
		t.Fatalf("solo %d utilidades propias encontradas: el patron ha dejado de leer app.css", len(names))
	}
	own := map[string]bool{}
	for _, m := range names {
		own[m[1]] = true
	}

	css, err := os.ReadFile(filepath.Join("assets", "css", "app.build.css"))
	if err != nil {
		t.Fatalf("hoja compilada: %v", err)
	}
	rules := regexp.MustCompile(`\n\s*(\.[a-zA-Z][\w\\:/.\[\]-]*)\s*\{([^{}]*)\}`)
	props := regexp.MustCompile(`([a-z-]+)\s*:`)
	// The base class of ".hover\:text-muted:hover" is "text-muted".
	base := regexp.MustCompile(`^\.(?:[a-z-]+\\:)*([a-zA-Z][\w-]*)`)

	checked := 0
	for _, r := range rules.FindAllStringSubmatch(string(css), -1) {
		m := base.FindStringSubmatch(r[1])
		if m == nil || !own[m[1]] {
			continue
		}
		checked++
		seen := map[string]int{}
		for _, p := range props.FindAllStringSubmatch(r[2], -1) {
			seen[p[1]]++
		}
		for p, n := range seen {
			if n > 1 {
				t.Errorf("%s declara %s %d veces: choca con un token de @theme del mismo nombre y manda el del tema (%s)",
					r[1], p, n, strings.Join(strings.Fields(r[2]), " "))
			}
		}
	}
	if checked < 5 {
		t.Fatalf("solo %d reglas de utilidades propias revisadas: la hoja no se esta leyendo", checked)
	}
}

// TestTheLabelsFadeBeforeTheMenuFolds: the width is driven by a client signal
// and the rail markup only arrives with the server patch, tens of milliseconds
// later. Without a fade keyed on the signal the long labels sit inside a 64px
// rail for that whole window, which is what "folding does something odd" looked
// like. The fade has to be keyed on what was rendered, not just on the signal:
// an aside already rendered as a rail must not fade when the signal agrees.
func TestTheLabelsFadeBeforeTheMenuFolds(t *testing.T) {
	if got := sidebarClassExpr(false); !strings.Contains(got, "'sb-fade': $shCollapsed}") {
		t.Errorf("el menú desplegado debería desvanecerse cuando la señal dice plegado: %s", got)
	}
	if got := sidebarClassExpr(true); !strings.Contains(got, "'sb-fade': !$shCollapsed}") {
		t.Errorf("el raíl debería desvanecerse solo al desplegarse: %s", got)
	}

	css, err := os.ReadFile(filepath.Join("assets", "css", "app.build.css"))
	if err != nil {
		t.Fatalf("no se pudo leer el CSS construido: %v", err)
	}
	for _, rule := range []string{"#nav-primary.sb-fade > *", "#nav-primary.sb-fade {"} {
		if !strings.Contains(string(css), rule) {
			t.Errorf("falta %q en el CSS servido: la clase se pone pero no hace nada", rule)
		}
	}
	// El retardo es lo que pone el texto DELANTE del ancho. Sin él las dos
	// cosas arrancan a la vez y el texto vuelve a verse encogiendo.
	i := strings.Index(string(css), "#nav-primary.sb-fade {")
	if i < 0 || !strings.Contains(string(css)[i:i+120], "transition-delay") {
		t.Error("el ancho no espera al texto: falta transition-delay en #nav-primary.sb-fade")
	}
}
