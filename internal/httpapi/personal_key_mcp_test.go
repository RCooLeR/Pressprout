package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	capabilities := append(keyCapabilities([]string{"listArticles", "createDraft", "publish"}), "forms")
	issued, err := s.CreatePersonalKey(ctx, authority, "Key tools", storage.PersonalKeyPolicy{Capabilities: capabilities, Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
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
	assertAgentTools(t, names, []string{"listArticles", "createDraft"}, "publish", "forms")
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

	// The key is English-only even though its owner can see both languages.
	typ, field := uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "test", Key: "survey", Label: "Survey",
		Fields: []storage.FieldDefinition{{ID: field, Key: "count", Label: "Count", Kind: "integer"}}}))
	for _, locale := range []string{"en", "fr"} {
		_, err := s.SaveForm(ctx, site, 0, storage.FormDefinition{Key: "survey-" + locale, Locale: locale, Title: "Survey",
			TypeID: typ, FieldIDs: []uuid.UUID{field}, NotifyFrom: "desk@example.org", NotifyTo: locale + "@example.org"})
		must(err)
		draft, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: "Survey", Slug: "survey-" + locale, Body: []byte(`[]`)})
		must(err)
		_, err = s.ReconcileContentQuality(ctx, storage.QualityCheck{SiteID: site, ActorID: actor, ContentID: draft.ContentID,
			Revision: draft.Revision, ExpectedVersion: draft.Version, CompleteRules: []string{"missing_alt"},
			Findings: []storage.QualityCandidate{{Rule: "missing_alt", Occurrence: "image-1"}}})
		must(err)
	}
	read := func(name string, args map[string]any, dst any) {
		t.Helper()
		result := rpc("tools/call", map[string]any{"name": name, "arguments": args})
		var parts []struct{ Text string }
		must(json.Unmarshal(result["content"], &parts))
		if len(parts) != 1 || string(result["isError"]) == "true" {
			t.Fatalf("could not read %s", name)
		}
		must(json.Unmarshal([]byte(parts[0].Text), dst))
	}
	t.Run("scoped forms", func(t *testing.T) {
		var page storage.SiteFormsPage
		read("list_public_forms", map[string]any{}, &page)
		if len(page.Items) != 1 || page.Items[0].Definition.Locale != "en" || page.NextCursor != "" {
			t.Error("form listing exceeded the key's locale")
		}
	})
	t.Run("scoped quality queue", func(t *testing.T) {
		for _, args := range []map[string]any{{}, {"locale": "en"}, {"limit": 1}} {
			var page struct {
				Items []storage.QualityFinding `json:"items"`
				Next  string                   `json:"next"`
			}
			read("list_quality_queue", args, &page)
			if len(page.Items) != 1 || page.Items[0].Locale != "en" || page.Next != "" {
				t.Error("quality queue exceeded the key's locale")
			}
		}
		result := rpc("tools/call", map[string]any{"name": "list_quality_queue", "arguments": map[string]string{"locale": "fr"}})
		if string(result["isError"]) != "true" {
			t.Error("a different locale should be refused")
		}
	})
	t.Run("linked section quality", func(t *testing.T) {
		must(s.EnableReusableSections(ctx, site))
		create := func(typeID uuid.UUID, block string) storage.Snapshot {
			t.Helper()
			snap, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Title: "Visit", Locale: "en",
				Body: fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[%s]}`, block)})
			must(err)
			return snap
		}
		section := create(storage.SectionTypeID(site), fmt.Sprintf(`{"id":%q,"type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Read more","marks":[{"type":"link","attrs":{"href":"/retired"}}]}]}]}}}`, uuid.New()))
		article := create(typ, fmt.Sprintf(`{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}`, uuid.New(), section.ContentID, section.Revision))
		origin, err := url.Parse("https://public.example")
		must(err)
		remote.PublicOrigin, remote.PublicHandler = origin, http.NotFoundHandler()
		var checked struct {
			Result            storage.QualityCheckResult `json:"result"`
			UncheckedSections int                        `json:"unchecked_sections"`
		}
		read("check_article_quality", map[string]any{"content_id": article.ContentID}, &checked)
		if checked.Result.Created != 1 || checked.UncheckedSections != 0 {
			t.Errorf("the tool missed a linked section: %+v", checked)
		}
	})
}
