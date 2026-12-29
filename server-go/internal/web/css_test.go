package web

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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
	for _, want := range []string{`.transition-\[width\]`, `.w-\[var\(--sb-w\,max-content\)\]`} {
		if !strings.Contains(string(css), want) {
			t.Fatalf("falta la regla %s: el plegado vuelve a saltar", want)
		}
	}

	layout, err := os.ReadFile("layout.templ")
	if err != nil {
		t.Fatalf("layout: %v", err)
	}
	body := string(layout)
	// The aside animates its width between 64px and the measured --sb-w
	// (#395); the content and the top bar sit in the next grid column, so they
	// follow it without a margin of their own. sidebar.js writes --sb-w.
	for _, want := range []string{
		`bg-surface transition-[width] duration-200 ease-out lg:col-start-1`,
		`lg:grid-cols-[auto_minmax(0,1fr)]`,
		`/assets/js/sidebar.js`,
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
// later. Without a fade the long labels sit inside a 64px rail for that whole
// window. The fade compares the signal (data-nav on the aside) with what was
// rendered (data-sb on the patched <nav>). It used to be a class computed from
// the first render in the aside's data-class, which is never re-rendered: after
// the first fold the class stayed and the rail was blank until a reload.
func TestTheLabelsFadeBeforeTheMenuFolds(t *testing.T) {
	if got := sidebarClassExpr(); strings.Contains(got, "sb-fade") {
		t.Errorf("el data-class del aside no se re-renderiza: no puede decidir el fundido: %s", got)
	}
	for _, collapsed := range []bool{false, true} {
		var b strings.Builder
		if err := sidebar(pageProps{Lang: "es", Path: "/"}, collapsed).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		want := `data-sb="side"`
		if collapsed {
			want = `data-sb="rail"`
		}
		region := b.String()[strings.Index(b.String(), "<!--#nav-primary-->"):]
		if !strings.Contains(region, want) {
			t.Errorf("collapsed=%v: la región parcheada debe llevar %s", collapsed, want)
		}
	}

	css, err := os.ReadFile(filepath.Join("assets", "css", "app.build.css"))
	if err != nil {
		t.Fatalf("no se pudo leer el CSS construido: %v", err)
	}
	for _, rule := range []string{
		`#nav-primary[data-nav="side-rail"]:has(> nav[data-sb="side"]) > *`,
		`#nav-primary[data-nav="side"]:has(> nav[data-sb="rail"]) > *`,
	} {
		if !strings.Contains(string(css), rule) {
			t.Errorf("falta %q en el CSS servido", rule)
		}
	}
	// El retardo es lo que pone el texto DELANTE del ancho. Sin él las dos
	// cosas arrancan a la vez y el texto vuelve a verse encogiendo.
	i := strings.Index(string(css), `#nav-primary[data-nav="side-rail"]:has(> nav[data-sb="side"]),`)
	if i < 0 || !strings.Contains(string(css)[i:i+200], "transition-delay") {
		t.Error("el ancho no espera al texto: falta transition-delay en la regla del fundido")
	}
}

// relLuminance and contrastRatio implement WCAG 2.1 so the check is mechanical
// rather than a colour somebody eyeballed once.
func relLuminance(r, g, b float64) float64 {
	lin := func(c float64) float64 {
		c /= 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrastRatio(a, b [3]float64) float64 {
	la, lb := relLuminance(a[0], a[1], a[2]), relLuminance(b[0], b[1], b[2])
	hi, lo := math.Max(la, lb), math.Min(la, lb)
	return (hi + 0.05) / (lo + 0.05)
}

// TestBrandTextIsReadable: the brand amber is a fine background, bar or border,
// but as a letter on the light background it measured 1,98 against the page and
// 2,15 against a white card, well under the 4,5 AA asks of body text. The dark
// theme was already at 11,62. The failure is silent, so the ratio is computed
// here from the stylesheet itself: a future tweak of the token that drops below
// AA breaks the build instead of shipping unreadable text.
func TestBrandTextIsReadable(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatalf("hoja fuente: %v", err)
	}
	sheet := string(css)

	rgb := func(name string, nth int) [3]float64 {
		re := regexp.MustCompile(`--` + name + `:\s*(\d+)\s+(\d+)\s+(\d+)`)
		all := re.FindAllStringSubmatch(sheet, -1)
		if len(all) <= nth {
			t.Fatalf("--%s: esperaba al menos %d declaraciones, hay %d", name, nth+1, len(all))
		}
		var out [3]float64
		for i := 0; i < 3; i++ {
			n, convErr := strconv.Atoi(all[nth][i+1])
			if convErr != nil {
				t.Fatalf("--%s: %v", name, convErr)
			}
			out[i] = float64(n)
		}
		return out
	}

	// The first declaration of each token is the light theme, the second the
	// dark one, in the order the stylesheet writes them. Every surface the
	// text actually sits on counts, not just the page: the first cut of this
	// fix passed against the background and against a card and still measured
	// 4,44 on the raised surface the side menu uses, which is where the active
	// entry lives and the whole reason the defect was spotted.
	cases := []struct {
		theme string
		nth   int
		// The hardest surface each theme has beyond its own tokens: a white
		// card on light, and on dark nothing is darker than the canvas.
		extra [3]float64
	}{
		{"claro", 0, [3]float64{255, 255, 255}},
		{"oscuro", 1, [3]float64{8, 13, 26}},
	}
	for _, c := range cases {
		ink := rgb("brand-ink-rgb", c.nth)
		surfaces := map[string][3]float64{
			"superficie dura":    c.extra,
			"fondo":              rgb("canvas-rgb", c.nth),
			"superficie elevada": rgb("elevated-rgb", c.nth),
		}
		for name, s := range surfaces {
			if got := contrastRatio(ink, s); got < 4.5 {
				t.Errorf("tema %s: el texto de marca rgb(%v) sobre la %s da %.2f de contraste, AA pide 4,5", c.theme, ink, name, got)
			}
		}
	}

	// The brand amber itself stays untouched: it still paints backgrounds and
	// bars, and tying it to a text ratio would drain the charts.
	if !strings.Contains(sheet, "--accent-rgb: 245 158 11") {
		t.Error("el ámbar de marca del tema claro ha cambiado: solo debía cambiar el tono del TEXTO")
	}
}

// TestNothingPaintsTextWithTheRawBrand: --color-brand still exists because it
// paints backgrounds, bars and borders, so Tailwind keeps generating
// .text-brand and writing it in a template compiles, ships and reads at 2,15
// against a white card without anything failing. That is how this defect got
// in. The guard has to be a grep.
func TestNothingPaintsTextWithTheRawBrand(t *testing.T) {
	var files []string
	for _, pat := range []string{"*.templ", "*.go", "assets/js/*.js", "locales/*/translation.json"} {
		found, err := filepath.Glob(pat)
		if err != nil {
			t.Fatalf("glob %s: %v", pat, err)
		}
		files = append(files, found...)
	}
	if len(files) == 0 {
		t.Fatal("no se encontró ningún fichero que revisar")
	}
	raw := regexp.MustCompile(`text-brand(?:[^-]|$)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_templ.go") || strings.HasSuffix(f, "css_test.go") {
			continue // generated from the templates, and this file quotes the class on purpose
		}
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for i, line := range strings.Split(string(body), "\n") {
			if raw.MatchString(line) {
				t.Errorf("%s:%d usa text-brand para pintar letra: el tono legible es text-brand-ink", f, i+1)
			}
		}
	}
}

// TestEveryTextTierIsReadable is the general version of TestBrandTextIsReadable:
// the brand ink was measured and fixed in #324, and then the third tier of plain
// text turned out to be worse, at 2,26 on the light raised surface and 2,92 on
// the dark one, across 231 uses (#330). A guard that only knows about the brand
// colour cannot catch that, so this one walks every text token the stylesheet
// declares against every surface it can sit on.
func TestEveryTextTierIsReadable(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatalf("hoja fuente: %v", err)
	}
	sheet := string(css)

	// Hex tokens, in declaration order: light first, dark second.
	hexTok := func(name string, nth int) [3]float64 {
		re := regexp.MustCompile(`--` + name + `:\s*#([0-9A-Fa-f]{6})`)
		all := re.FindAllStringSubmatch(sheet, -1)
		if len(all) <= nth {
			t.Fatalf("--%s: esperaba al menos %d declaraciones, hay %d", name, nth+1, len(all))
		}
		var out [3]float64
		for i := 0; i < 3; i++ {
			n, convErr := strconv.ParseInt(all[nth][1][i*2:i*2+2], 16, 32)
			if convErr != nil {
				t.Fatalf("--%s: %v", name, convErr)
			}
			out[i] = float64(n)
		}
		return out
	}
	rgbTok := func(name string, nth int) [3]float64 {
		re := regexp.MustCompile(`--` + name + `:\s*(\d+)\s+(\d+)\s+(\d+)`)
		all := re.FindAllStringSubmatch(sheet, -1)
		if len(all) <= nth {
			t.Fatalf("--%s: esperaba al menos %d declaraciones, hay %d", name, nth+1, len(all))
		}
		var out [3]float64
		for i := 0; i < 3; i++ {
			n, convErr := strconv.Atoi(all[nth][i+1])
			if convErr != nil {
				t.Fatalf("--%s: %v", name, convErr)
			}
			out[i] = float64(n)
		}
		return out
	}

	for _, c := range []struct {
		theme    string
		nth      int
		surfaces map[string][3]float64
	}{
		{"claro", 0, map[string][3]float64{
			"fondo":              {244, 246, 250},
			"superficie elevada": {238, 241, 246},
			"tarjeta":            {255, 255, 255},
		}},
		{"oscuro", 1, map[string][3]float64{
			"fondo":              {8, 13, 26},
			"tarjeta":            {16, 24, 40},
			"superficie elevada": {24, 35, 56},
		}},
	} {
		tiers := map[string][3]float64{
			"texto principal":  hexTok("text", c.nth),
			"texto secundario": hexTok("text-muted", c.nth),
			"texto tenue":      hexTok("text-faint", c.nth),
			// The rgb twins feed the Tailwind utilities and are a tier off from
			// the hex names: --text-muted-rgb is the dim one, not the secondary.
			"utilidad secundaria": rgbTok("text-secondary-rgb", c.nth),
			"utilidad tenue":      rgbTok("text-muted-rgb", c.nth),
		}
		for tier, ink := range tiers {
			for name, s := range c.surfaces {
				if got := contrastRatio(ink, s); got < 4.5 {
					t.Errorf("tema %s: el %s rgb(%v) sobre la %s da %.2f de contraste, AA pide 4,5", c.theme, tier, ink, name, got)
				}
			}
		}
	}
}

// TestTheDimTierDidNotComeBack: the palette has two text colours, not three.
// Keeping the token and the utility alive means someone can quietly give
// text-faint its own tone again and reintroduce #330 without any template
// changing, so the equality itself is the guard.
func TestTheDimTierDidNotComeBack(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatalf("hoja fuente: %v", err)
	}
	sheet := string(css)

	hexes := func(name string) []string {
		re := regexp.MustCompile(`--` + name + `:\s*#([0-9A-Fa-f]{6})`)
		var out []string
		for _, m := range re.FindAllStringSubmatch(sheet, -1) {
			out = append(out, strings.ToUpper(m[1]))
		}
		return out
	}
	muted, faint := hexes("text-muted"), hexes("text-faint")
	if len(muted) != 2 || len(faint) != 2 {
		t.Fatalf("esperaba dos declaraciones de cada una, hay %d y %d", len(muted), len(faint))
	}
	for i, theme := range []string{"claro", "oscuro"} {
		if muted[i] != faint[i] {
			t.Errorf("tema %s: --text-faint (#%s) vuelve a tener tono propio frente a --text-muted (#%s); la paleta tiene DOS niveles de color, el tercero es de tamaño y peso", theme, faint[i], muted[i])
		}
	}
}

// TestInkOnTheBrandIsReadable is the mirror of TestBrandTextIsReadable: that
// one guards the brand colour used as ink on a neutral surface, this one guards
// the ink used on the brand colour as a background. White there measured 2,15
// on the light theme and 1,67 on the dark one, worse on dark because the amber
// is lighter, and those were the buttons that create a user, mint a token, test
// the connection and switch a charger on (#348).
//
// The background is not flat: bg-brand-gradient sweeps from the accent to a 72 %
// mix of it with black, so the ink has to clear AA at BOTH ends, and bg-brand
// paints the accent alone. Three backgrounds per theme.
func TestInkOnTheBrandIsReadable(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatalf("hoja fuente: %v", err)
	}
	sheet := string(css)

	// Declaration order: light first, dark second.
	rgbTok := func(name string, nth int) [3]float64 {
		re := regexp.MustCompile(`--` + name + `:\s*(\d+)\s+(\d+)\s+(\d+)`)
		all := re.FindAllStringSubmatch(sheet, -1)
		if len(all) <= nth {
			t.Fatalf("--%s: esperaba al menos %d declaraciones, hay %d", name, nth+1, len(all))
		}
		var out [3]float64
		for i := 0; i < 3; i++ {
			n, convErr := strconv.Atoi(all[nth][i+1])
			if convErr != nil {
				t.Fatalf("--%s: %v", name, convErr)
			}
			out[i] = float64(n)
		}
		return out
	}

	// color-mix(in srgb, <accent> 72%, #000): the far end of the gradient, and
	// the darkest point the ink has to sit on.
	mixBlack := func(c [3]float64, pct float64) [3]float64 {
		var out [3]float64
		for i := range c {
			out[i] = math.Round(c[i] * pct / 100)
		}
		return out
	}

	white := [3]float64{255, 255, 255}
	for _, c := range []struct {
		theme string
		nth   int
	}{{"claro", 0}, {"oscuro", 1}} {
		accent := rgbTok("accent-rgb", c.nth)
		ink := rgbTok("on-brand-rgb", c.nth)
		backdrops := map[string][3]float64{
			"bg-brand (plano)":            accent,
			"bg-brand-gradient (inicio)":  accent,
			"bg-brand-gradient (extremo)": mixBlack(accent, 72),
		}
		for name, bg := range backdrops {
			if got := contrastRatio(ink, bg); got < 4.5 {
				t.Errorf("tema %s, %s: la tinta de marca da %.2f, por debajo del 4,5 de AA", c.theme, name, got)
			}
			// And the reason the token exists: white does not clear it. If this
			// ever stops being true the amber changed, and the token should be
			// revisited rather than silently kept.
			if got := contrastRatio(white, bg); got >= 4.5 {
				t.Errorf("tema %s, %s: el blanco ya daría %.2f; revisa si hace falta --on-brand-rgb", c.theme, name, got)
			}
		}
	}
}

