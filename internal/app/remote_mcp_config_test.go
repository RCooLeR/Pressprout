package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteMCPConfigurationFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	save := func(value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	value := `{"issuer":"https://desk.example.test/oauth","resource":"https://desk.example.test/mcp","clients":[{"id":"desk","name":"Client","redirect_uris":["https://client.example.test/callback"]}]}`
	save(value)
	if _, err := loadRemoteMCPFile(path, false); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(value, `"issuer"`, `"unknown"`, 1), strings.Replace(value, `"name":"Client"`, `"name":"Client","name":"Duplicate"`, 1), strings.Repeat("x", (64<<10)+1)} {
		save(bad)
		if _, err := loadRemoteMCPFile(path, false); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
}
