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
	legacy, err := loadRemoteMCPFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	save(strings.Replace(value, `"clients"`, `"shared_article_operations":false,"clients"`, 1))
	unchanged, err := loadRemoteMCPFile(path, false)
	if err != nil || unchanged.Fingerprint() != legacy.Fingerprint() {
		t.Fatal("disabled flag changed legacy fingerprint")
	}
	save(strings.Replace(value, `"clients"`, `"shared_article_operations":true,"clients"`, 1))
	enabled, err := loadRemoteMCPFile(path, false)
	if err != nil || enabled.Fingerprint() == legacy.Fingerprint() {
		t.Fatal("opt-in did not change fingerprint")
	}
	save(strings.Replace(value, "\"clients\"", "\"shared_article_history\":false,\"clients\"", 1))
	historyDisabled, err := loadRemoteMCPFile(path, false)
	if err != nil || historyDisabled.Fingerprint() != legacy.Fingerprint() {
		t.Fatal("false history changed legacy fingerprint")
	}
	save(strings.Replace(value, "\"clients\"", "\"shared_article_history\":true,\"clients\"", 1))
	if _, err := loadRemoteMCPFile(path, false); err == nil {
		t.Fatal("history accepted without shared operations")
	}
	save(strings.Replace(value, "\"clients\"", "\"shared_article_operations\":true,\"shared_article_history\":true,\"clients\"", 1))
	history, err := loadRemoteMCPFile(path, false)
	if err != nil || history.Fingerprint() == enabled.Fingerprint() {
		t.Fatal("history did not change configured generation")
	}

	for _, bad := range []string{strings.Replace(value, `"issuer"`, `"unknown"`, 1), strings.Replace(value, `"name":"Client"`, `"name":"Client","name":"Duplicate"`, 1), strings.Repeat("x", (64<<10)+1)} {
		save(bad)
		if _, err := loadRemoteMCPFile(path, false); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
}