// TestNothingPaintsWhiteOnTheBrand is the regression guard for the same bug.
// The ink token only helps where it is actually used, and the offending class
// pair was spread over 25 places in templates plus one class string built in
// Go, so a new primary button copied from an old one would bring the 1,67 back
// without failing anything.
func TestNothingPaintsWhiteOnTheBrand(t *testing.T) {
	var files []string
	for _, pat := range []string{"*.templ", "*.go", "assets/js/*.js"} {
		found, err := filepath.Glob(pat)
		if err != nil {
			t.Fatalf("glob %s: %v", pat, err)
		}
		files = append(files, found...)
	}
	if len(files) == 0 {
		t.Fatal("no se encontró ningún fichero que revisar")
	}
	// bg-brand but not bg-brand-soft or bg-brand/10: those are translucent
	// washes under normal text, not the solid amber.
	onBrand := regexp.MustCompile(`bg-brand(-gradient)?(?:[^-/\w]|$)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_templ.go") || strings.HasSuffix(f, "css_test.go") {
			continue // generated from the templates, and this file quotes the classes on purpose
		}
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for i, line := range strings.Split(string(body), "\n") {
			if strings.Contains(line, "text-white") && onBrand.MatchString(line) {
				t.Errorf("%s:%d pinta letra blanca sobre el ámbar de marca (1,67 en oscuro): la tinta legible es text-on-brand", f, i+1)
			}
		}
	}
}

// hexToRGB reads a #RRGGBB literal of the palette.
func hexToRGB(t *testing.T, h string) [3]float64 {
	t.Helper()
	h = strings.TrimPrefix(h, "#")
	if len(h) != 6 {
		t.Fatalf("hex %q", h)
	}
	var out [3]float64
	for i := 0; i < 3; i++ {
		n, err := strconv.ParseInt(h[i*2:i*2+2], 16, 0)
		if err != nil {
			t.Fatalf("hex %q: %v", h, err)
		}
		out[i] = float64(n)
	}
	return out
}

// The series palette paints strokes and fills, and it was also being used for
// text without anyone measuring it for that job: sky at 2,77 carried the
// inverter's own instantaneous figure, cyan at 2,43 the exported kWh and amber
// at 1,97 the link to the comparison (#348). A colour that reads as a 3 px line
// does not read as 11 px type, which is why WCAG measures graphical objects and
// text with different yardsticks.
//
// app.css now declares a --ct-* next to every --c-*: same hue, same chroma,
// dark enough to carry a word. This demands that every one of them clears AA
// against the three light backgrounds it can land on, so adding a series
// without its ink, or lightening an existing one, fails here instead of in the
// browser.
func TestEverySeriesInkIsReadable(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatalf("hoja fuente: %v", err)
	}
	sheet := string(css)

	// The light block declares the hex literals; the dark one points its ink
	// back at the series, because there the series already is its own ink.
	series := regexp.MustCompile(`--c-([a-z0-9-]+):\s*(#[0-9A-Fa-f]{6})`)
	ink := regexp.MustCompile(`--ct-([a-z0-9-]+):\s*(#[0-9A-Fa-f]{6})`)

	light := map[string]string{}
	for _, m := range series.FindAllStringSubmatch(sheet, -1) {
		if _, seen := light[m[1]]; !seen {
			light[m[1]] = m[2] // first declaration is the light theme
		}
	}
	inks := map[string]string{}
	for _, m := range ink.FindAllStringSubmatch(sheet, -1) {
		if _, seen := inks[m[1]]; !seen {
			inks[m[1]] = m[2]
		}
	}
	if len(light) == 0 {
		t.Fatal("no encontré ninguna serie --c-*")
	}

	white := [3]float64{255, 255, 255}
	page := [3]float64{244, 246, 250}
	for name, hex := range light {
		inkHex, ok := inks[name]
		if !ok {
			t.Errorf("la serie --c-%s no tiene tinta --ct-%s: si alguna vez lleva texto, lo llevará en el tono del trazo", name, name)
			continue
		}
		c := hexToRGB(t, inkHex)
		base := hexToRGB(t, hex)
		// Its own 12% chip, which is the darkest surface the ink sits on.
		var chip [3]float64
		for i := range base {
			chip[i] = math.Round(base[i]*0.12 + white[i]*0.88)
		}
		for _, bg := range []struct {
			name string
			rgb  [3]float64
		}{{"tarjeta blanca", white}, {"fondo de página", page}, {"su propia píldora al 12 %", chip}} {
			if r := contrastRatio(c, bg.rgb); r < 4.5 {
				t.Errorf("--ct-%s sobre %s: %.2f < 4,5", name, bg.name, r)
			}
		}
		// An ink equal to its series is the bug this prevents.
		if strings.EqualFold(inkHex, hex) {
			t.Errorf("--ct-%s es el mismo color que --c-%s: no es una tinta, es el trazo", name, name)
		}
	}
}

// The point of the ink is that the series stops painting text, so a template
// that writes "color: " straight from the palette is the regression. Anything
// that paints a stroke, a fill or a background keeps using the series.
func TestNoTemplatePaintsTextWithARawSeries(t *testing.T) {
	files, err := filepath.Glob("*.templ")
	if err != nil || len(files) == 0 {
		t.Fatalf("plantillas: %v (%d)", err, len(files))
	}
	// "color: " + <something>, with the ink wrapper absent.
	paints := regexp.MustCompile(`"(?:; )?color: " \+ (?:colorInk\()?`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, m := range paints.FindAllString(line, -1) {
				if !strings.HasSuffix(m, "colorInk(") {
					t.Errorf("%s:%d pinta texto con un color de serie sin pasar por colorInk: un trazo legible no es letra legible (#348)", f, i+1)
				}
			}
		}
	}
}

// The accent bar of the active entry slides from the entry you left. The
// server offset came from the Referer, which the patch request does not
// carry, so the bar only faded in place; sidebar.js animates it now.
func TestAccentBarSlidesBetweenEntries(t *testing.T) {
	js, err := os.ReadFile(filepath.Join("assets", "js", "sidebar.js"))
	if err != nil {
		t.Fatalf("sidebar.js: %v", err)
	}
	for _, want := range []string{".vt-accent", "el.animate(", "reducedMotion()"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("sidebar.js ya no lleva %q: la barra de acento vuelve a saltar", want)
		}
	}
}

