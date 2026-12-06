package app

import (
	"bytes"
	"strings"
	"testing"
)

func TestAgentDiscoveryFlagsFailBeforeDatabase(t *testing.T) {
	// /llms.txt follows the headless-api module; the old --llms-txt switch is gone.
	for _, flags := range [][]string{
		{"--llms-txt"},
		{"--llms-path", "https://other.test/guide"},
		{"--llms-path", "/guide", "--llms-path", "/guide/"},
	} {
		var out bytes.Buffer
		err := Run(t.Context(), append([]string{"pressprout", "serve"}, flags...), &out)
		if err == nil || !strings.Contains(err.Error(), "llms-") {
			t.Fatalf("flags %q: %v", flags, err)
		}
	}
}
