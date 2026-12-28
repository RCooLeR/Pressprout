package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestTaxonomyInspectionHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "target-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "target-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{"taxonomyTermUsage", "listTaxonomyTranslations", "listTaxonomyAliases"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Taxonomy inspection", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Target client", RedirectURIs: []string{"https://client.example/cb"}}}})
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(s, site, protocol, config.Generation, "https://desk.example", host)
	must(err)
	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("A", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	pending, err := s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: strings.Join(storage.AgentScopeNames(), " ")})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	grant, err := approveAgent(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, all)
	must(err)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"}, "redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"}, "code_verifier": {verifier}}
	request := httptest.NewRequest("POST", "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reply := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal("token exchange refused")
	}
	var exchanged struct {
		AccessToken string `json:"access_token"`
	}
	must(json.Unmarshal(reply.Body.Bytes(), &exchanged))
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	desk := editorialAIRequest(t, &api, origin)
	key := func(method, path, tag string, payload any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if payload != nil {
			body, err = json.Marshal(payload)
			must(err)
		}
		r := httptest.NewRequest(method, origin.String()+path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+issued.Credential)
		if payload != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		if tag != "" {
			r.Header.Set("If-Match", tag)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s key HTTP%d wanted%d", method, w.Code, status)
		}
		return w
	}
	rpc := func(method string, params any) map[string]json.RawMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		must(err)
		body = bytes.ReplaceAll(body, []byte("🌱"), []byte(`\ud83c\udf31`))
		r := httptest.NewRequest("POST", origin.String()+"/mcp", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+exchanged.AccessToken)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("MCP HTTP%d", w.Code)
		}
		var out struct {
			Result map[string]json.RawMessage
			Error  json.RawMessage
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		if len(out.Error) != 0 {
			t.Fatal("unexpected MCP protocol error")
		}
		return out.Result
	}
	call := func(name string, args any, wantError bool) json.RawMessage {
		t.Helper()
		result := rpc("tools/call", map[string]any{"name": name, "arguments": args})
		var failed bool
		if len(result["isError"]) > 0 {
			must(json.Unmarshal(result["isError"], &failed))
		}
		if failed != wantError {
			t.Fatal("MCP tool outcome changed", name)
		}
		var content []struct{ Text string }
		must(json.Unmarshal(result["content"], &content))
		if len(content) != 1 {
			t.Fatal("MCP response shape changed")
		}
		return json.RawMessage(content[0].Text)
	}

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "taxonomy-inspection", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	for _, id := range all {
		if !names[id] {
			t.Fatal("missing independently approved tool", id)
		}
	}
	term, err := s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "category", Locale: "en", Label: "Café", Slug: "café"})
	must(err)
	for _, slug := range []string{"middle", "current"} {
		_, err = s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, TermID: term.ID, Kind: term.Kind, Locale: term.Locale, Label: term.Label, Slug: slug})
		must(err)
	}
	_, err = s.CreateTaxonomyTranslation(ctx, site, term.ID, "uk", "Coffee", "coffee", "Private detailed text")
	must(err)
	typeID := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "contract", Key: "inspection", Label: "Inspection"}))
	_, err = s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Usage", Slug: "usage", Body: []byte("[]"), TermIDs: []uuid.UUID{term.ID}})
	must(err)
	paths := map[string]string{"taxonomyTermUsage": "/usage", "listTaxonomyTranslations": "/translations", "listTaxonomyAliases": "/aliases"}
	base := "/api/v1/taxonomy/terms/" + term.ID.String()
	compare := func(op, query string, args map[string]any) []byte {
		t.Helper()
		args["term_id"] = term.ID.String()
		path := base + paths[op] + "?" + query
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		raw := call(op, args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native/key/MCP inspection differs", op)
		}
		for _, w := range []*httptest.ResponseRecorder{native, machine} {
			if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("ETag") != "" {
				t.Fatal("inspection cache policy", op)
			}
		}
		if strings.Contains(string(raw), "admin_email") || strings.Contains(string(raw), "Private detailed text") {
			t.Fatal("private detail leak")
		}
		if key("HEAD", path, "", nil, 200).Body.Len() != 0 {
			t.Fatal("HEAD body")
		}
		return raw
	}
	raw := compare("taxonomyTermUsage", "locale=EN", map[string]any{"locale": "EN"})
	var usage map[string]any
	must(json.Unmarshal(raw, &usage))
	if usage["articles"] != 1.0 || usage["published"] != 0.0 || usage["revision"] == "" || len(usage) != 6 {
		t.Fatal("usage counts", usage)
	}
	raw = compare("listTaxonomyTranslations", "limit=1", map[string]any{"limit": 1})
	var translations contentservice.TaxonomyTranslationPage
	must(json.Unmarshal(raw, &translations))
	if len(translations.Items) != 1 || translations.Next != "en" {
		t.Fatal("translation cursor")
	}
	raw = compare("listTaxonomyTranslations", "limit=1&after=en", map[string]any{"limit": 1, "after": "en"})
	translations = contentservice.TaxonomyTranslationPage{}
	must(json.Unmarshal(raw, &translations))
	if len(translations.Items) != 1 || translations.Items[0].Locale != "uk" || translations.Next != "" {
		t.Fatal("next translation")
	}
	raw = compare("listTaxonomyAliases", "locale=en&limit=1", map[string]any{"locale": "en", "limit": 1})
	var aliases contentservice.TaxonomyAliasPage
	must(json.Unmarshal(raw, &aliases))
	if len(aliases.Items) != 1 || aliases.Next != "café" {
		t.Fatal("alias cursor", aliases)
	}
	raw = compare("listTaxonomyAliases", "locale=en&limit=1&after="+url.QueryEscape(aliases.Next), map[string]any{"locale": "en", "limit": 1, "after": aliases.Next})
	aliases = contentservice.TaxonomyAliasPage{}
	must(json.Unmarshal(raw, &aliases))
	if len(aliases.Items) != 1 || aliases.Items[0] != "middle" || aliases.Next != "" {
		t.Fatal("next alias")
	}
	compare("listTaxonomyAliases", "locale=en&after=zzzz", map[string]any{"locale": "en", "after": "zzzz"})
	for _, op := range all {
		q := "locale=en"
		args := map[string]any{"term_id": term.ID.String(), "locale": "en"}
		if op == "listTaxonomyTranslations" {
			q = ""
			delete(args, "locale")
		}
		key("GET", base+paths[op]+"?"+q+"&admin_email=x", "", nil, 400)
		args["admin_email"] = "x"
		call(op, args, true)
		key("GET", "/api/v1/taxonomy/terms/"+uuid.NewString()+paths[op]+"?"+q, "", nil, 404)
	}
	foreign, err := s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: uuid.New(), Kind: "category", Locale: "en", Label: "Foreign", Slug: "foreign"})
	must(err)
	for _, op := range all {
		q := "locale=en"
		if op == "listTaxonomyTranslations" {
			q = ""
		}
		key("GET", "/api/v1/taxonomy/terms/"+foreign.ID.String()+paths[op]+"?"+q, "", nil, 404)
	}
	for _, scope := range []string{"en"} {
		if _, err := s.CreatePersonalKey(ctx, authority, "restricted inspection", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("restricted inspection key accepted")
		}
	}
	_, err = identity.CreateUser(ctx, site, "inspection-editor", password, access.Publisher, "", false)
	must(err)
	editor, err := identity.SignIn(ctx, site, "inspection-editor", password)
	must(err)
	for _, op := range all {
		q := "locale=en"
		if op == "listTaxonomyTranslations" {
			q = ""
		}
		desk("GET", base+paths[op]+"?"+q, editor.Token, "", nil, 403)
	}
	service := contentservice.Service{Store: s}
	for _, allowed := range all {
		single, err := s.CreatePersonalKey(ctx, authority, "single inspection", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{allowed}), ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		_, singleDigest, err := storage.ParsePersonalKeyCredential(single.Credential)
		must(err)
		for _, requested := range all {
			a := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: single.Key.ID, KeyVersion: 1, KeyDigest: singleDigest, Operation: requested}
			q := "locale=en"
			if requested == "listTaxonomyTranslations" {
				q = ""
			}
			// The taxonomy capability covers every inspection.
			result, err := service.TaxonomyInspection(ctx, a, requested, term.ID, q)
			must(err)
			_, err = service.EncodeTaxonomyInspection(ctx, result)
			must(err)
		}
	}
	_, kd, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuth := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: "listTaxonomyTranslations"}
	prepared, err := service.TaxonomyInspection(ctx, keyAuth, "listTaxonomyTranslations", term.ID, "")
	must(err)
	oversized := prepared
	oversized.Data = strings.Repeat("x", contentservice.ResponseLimit+1)
	if _, err = service.EncodeTaxonomyInspection(ctx, oversized); !errors.Is(err, contentservice.ErrResponseTooLarge) {
		t.Fatal("unbounded inspection", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = service.EncodeTaxonomyInspection(ctx, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released prepared inspection", err)
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuth := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuth, err := s.LookupRemoteMCPOperation(ctx, remoteAuth, "taxonomyTermUsage")
	must(err)
	prepared, err = service.TaxonomyInspection(ctx, oauthAuth, "taxonomyTermUsage", term.ID, "locale=en")
	must(err)
	must(s.RevokeAgentConnection(ctx, authority, grant))
	if _, err = service.EncodeTaxonomyInspection(ctx, prepared); err == nil {
		t.Fatal("revoked OAuth released usage")
	}
	prepared, err = service.TaxonomyInspection(ctx, storage.OperationAuthority(authority), "listTaxonomyAliases", term.ID, "locale=en")
	must(err)
	// The last administrator cannot be demoted.
	_, err = identity.CreateUser(ctx, site, "second-admin", uuid.NewString(), access.Admin, "", false)
	must(err)
	must(identity.ChangeGrant(ctx, site, "target-protocol", access.Publisher, ""))
	if _, err = service.EncodeTaxonomyInspection(ctx, prepared); err == nil {
		t.Fatal("changed account released aliases")
	}
}
