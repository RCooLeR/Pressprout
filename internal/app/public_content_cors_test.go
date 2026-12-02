package app

import (
	"bytes"
	"strings"
	"testing"
)

func TestPublicContentAPIOriginFlagsFailBeforeDatabase(t *testing.T) {
	for _, flags := range [][]string{
		{"--public-content-api-origin", "https://frontend.example"},
		{"--public-content-api", "--public-content-api-origin", "*"},
		{"--public-content-api", "--public-content-api-origin", "https://frontend.example/path"},
		{"--public-content-api", "--public-content-api-origin", "http://external.example"},
	} {
		var output bytes.Buffer
		err := Run(t.Context(), append([]string{"pressprout", "serve"}, flags...), &output)
		if err == nil || !strings.Contains(err.Error(), "public-content-api-origin") {
			t.Fatalf("invalid origin flags did not fail before database: %v", err)
		}
	}
}
