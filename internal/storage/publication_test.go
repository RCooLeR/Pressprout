package storage

import "testing"

func TestRouteKeyNormalization(t *testing.T) {
	aliases := map[string]string{
		"/en/cafe%CC%81/":        "/en/café",
		"/uk/%D0%BA%D0%B8%D1%82": "/uk/кит",
		"/en/Keep-Case":          "/en/Keep-Case",
	}
	for path, want := range aliases {
		got, err := normalizePath(path)
		if err != nil || got != want {
			t.Errorf("normalizePath(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
	for _, path := range []string{"", "en/x", "/en/a//b", "/en/a%2fb", "/en/%2e%2e", "/en/%252f", "/en/a?b", "/en/%00", "/en/%ff"} {
		if _, err := normalizePath(path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}
