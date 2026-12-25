package lang

import "testing"

func TestFromEnv(t *testing.T) {
	for in, want := range map[string]string{"": "en", "es": "es", "zh-CN": "zh-CN", "fr": "en", "ES": "en"} {
		if got := FromEnv(in); got != want {
			t.Errorf("FromEnv(%q) = %q, want %q", in, got, want)
		}
	}
}
