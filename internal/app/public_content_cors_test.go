package app

import (
	"bytes"
	"strings"
	"testing"
)

func TestPublicContentAPIOriginFlagsFailBeforeDatabase(t *testing.T) {
	// The API follows the headless-api module; the old --public-content-api switch is gone.
	var out bytes.Buffer
	if err := Run(t.Context(), []string{"pressprout", "serve", "--public-content-api"}, &out); err == nil || !strings.Contains(err.Error(), "public-content-api") {
		t.Fatalf("the removed switch was accepted: %v", err)
	}
	for _, flags := range [][]string{
		{"--public-content-api-origin", "*"},
		{"--public-content-api-origin", "https://frontend.example/path"},
		{"--public-content-api-origin", "http://external.example"},
	} {
		var output bytes.Buffer
		err := Run(t.Context(), append([]string{"pressprout", "serve"}, flags...), &output)
		if err == nil || !strings.Contains(err.Error(), "public-content-api-origin") {
			t.Fatalf("invalid origin flags did not fail before database: %v", err)
		}
	}
}
