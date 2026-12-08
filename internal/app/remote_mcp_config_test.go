package app

import (
	"os"
	"path/filepath"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"slices"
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
	legacy, err := loadRemoteMCPFile(path, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	save(strings.Replace(value, `"clients"`, `"shared_article_operations":false,"clients"`, 1))
	unchanged, err := loadRemoteMCPFile(path, false, nil)
	if err != nil || unchanged.Fingerprint() != legacy.Fingerprint() {
		t.Fatal("disabled flag changed legacy fingerprint")
	}
	save(strings.Replace(value, `"clients"`, `"shared_article_operations":true,"clients"`, 1))
	enabled, err := loadRemoteMCPFile(path, false, nil)
	if err != nil || enabled.Fingerprint() == legacy.Fingerprint() {
		t.Fatal("opt-in did not change fingerprint")
	}
	save(strings.Replace(value, "\"clients\"", "\"shared_article_history\":false,\"clients\"", 1))
	historyDisabled, err := loadRemoteMCPFile(path, false, nil)
	if err != nil || historyDisabled.Fingerprint() != legacy.Fingerprint() {
		t.Fatal("false history changed legacy fingerprint")
	}
	save(strings.Replace(value, "\"clients\"", "\"shared_article_history\":true,\"clients\"", 1))
	if _, err := loadRemoteMCPFile(path, false, nil); err == nil {
		t.Fatal("history accepted without shared operations")
	}
	save(strings.Replace(value, "\"clients\"", "\"shared_article_operations\":true,\"shared_article_history\":true,\"clients\"", 1))
	history, err := loadRemoteMCPFile(path, false, nil)
	if err != nil || history.Fingerprint() == enabled.Fingerprint() {
		t.Fatal("history did not change configured generation")
	}

	// Agent connections are always configured: every capability scope is offered
	// whatever the shared-article flags say, and the removed site flag is unknown.
	for _, old := range []string{value, strings.Replace(value, `"clients"`, `"shared_article_operations":true,"shared_article_history":true,"clients"`, 1)} {
		save(old)
		server, err := loadRemoteMCPFile(path, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, resource := server.Metadata()
		for _, scope := range storage.AgentScopeNames() {
			if !slices.Contains(resource.ScopesSupported, scope) {
				t.Fatalf("capability scope %s missing", scope)
			}
		}
		for _, scope := range []string{"admin:read", "admin:write", "admin:transfer"} {
			if slices.Contains(resource.ScopesSupported, scope) {
				t.Fatalf("removed scope %s offered", scope)
			}
		}
		save(strings.Replace(old, `"clients"`, `"shared_site_operations":true,"clients"`, 1))
		if _, err := loadRemoteMCPFile(path, false, nil); err == nil {
			t.Fatal("removed site operations flag accepted")
		}
	}
	// A client may be marked native.
	save(strings.Replace(value, `"redirect_uris"`, `"native":true,"redirect_uris"`, 1))
	if _, err := loadRemoteMCPFile(path, false, nil); err != nil {
		t.Fatal("native client refused")
	}

	for _, bad := range []string{strings.Replace(value, `"issuer"`, `"unknown"`, 1), strings.Replace(value, `"name":"Client"`, `"name":"Client","name":"Duplicate"`, 1), strings.Repeat("x", (64<<10)+1)} {
		save(bad)
		if _, err := loadRemoteMCPFile(path, false, nil); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
}
