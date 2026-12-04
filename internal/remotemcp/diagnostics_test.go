package remotemcp

import (
	"strings"
	"testing"
)

func TestDiagnosticArguments(t *testing.T) {
	for _, raw := range []string{"", "{}", " { } "} {
		if !validDiagnosticArguments([]byte(raw)) {
			t.Fatal("empty arguments refused")
		}
	}
	for _, raw := range []string{"null", "[]", `{"probe":"https://example.org"}`, `{"admin_email":null}`, `{"x":1,"x":2}`, strings.Repeat(" ", 1025)} {
		if validDiagnosticArguments([]byte(raw)) {
			t.Fatal("unexpected report arguments accepted")
		}
	}
}