// The active entry comes in from the side of the entry you left. The server
// guessed the direction from the Referer, which the patch request does not
// carry, so it never ran; sidebar.js does it for every menu now (#399).
func TestActiveEntryComesInFromThePreviousOne(t *testing.T) {
	js, err := os.ReadFile(filepath.Join("assets", "js", "sidebar.js"))
	if err != nil {
		t.Fatalf("sidebar.js: %v", err)
	}
	for _, want := range []string{"nav-in-down", "nav-in-up", `"nav-rail"`, `"nav-bottom"`, "trackEntry(a)"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("sidebar.js ya no lleva %q: el ítem activo vuelve a entrar sin animación", want)
		}
	}
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatalf("app.css: %v", err)
	}
	for _, want := range []string{".nav-in-down", ".nav-in-up", "@keyframes nav-item-down"} {
		if !strings.Contains(string(css), want) {
			t.Fatalf("app.css ya no lleva %q", want)
		}
	}
}

// One favicon for both schemes: the dark-scheme link showed a black tile
// (#405). The service worker caches root files without a versioned URL, so a
// new icon needs a cache bump to reach installed apps.
func TestSingleFaviconAndFreshCache(t *testing.T) {
	tpl, err := os.ReadFile("layout.templ")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(tpl), `prefers-color-scheme: dark)"/>`) && strings.Contains(string(tpl), "helios-icon-dark.svg") {
		t.Fatal("layout.templ vuelve a enlazar el favicon oscuro")
	}
	svg, err := os.ReadFile(filepath.Join("assets", "root", "favicon.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(svg), `id="he-sun"`) || !strings.Contains(string(svg), `id="he-ray"`) {
		t.Fatal("favicon.svg no es el icono vigente (sol con rayo, fondo transparente)")
	}
	sw, _ := os.ReadFile(filepath.Join("assets", "root", "sw.js"))
	for _, old := range []string{`"helios-assets-v1"`, `"helios-assets-v2"`, `"helios-shell-v3"`} {
		if strings.Contains(string(sw), old) {
			t.Fatalf("sw.js sigue con la caché antigua (%s)", old)
		}
	}
}

// The charger history chart carries min-w-[480px]: without its own horizontal
// scroll wrapper it overflows the card and widens the whole document on mobile
// when the page has a single charger (no pager clipping it) (#434).
func TestChargerHistoryChartHasScrollWrapper(t *testing.T) {
	tpl, err := os.ReadFile("charger.templ")
	if err != nil {
		t.Fatal(err)
	}
	s := string(tpl)
	i := strings.Index(s, "@chgHistSVG(")
	if i < 0 {
		t.Fatal("charger.templ ya no pinta el histórico del cargador")
	}
	section := strings.LastIndex(s[:i], "<section")
	if section < 0 || !strings.Contains(s[section:i], "overflow-x-auto") {
		t.Fatal("el histórico del cargador no está dentro de un contenedor overflow-x-auto")
	}
}
