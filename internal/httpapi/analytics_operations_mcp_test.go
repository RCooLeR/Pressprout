package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http/httptest"
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/analyticsservice"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAnalyticsOperationsMCPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "analytics-protocol", password, access.Admin, "", true)
	must(t, err)
	session, err := identity.SignIn(ctx, site, "analytics-protocol", password)
	must(t, err)
	digest, err := sessionDigest(session.Token)
	must(t, err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(t, err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	must(t, store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "analytics", Key: "protocol", Label: "Analytics protocol"}))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Protocol report", Body: []byte("[]")})
	must(t, err)
	now := time.Now().UTC()
	today := now.Format(time.DateOnly)
	from := now.AddDate(0, 0, -2).Format(time.DateOnly)
	must(t, store.RecordAnalyticsDay(ctx, site, host, storage.AnalyticsDayBatch{At: now, Totals: storage.AnalyticsTotals{Views: 7, ListingViews: 3, Searches: 7, EmptySearches: 1}, Articles: []storage.AnalyticsArticleCount{{ContentID: draft.ContentID, Locale: "en", Views: 7}}, Listings: []storage.AnalyticsListingCount{{Kind: storage.ListingHome, Locale: "en", Views: 1}, {Kind: storage.ListingHome, Locale: "uk", Views: 1}, {Kind: storage.ListingHome, Locale: "pl", Views: 1}}, Searches: []storage.AnalyticsSearchCount{{Locale: "en", Term: "=garden", Searches: 4, Empty: 1}, {Locale: "uk", Term: "насіння", Searches: 3}}, Referrers: []storage.AnalyticsReferrerCount{{Host: "www.google.com", Views: 3}, {Host: "example.org", Views: 2}}}))
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Analytics client", RedirectURIs: []string{"https://client.example/cb"}}}})
	must(t, err)
	config, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(t, err)
	remote, err := remotemcp.New(store, site, protocol, config.Generation, "https://desk.example", host)
	must(t, err)
	all := []string{}
	for _, route := range machineops.AnalyticsRoutes() {
		all = append(all, route.ID)
	}
	issued, err := store.CreatePersonalKey(ctx, authority, "analytics protocol reports", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(t, err)
	issue := func(scopes []string) (string, uuid.UUID) {
		t.Helper()
		browser := sha256.Sum256([]byte(uuid.NewString()))
		verifier := strings.Repeat("A", 43)
		challenge, err := oauthserver.PKCEChallenge(verifier)
		must(t, err)
		pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: strings.Join(storage.AgentScopeNames(), " ")})
		must(t, err)
		code, codeDigest, err := oauthserver.NewSecret(nil)
		must(t, err)
		id, err := approveAgentScopes(ctx, store, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, scopes)
		must(t, err)
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"}, "redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"}, "code_verifier": {verifier}}
		r := httptest.NewRequest("POST", "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		remote.TokenHandler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("token exchange HTTP%d", w.Code)
		}
		var out struct {
			AccessToken string `json:"access_token"`
			Scope       string `json:"scope"`
		}
		must(t, json.Unmarshal(w.Body.Bytes(), &out))
		if out.AccessToken == "" {
			t.Fatal("missing token")
		}
		return out.AccessToken, id
	}
	token, grantID := issue(keyCapabilities(all))
	// A connection without the analytics scope sees no analytics tool.
	unscoped, _ := issue([]string{"content"})
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(t, err)
	deskRequest := editorialAIRequest(t, &api, origin)
	keyRequest := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://desk.example"+path, nil)
		r.Header.Set("Authorization", "Bearer "+issued.Credential)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("key report HTTP%d", w.Code)
		}
		return w
	}
	rpc := func(t *testing.T, version, credential, method string, params map[string]any, status int) (map[string]json.RawMessage, *jsonrpc.Error) {
		t.Helper()
		if params == nil {
			params = map[string]any{}
		}
		if version == "2026-07-28" {
			params["_meta"] = map[string]any{mcp.MetaKeyProtocolVersion: version, mcp.MetaKeyClientInfo: map[string]any{"name": "analytics-protocol", "version": "1"}, mcp.MetaKeyClientCapabilities: map[string]any{}}
		}
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		must(t, err)
		r := httptest.NewRequest("POST", "https://desk.example/mcp", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+credential)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", version)
		if version == "2026-07-28" {
			r.Header.Set("Mcp-Method", method)
			if method == "tools/call" {
				r.Header.Set("Mcp-Name", params["name"].(string))
			}
		}
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s HTTP%d wanted%d", version, method, w.Code, status)
		}
		if status == 401 {
			return nil, nil
		}
		var result struct {
			JSONRPC string                     `json:"jsonrpc"`
			ID      int                        `json:"id"`
			Result  map[string]json.RawMessage `json:"result"`
			Error   *jsonrpc.Error             `json:"error"`
		}
		must(t, json.Unmarshal(w.Body.Bytes(), &result))
		if result.JSONRPC != "2.0" || result.ID != 1 || (result.Error != nil && result.Result != nil) {
			t.Fatal("invalid JSON-RPC response envelope")
		}
		return result.Result, result.Error
	}
	call := func(t *testing.T, version, credential, name string, args any, wantError bool) []byte {
		t.Helper()
		params := map[string]any{"name": name}
		if args != nil {
			params["arguments"] = args
		}
		result, rpcError := rpc(t, version, credential, "tools/call", params, 200)
		var isError bool
		if raw := result["isError"]; len(raw) > 0 {
			must(t, json.Unmarshal(raw, &isError))
		}
		if rpcError != nil {
			t.Fatalf("%s %s returned an unexpected protocol error", version, name)
		}
		if isError {
			if !wantError {
				t.Fatalf("%s %s tool refused", version, name)
			}
			return nil
		}
		if wantError {
			t.Fatalf("%s %s unexpectedly allowed", version, name)
		}
		var content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		must(t, json.Unmarshal(result["content"], &content))
		if len(content) != 1 || content[0].Type != "text" {
			t.Fatal("analytics result shape changed")
		}
		return []byte(content[0].Text)
	}
	denied := func(t *testing.T, version, credential, name string, args any) {
		t.Helper()
		// SEP-2575 maps InvalidParams to HTTP 400; older protocols carry it in HTTP 200.
		status := 200
		if version == "2026-07-28" {
			status = 400
		}
		result, rpcError := rpc(t, version, credential, "tools/call", map[string]any{"name": name, "arguments": args}, status)
		if result != nil || rpcError == nil || rpcError.Code != jsonrpc.CodeInvalidParams || rpcError.Message != fmt.Sprintf("unknown tool %q", name) {
			t.Fatalf("%s %s did not return the exact unapproved-tool error", version, name)
		}
	}
	for _, version := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) {
			if version == "2026-07-28" {
				_, failed := rpc(t, version, token, "server/discover", nil, 200)
				if failed != nil {
					t.Fatal("discover failed")
				}
			} else {
				result, failed := rpc(t, version, token, "initialize", map[string]any{"protocolVersion": version, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "analytics-protocol", "version": "1"}}, 200)
				var negotiated string
				must(t, json.Unmarshal(result["protocolVersion"], &negotiated))
				if failed != nil || negotiated != version {
					t.Fatal("protocol negotiation changed")
				}
			}
			listed, failed := rpc(t, version, token, "tools/list", nil, 200)
			if failed != nil {
				t.Fatal("discovery failed")
			}
			var tools []struct {
				Name string `json:"name"`
			}
			must(t, json.Unmarshal(listed["tools"], &tools))
			names := []string{}
			for _, tool := range tools {
				names = append(names, tool.Name)
			}
			assertAgentTools(t, names, all)

			for _, route := range machineops.AnalyticsRoutes() {
				if route.ID == "setAnalyticsSettings" || route.ID == "exportAnalytics" {
					continue
				}
				path := strings.TrimPrefix(route.Pattern, "GET ")
				path = strings.ReplaceAll(path, "{id}", draft.ContentID.String())
				args := map[string]any{}
				if route.ID == "getAnalyticsArticle" {
					args["content_id"] = draft.ContentID.String()
				}
				mcpBody := call(t, version, token, route.ID, args, false)
				sessionReply := deskRequest("GET", path, session.Token, "", nil, 200)
				keyReply := keyRequest(path)
				var native, keyData, mcpData any
				must(t, json.Unmarshal(sessionReply.Body.Bytes(), &native))
				must(t, json.Unmarshal(keyReply.Body.Bytes(), &keyData))
				must(t, json.Unmarshal(completeList(t, mcpBody), &mcpData))
				if route.ID == "getAnalyticsSettings" {
					mcpData = mcpData.(map[string]any)["setting"]
				}
				if route.ID == "getAnalyticsNotFound" {
					native.(map[string]any)["can_redirect"] = false
				}
				if !reflect.DeepEqual(native, mcpData) || !reflect.DeepEqual(keyData, mcpData) {
					t.Fatalf("%s lost native session/key/MCP report parity", route.ID)
				}
			}
			for _, report := range []string{"days", "articles", "listings", "referrers", "searches"} {
				path := "/api/v1/analytics/export.csv?report=" + report + "&from=" + from + "&to=" + today
				native := deskRequest("GET", path, session.Token, "", nil, 200)
				key := keyRequest(path)
				if !bytes.Equal(native.Body.Bytes(), key.Body.Bytes()) {
					t.Fatal("CSV key/session parity changed")
				}
				var csvBody bytes.Buffer
				writer := csv.NewWriter(&csvBody)
				writer.UseCRLF = true
				cursor := ""
				count := 0
				for page := 0; page < 100; page++ {
					args := map[string]any{"limit": 1}
					if cursor == "" {
						args["report"] = report
						args["from"] = from
						args["to"] = today
					} else {
						args["cursor"] = cursor
					}
					var out analyticsservice.ExportPage
					must(t, json.Unmarshal(call(t, version, token, "exportAnalytics", args, false), &out))
					if page == 0 {
						must(t, writer.Write(out.Columns))
					}
					for _, row := range out.Rows {
						must(t, writer.Write(row))
						count++
					}
					cursor = out.Next
					if cursor == "" {
						if out.TotalRows != count || out.TotalCSVBytes != int64(native.Body.Len()) {
							t.Fatal("structured transfer totals changed")
						}
						break
					}
					if page == 99 {
						t.Fatal("continuation did not terminate")
					}
				}
				writer.Flush()
				must(t, writer.Error())
				if !bytes.Equal(native.Body.Bytes(), csvBody.Bytes()) {
					t.Fatalf("%s structured rows differ from native CSV", report)
				}
			}
			var settings analyticsSettingsEnvelopeTest
			must(t, json.Unmarshal(call(t, version, token, "getAnalyticsSettings", map[string]any{}, false), &settings))
			saved := call(t, version, token, "setAnalyticsSettings", map[string]any{"if_match": settings.ETag, "not_found_monitor": !settings.Setting.NotFoundMonitor, "excluded_ips": "198.51.100.7, 2001:db8::/32"}, false)
			var updated analyticsSettingsEnvelopeTest
			must(t, json.Unmarshal(saved, &updated))
			if updated.Setting.Version != settings.Setting.Version+1 || updated.Setting.ExcludedIPs != "198.51.100.7\n2001:db8::/32" {
				t.Fatalf("MCP settings CAS or excluded_ips changed: %+v", updated.Setting)
			}
			// Omitting excluded_ips preserves the saved list.
			saved2 := call(t, version, token, "setAnalyticsSettings", map[string]any{"if_match": updated.ETag, "not_found_monitor": settings.Setting.NotFoundMonitor}, false)
			var preserved analyticsSettingsEnvelopeTest
			must(t, json.Unmarshal(saved2, &preserved))
			if preserved.Setting.Version != updated.Setting.Version+1 || preserved.Setting.ExcludedIPs != updated.Setting.ExcludedIPs {
				t.Fatalf("MCP settings omit excluded_ips should preserve: %+v", preserved.Setting)
			}
			call(t, version, token, "setAnalyticsSettings", map[string]any{"if_match": preserved.ETag, "not_found_monitor": true, "excluded_ips": "not-an-ip"}, true)
			call(t, version, token, "setAnalyticsSettings", map[string]any{"if_match": settings.ETag, "not_found_monitor": true}, true)
			denied(t, version, unscoped, "setAnalyticsSettings", map[string]any{"if_match": preserved.ETag, "not_found_monitor": true})
			denied(t, version, unscoped, "exportAnalytics", map[string]any{})
			call(t, version, token, "getAnalyticsSummary", map[string]any{"site_id": uuid.NewString()}, true)
			call(t, version, token, "exportAnalytics", map[string]any{"cursor": "invalid"}, true)
		})
	}
	must(t, store.RevokeAgentConnection(ctx, authority, grantID))
	_, _ = rpc(t, "2025-11-25", token, "tools/list", nil, 401)
}

type analyticsSettingsEnvelopeTest struct {
	Setting storage.AnalyticsSetting `json:"setting"`
	ETag    string                   `json:"etag"`
}
