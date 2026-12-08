package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestRemoteMCPNativeProtocolContract uses a real host and native-format
// grant, then reads and saves through each supported protocol version.
func TestRemoteMCPNativeProtocolContract(t *testing.T)  { runNativeProtocolContract(t, false) }
func TestRemoteMCPHistoryProtocolContract(t *testing.T) { runNativeProtocolContract(t, true) }
func runNativeProtocolContract(t *testing.T, history bool) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile, passwordFile := filepath.Join(dir, "dsn"), filepath.Join(dir, "password")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte("fixture-password-for-native-protocol"), 0600))
	must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "site", "init", "--username", "native-protocol-owner", "--password-file", passwordFile, "--modules", "analytics,collaboration,api-keys,agents"}, io.Discard))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	identity, err := store.InstalledSite(ctx)
	must(err)
	actor, err := store.SiteUserCredential(ctx, identity.SiteID, "native-protocol-owner")
	must(err)
	kind := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: identity.SiteID, TypeID: kind, Namespace: "native", Key: "article", Label: "Article"}))
	article, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: identity.SiteID, TypeID: kind, OwnerID: actor.UserID, EditorID: actor.UserID, Locale: "en", Title: "Initial draft", Slug: "native-protocol", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
	must(err)
	configFile := filepath.Join(dir, "oauth.json")
	config := `{"issuer":"https://desk.example/oauth","resource":"https://desk.example/mcp","shared_article_operations":true,"clients":[{"id":"client","name":"Client","redirect_uris":["https://client.example/cb"]}]}`
	if history {
		config = strings.Replace(config, `"shared_article_operations":true`, `"shared_article_operations":true,"shared_article_history":true`, 1)
	}
	must(os.WriteFile(configFile, []byte(config), 0600))
	protocol, err := loadRemoteMCPFile(configFile, false, nil)
	must(err)
	state, err := store.ConfigureRemoteMCP(ctx, identity.SiteID, 0, true, protocol.Fingerprint())
	must(err)
	session := sha256.Sum256([]byte("native protocol synthetic session"))
	browser := sha256.Sum256([]byte("native protocol browser"))
	code := sha256.Sum256([]byte("native protocol code"))
	must(store.CreateUserSession(ctx, identity.SiteID, actor.UserID, actor.Version, session, time.Now().Add(time.Hour)))
	scopes := "article:full-read article:save"
	if history {
		scopes += " article:history"
	}
	pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: identity.SiteID, ID: uuid.New(), Generation: state.Generation, Configuration: protocol.Fingerprint(), BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", RequestedScopes: scopes})
	must(err)
	grant, err := store.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: identity.SiteID, PendingID: pending.ID, ActorID: actor.UserID, ContentID: article.ContentID, SessionDigest: session, BrowserDigest: browser, Configuration: protocol.Fingerprint(), Generation: state.Generation, CodeDigest: code, ContentVersion: article.Version, DraftRevision: article.Revision, Scope: storage.EditorialMCPScope{ShareFullRead: true, ShareSave: true, ShareHistory: history}})
	must(err)
	token, tokenDigest, err := oauthserver.NewSecret(nil)
	must(err)
	_, err = store.ExchangeRemoteMCP(ctx, storage.RemoteMCPExchange{SiteID: identity.SiteID, Configuration: protocol.Fingerprint(), Generation: state.Generation, CodeDigest: code, TokenDigest: tokenDigest, ClientID: pending.ClientID, RedirectURI: pending.RedirectURI, Resource: pending.Resource, Challenge: pending.Challenge})
	must(err)
	registry, err := modules.Compile()
	must(err)
	must(store.UseModuleRegistry(registry))
	cfg := siteConfig{public: "https://public.example", admin: "https://desk.example", themesDir: filepath.Join(dir, "themes"), remoteMCPFile: configFile}
	handler, err := newSiteHandler(ctx, identity.SiteID, identity.HostID, store, registry, cfg)
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	rpcStatus := func(t *testing.T, version, method string, params map[string]any, status int) map[string]json.RawMessage {
		t.Helper()
		if params == nil {
			params = map[string]any{}
		}
		if version == "2026-07-28" {
			params["_meta"] = map[string]any{mcp.MetaKeyProtocolVersion: version, mcp.MetaKeyClientInfo: map[string]any{"name": "native-protocol", "version": "1"}, mcp.MetaKeyClientCapabilities: map[string]any{}}
		}
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		must(err)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/mcp", bytes.NewReader(body))
		must(err)
		req.Host = "desk.example"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", version)
		if version == "2026-07-28" {
			req.Header.Set("Mcp-Method", method)
			if method == "tools/call" {
				req.Header.Set("Mcp-Name", params["name"].(string))
			}
		}
		res, err := server.Client().Do(req)
		must(err)
		defer res.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		must(err)
		if res.StatusCode != status {
			t.Fatalf("%s %s HTTP %d: %s", version, method, res.StatusCode, raw)
		}
		if status != http.StatusOK {
			return nil
		}
		var response struct {
			Result map[string]json.RawMessage `json:"result"`
			Error  json.RawMessage            `json:"error"`
		}
		if err := json.Unmarshal(raw, &response); err != nil || len(response.Error) != 0 || response.Result == nil {
			t.Fatalf("%s %s RPC: %s (%v)", version, method, raw, err)
		}
		return response.Result
	}
	rpc := func(t *testing.T, version, method string, params map[string]any) map[string]json.RawMessage {
		return rpcStatus(t, version, method, params, http.StatusOK)
	}
	call := func(t *testing.T, version, name string, args any, wantError bool) map[string]json.RawMessage {
		t.Helper()
		params := map[string]any{"name": name}
		if args != nil {
			params["arguments"] = args
		}
		result := rpc(t, version, "tools/call", params)
		var isError bool
		if value := result["isError"]; len(value) > 0 {
			must(json.Unmarshal(value, &isError))
		}
		if isError != wantError {
			t.Fatalf("%s isError=%v", name, isError)
		}
		if wantError {
			return nil
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		must(json.Unmarshal(result["content"], &blocks))
		if len(blocks) != 1 || blocks[0].Type != "text" {
			t.Fatal("wrong native content shape")
		}
		var data map[string]json.RawMessage
		must(json.Unmarshal([]byte(blocks[0].Text), &data))
		return data
	}
	for _, version := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) {
			if version == "2026-07-28" {
				rpc(t, version, "server/discover", nil)
			} else {
				got := rpc(t, version, "initialize", map[string]any{"protocolVersion": version, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "native-protocol", "version": "1"}})
				var negotiated string
				must(json.Unmarshal(got["protocolVersion"], &negotiated))
				if negotiated != version {
					t.Fatalf("negotiated %q", negotiated)
				}
			}
			list := rpc(t, version, "tools/list", nil)
			var tools []struct {
				Name string `json:"name"`
			}
			must(json.Unmarshal(list["tools"], &tools))
			expectedTools := 2
			if history {
				expectedTools = 4
			}
			if len(tools) != expectedTools {
				t.Fatalf("native tools: %v", tools)
			}
			var readArgs any = map[string]any{}
			if version == "2024-11-05" {
				readArgs = nil
			} // omitted arguments, not JSON null
			read := call(t, version, "get_saved_article", readArgs, false)
			if version == "2024-11-05" {
				bad := rpc(t, version, "tools/call", map[string]any{"name": "get_saved_article", "arguments": nil})
				var refused bool
				must(json.Unmarshal(bad["isError"], &refused))
				if !refused {
					t.Fatal("explicit null arguments accepted")
				}
				call(t, version, "get_saved_article", map[string]any{"unknown": true}, true)
			}
			if history {
				var listArgs any = map[string]any{"limit": 1}
				if version == "2024-11-05" {
					listArgs = nil
				}
				listed := call(t, version, "list_article_revisions", listArgs, false)
				var summaries []storage.RevisionSummary
				must(json.Unmarshal(listed["items"], &summaries))
				if len(summaries) == 0 {
					t.Fatal("history list empty")
				}
				historical := call(t, version, "get_article_revision", map[string]any{"revision": summaries[0].Revision}, false)
				var retainedTitle string
				must(json.Unmarshal(historical["title"], &retainedTitle))
				if retainedTitle == "" || historical["etag"] != nil || historical["article"] != nil {
					t.Fatal("history response replaced native DTO")
				}
				call(t, version, "get_article_revision", map[string]any{"revision": 999999}, true)
				call(t, version, "list_article_revisions", map[string]any{"limit": 0}, true)
				call(t, version, "list_article_revisions", map[string]any{"before": nil}, true)
				call(t, version, "get_article_revision", map[string]any{"revision": 1, "content_id": article.ContentID}, true)
				for _, args := range []any{nil, json.RawMessage(`null`), map[string]any{"revision": nil}, map[string]any{"revision": "1"}, map[string]any{"revision": -1}} {
					call(t, version, "get_article_revision", args, true)
				}
				for _, args := range []any{json.RawMessage(`null`), map[string]any{"limit": 101}, map[string]any{"before": 0}, map[string]any{"limit": nil}} {
					call(t, version, "list_article_revisions", args, true)
				}
				for name, args := range map[string]json.RawMessage{"get_article_revision": json.RawMessage(`{"revision":1,"revision":2}`), "list_article_revisions": json.RawMessage(`{"limit":1,"limit":2}`)} {
					rpcStatus(t, version, "tools/call", map[string]any{"name": name, "arguments": args}, http.StatusBadRequest)
				}
			}

			var tag string
			must(json.Unmarshal(read["etag"], &tag))
			var previous map[string]any
			must(json.Unmarshal(read["article"], &previous))
			title := fmt.Sprintf("Saved with %s", version)
			input := map[string]any{"title": title, "slug": previous["slug"], "body": previous["body"], "values": previous["values"], "term_ids": previous["term_ids"]}
			result := call(t, version, "save_draft", map[string]any{"if_match": tag, "draft": input}, false)
			var saved map[string]any
			must(json.Unmarshal(result["article"], &saved))
			if saved["title"] != title {
				t.Fatal("native save did not persist")
			}
			if history {
				listed := call(t, version, "list_article_revisions", map[string]any{"limit": 1}, false)
				var summaries []storage.RevisionSummary
				must(json.Unmarshal(listed["items"], &summaries))
				if len(summaries) != 1 || summaries[0].Title != title {
					t.Fatal("native save did not preserve advancing history scope")
				}
			}
			call(t, version, "save_draft", map[string]any{"if_match": tag, "draft": input}, true)
		})
	}
	must(store.RevokeRemoteMCP(ctx, identity.SiteID, actor.UserID, grant, session))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/mcp", bytes.NewBufferString(`{}`))
	must(err)
	req.Host = "desk.example"
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := server.Client().Do(req)
	must(err)
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token status=%d", response.StatusCode)
	}
}
