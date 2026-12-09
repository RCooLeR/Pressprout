package httpserver

import (
	"strings"
	"testing"
)

func TestInjectAdminBarHTML(t *testing.T) {
	snippet := renderAdminBarSnippet(adminBarPayload{
		Username:     "admin",
		Role:         "admin",
		Environment:  "staging",
		AdminOrigin:  "https://pressprout.org",
		ShowBar:      true,
		DebugEnabled: true,
		Page:         adminBarPagePayload{Path: "/hello", Status: 200, Title: "Hello </script> World"},
	})
	if strings.Contains(string(snippet), "</script> World") {
		t.Fatal("renderAdminBarSnippet did not escape closing script sequence")
	}

	doc := []byte("<!doctype html><html><body><main>Hi</main></body></html>")
	injected := string(injectAdminBarHTML(doc, snippet))
	if !strings.Contains(injected, "<pressprout-admin-bar></pressprout-admin-bar>") {
		t.Fatalf("missing custom element in injected HTML: %s", injected)
	}
	if strings.Index(injected, "<pressprout-admin-bar>") > strings.Index(injected, "</body>") {
		t.Fatalf("expected injection before </body>: %s", injected)
	}

	withMarker := []byte("<html><body><!-- pressprout-admin-bar --><main>Hi</main></body></html>")
	replaced := string(injectAdminBarHTML(withMarker, snippet))
	if strings.Contains(replaced, AdminBarSlotMarker) || strings.Index(replaced, "<pressprout-admin-bar>") > strings.Index(replaced, "<main>") {
		t.Fatalf("expected marker replacement before <main>: %s", replaced)
	}
}
