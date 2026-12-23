package web

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The parity of the three catalogues had no gate, and T hides exactly the
// problem a gate would catch: a missing key falls back to another language and
// returns something that looks like a translation, so a test that asks T can
// never see a hole. These tests read the JSON files directly for that reason
// (#350).

func loadCatalogue(t *testing.T, lang string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("locales", lang, "translation.json"))
	if err != nil {
		t.Fatalf("no se pudo leer el catálogo %s: %v", lang, err)
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatalf("catálogo %s ilegible: %v", lang, err)
	}
	return flattenCatalogue(tree, "")
}

func flattenCatalogue(tree map[string]any, prefix string) map[string]any {
	out := map[string]any{}
	for k, v := range tree {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		if sub, ok := v.(map[string]any); ok {
			for ik, iv := range flattenCatalogue(sub, key) {
				out[ik] = iv
			}
			continue
		}
		out[key] = v
	}
	return out
}

// zhSkipsOneForms: TP never asks zh-CN for a _one form, because Chinese does
// not inflect for number:
//
//	if normalizeLang(lang) != "zh-CN" && count == 1 { ... key+"_one" ... }
//
// So those keys are deliberately absent there and the gate must not demand
// them. Any other absence is a hole.
func zhSkipsOneForms(key string) bool {
	return strings.HasSuffix(key, "_one")
}

func TestCataloguesHaveTheSameKeys(t *testing.T) {
	es := loadCatalogue(t, "es")
	for _, lang := range []string{"en", "zh-CN"} {
		other := loadCatalogue(t, lang)
		var missing, extra []string
		for k := range es {
			if _, ok := other[k]; !ok {
				if lang == "zh-CN" && zhSkipsOneForms(k) {
					continue
				}
				missing = append(missing, k)
			}
		}
		for k := range other {
			if _, ok := es[k]; !ok {
				extra = append(extra, k)
			}
		}
		sort.Strings(missing)
		sort.Strings(extra)
		if len(missing) > 0 {
			t.Errorf("%s: faltan %d claves que sí están en es (T las taparía cayendo a otro idioma):\n  %s",
				lang, len(missing), strings.Join(missing, "\n  "))
		}
		if len(extra) > 0 {
			t.Errorf("%s: sobran %d claves que no están en es (o es perdió una, o estas están muertas):\n  %s",
				lang, len(extra), strings.Join(extra, "\n  "))
		}
	}
}

var placeholderRe = regexp.MustCompile(`\{\{(\w+)\}\}`)

func placeholdersOf(v any) []string {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	var out []string
	for _, m := range placeholderRe.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	sort.Strings(out)
	return out
}

// TestCataloguePlaceholdersMatch guards the other half of a silent breakage: a
// translation that drops or renames a {{placeholder}} does not fail, it renders
// the literal braces to the user, or loses the number entirely.
func TestCataloguePlaceholdersMatch(t *testing.T) {
	es := loadCatalogue(t, "es")
	for _, lang := range []string{"en", "zh-CN"} {
		other := loadCatalogue(t, lang)
		for k, v := range es {
			ov, ok := other[k]
			if !ok {
				continue // ya lo reporta el test de paridad
			}
			want, got := placeholdersOf(v), placeholdersOf(ov)
			if fmt.Sprint(want) != fmt.Sprint(got) {
				t.Errorf("%s %s: placeholders %v, en es son %v", lang, k, got, want)
			}
			if _, isStr := v.(string); isStr {
				if _, isStr := ov.(string); !isStr {
					t.Errorf("%s %s: en es es texto y aquí es %T", lang, k, ov)
				}
			}
		}
	}
}

// TestCatalogueNoEmptyValues: an empty string is worse than a missing key,
// since it does not even fall back, it renders nothing at all.
func TestCatalogueNoEmptyValues(t *testing.T) {
	for _, lang := range []string{"es", "en", "zh-CN"} {
		for k, v := range loadCatalogue(t, lang) {
			if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
				t.Errorf("%s %s: valor vacío", lang, k)
			}
		}
	}
}
