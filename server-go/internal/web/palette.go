package web

// Energy colors are INVARIABLE per energy type; only the theme changes the
// shade. The server emits CSS variables (var(--c-*)) instead of hex values:
// it cannot see the OS preference in the "auto" theme, so the light/dark
// choice is left to app.css, which defines every variable in both blocks.

// Palette resolves the semantic colors for templates and Datastar signals.
type Palette struct {
	Solar, Consumo, Bateria, Autoconsumo string
	RedCompra, RedVertido, Solis, Fox    string
}

func newPalette() Palette {
	return Palette{
		Solar:       "var(--c-solar)",
		Consumo:     "var(--c-consumo)",
		Bateria:     "var(--c-bateria)",
		Autoconsumo: "var(--c-autoconsumo)",
		RedCompra:   "var(--c-red-compra)",
		RedVertido:  "var(--c-red-vertido)",
		Solis:       "var(--c-solis)",
		Fox:         "var(--c-fox)",
	}
}

// InverterColor gives every inverter one colour for charts and Settings cards:
// solis/fox keep their semantic color,
// extra inverters cycle through the --c-invN variables by index.
func InverterColor(key string, p Palette, index int) string {
	switch key {
	case "solis":
		return p.Solis
	case "fox":
		return p.Fox
	}
	return "var(--c-inv" + string(rune('0'+index%6)) + ")"
}

// colorSoft is the translucent fill used by chips and strips: same hue at
// 12% over transparent (replaces the old 1F-hex alpha suffix).
func colorSoft(c string) string {
	return "color-mix(in srgb, " + c + " 12%, transparent)"
}

// colorInk is the same series in the variant meant to carry text. A colour that
// reads as a 3 px stroke does not read as 11 px type (#348), so app.css defines
// a --ct-* next to every --c-*: same hue, same chroma, dark enough to clear AA
// on the card, the page and its own 12% chip. Rewriting the variable name keeps
// the mapping in one place and covers the cyclic --c-invN of the extra
// inverters without a second table. Anything that is not a series variable is
// returned untouched, so a literal hex from the install config still works.
func colorInk(c string) string {
	const prefix = "var(--c-"
	if len(c) > len(prefix) && c[:len(prefix)] == prefix {
		return "var(--ct-" + c[len(prefix):]
	}
	return c
}
