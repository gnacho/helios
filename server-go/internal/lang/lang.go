// Package lang holds the default language of the installation: the one used
// by the sign-in page and given to users created without a preference.
package lang

import "os"

// Supported are the languages with a catalog.
var Supported = []string{"es", "en", "zh-CN"}

// Default is English unless HELIOS_DEFAULT_LANG names another supported
// language (#383). Users keep whatever language they have saved.
var Default = FromEnv(os.Getenv("HELIOS_DEFAULT_LANG"))

// FromEnv returns v when it is a supported language and English otherwise.
func FromEnv(v string) string {
	for _, l := range Supported {
		if v == l {
			return v
		}
	}
	return "en"
}
