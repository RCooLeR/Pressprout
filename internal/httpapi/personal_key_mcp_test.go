package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A personal key is a bearer at /mcp: tools/list answers with the key's
// reads and draft-only writes, never publication, and the tools that read
// the key's grant again accept it.
func TestPersonalKeyMCPToolsHTTPContract(t *testing.T) {
	ctx, s := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(s)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "key-mcp-tools", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "key-mcp-tools", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	// The key also holds publication, which a key never reaches over MCP.
	issued, err := s.CreatePersonalKey(ctx, authority, "Key tools", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listArticles", "createDraft", "publish"}), Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Key client", RedirectURIs: []string{"https://client.example/cb"}}}})
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(s, site, protocol, config.Generation, "https://desk.example", host)
	must(err)
	rpc := func(method string, params any) map[string]json.RawMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		must(err)
		r := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+issued.Credential)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("MCP %s = HTTP %d", method, w.Code)
		}
		var out struct {
			Result map[string]json.RawMessage
			Error  json.RawMessage
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		if len(out.Error) != 0 {
			t.Fatalf("MCP %s error: %s", method, out.Error)
		}
		return out.Result
	}

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "key-tools", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	names := []string{}
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	assertAgentTools(t, names, []string{"listArticles", "createDraft"}, "publish")
	for _, name := range []string{"publish", "unpublish", "schedule", "trashArticle"} {
		if slices.Contains(names, name) {
			t.Fatal("a key listed a publication tool", name)
		}
	}
	if !slices.Contains(names, "get_writing_guide") {
		t.Fatal("a key with content lost the writing guide tool")
	}

	// The writing guide reads the key's grant again before it answers.
	result := rpc("tools/call", map[string]any{"name": "get_writing_guide", "arguments": map[string]any{"locale": "en"}})
	var failed bool
	if len(result["isError"]) > 0 {
		must(json.Unmarshal(result["isError"], &failed))
	}
	var content []struct{ Text string }
	must(json.Unmarshal(result["content"], &content))
	if failed || len(content) != 1 {
		t.Fatal("the key's grant was not read again")
	}
	var guide struct {
		Locale string `json:"locale"`
	}
	must(json.Unmarshal([]byte(content[0].Text), &guide))
	if guide.Locale != "en" {
		t.Fatal("writing guide answer changed")
	}
}
