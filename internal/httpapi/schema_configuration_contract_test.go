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
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/schemaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSchemaConfigurationHTTPMCPContract(t *testing.T) {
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
	all := []string{"getTypeSettings", "getFieldGroup"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Operational reports", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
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
	publicOrigin, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: publicOrigin, RemoteMCP: remote})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "schema-configuration-fixture", "version": "1"}})
	typeID, foreignType := uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "fixture", Key: "records", Label: "Records"}))
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: uuid.New(), TypeID: foreignType, Namespace: "fixture", Key: "foreign", Label: "Foreign"}))
	typePath := "/api/v1/types/" + typeID.String() + "/settings"
	compare := func(path, op string, args map[string]any, tag string) []byte {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		raw := call(op, args, false)
		var a, b, envelope map[string]any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &envelope))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, envelope["data"]) || native.Header().Get("ETag") != tag || machine.Header().Get("ETag") != tag || envelope["etag"] != tag {
			t.Fatal("schema DTO/ETag parity", op)
		}
		if machine.Header().Get("Cache-Control") != "private, no-store" || key("HEAD", path, "", nil, 200).Body.Len() != 0 {
			t.Fatal("schema response cache or HEAD")
		}
		return native.Body.Bytes()
	}
	if raw := compare(typePath, "getTypeSettings", map[string]any{"type_id": typeID.String()}, `"0"`); !bytes.Contains(raw, []byte(`"version":0`)) {
		t.Fatal("default type settings")
	}
	_, err = s.SaveTypeSettings(ctx, site, typeID, 0, storage.TypeSettings{PluralLabel: "Updated records"})
	must(err)
	if raw := compare(typePath, "getTypeSettings", map[string]any{"type_id": typeID.String()}, `"1"`); !bytes.Contains(raw, []byte("Updated records")) {
		t.Fatal("updated type settings")
	}
	var optionField uuid.UUID
	for _, loc := range []string{"options", "category", "tag", "users"} {
		field := storage.FieldDefinition{ID: uuid.New(), Key: "private_note", Label: "Private definition", Kind: "text"}
		if loc == "options" {
			optionField = field.ID
		}
		switch loc {
		case "options":
			_, err = s.DefineOptionPage(ctx, site, 0, storage.OptionPageDefinition{OptionPageSummary: storage.OptionPageSummary{Key: "sample", Title: "Sample"}, Fields: []storage.FieldDefinition{field}})
		case "users":
			_, err = s.DefineUserFieldGroup(ctx, site, 0, storage.UserFieldGroupDefinition{UserFieldGroupSummary: storage.UserFieldGroupSummary{Key: "sample", Title: "Sample"}, Fields: []storage.FieldDefinition{field}})
		default:
			_, err = s.DefineTaxonomyFieldGroup(ctx, site, loc, 0, storage.TaxonomyFieldGroupDefinition{TaxonomyFieldGroupSummary: storage.TaxonomyFieldGroupSummary{Key: "sample", Title: "Sample"}, Fields: []storage.FieldDefinition{field}})
		}
		must(err)
	}
	secretValue := "saved option value must stay private"
	_, err = s.SaveOptionEdition(ctx, site, actor, digest, "sample", "en", 0, 1, []storage.FieldValue{{ID: uuid.New(), FieldID: optionField, State: "scalar", Kind: "text", Text: &secretValue}})
	must(err)
	_, err = s.DefineOptionPage(ctx, site, 0, storage.OptionPageDefinition{OptionPageSummary: storage.OptionPageSummary{Key: "empty", Title: "Empty"}})
	must(err)
	for _, loc := range []string{"options", "category", "tag", "users"} {
		path := "/api/v1/field-groups/" + loc + "/sample"
		raw := compare(path, "getFieldGroup", map[string]any{"location": loc, "key": "sample"}, `"1"`)
		if !bytes.Contains(raw, []byte("private_note")) || bytes.Contains(raw, []byte(secretValue)) {
			t.Fatal("private schema or saved-value boundary", loc)
		}
	}
	empty := compare("/api/v1/field-groups/options/empty", "getFieldGroup", map[string]any{"location": "options", "key": "empty"}, `"1"`)
	if !bytes.Contains(empty, []byte(`"fields":[]`)) {
		t.Fatal("empty schema array")
	}
	desk("GET", typePath+"?ignored=yes", session.Token, "", nil, 200)
	key("GET", typePath+"?ignored=yes", "", nil, 400)
	key("GET", "/api/v1/types/"+strings.ToUpper(typeID.String())+"/settings", "", nil, 404)
	key("GET", "/api/v1/types/"+foreignType.String()+"/settings", "", nil, 404)
	key("GET", "/api/v1/field-groups/options/missing", "", nil, 404)
	call("getTypeSettings", map[string]any{"type_id": strings.ToUpper(typeID.String())}, true)
	call("getFieldGroup", map[string]any{"location": "options", "key": "sample", "admin_email": "x"}, true)
	for _, op := range all {
		for _, scope := range []string{"en"} {
			if _, err = s.CreatePersonalKey(ctx, authority, "restricted schema", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities([]string{op}), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
				t.Fatal("scoped schema credential accepted", op)
			}
		}
	}
	_, err = identity.CreateUser(ctx, site, "schema-editor", password, access.Editor, "", false)
	must(err)
	editor, err := identity.SignIn(ctx, site, "schema-editor", password)
	must(err)
	desk("GET", typePath, editor.Token, "", nil, 403)
	desk("GET", "/api/v1/field-groups/options/sample", editor.Token, "", nil, 403)
	for _, allowed := range all {
		single, e := s.CreatePersonalKey(ctx, authority, "single schema", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{allowed}), ExpiresAt: time.Now().Add(time.Hour)})
		must(e)
		_, kd, e := storage.ParsePersonalKeyCredential(single.Credential)
		must(e)
		for _, requested := range all {
			a := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: single.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: requested}
			target := schemaservice.ConfigurationTarget{TypeID: typeID}
			if requested == "getFieldGroup" {
				target = schemaservice.ConfigurationTarget{Location: "options", Key: "sample"}
			}
			// The settings capability covers both configuration reads.
			result, e := schemaservice.ReadConfiguration(ctx, s, a, requested, target)
			must(e)
			_, e = schemaservice.EncodeConfigurationAndFence(ctx, s, result)
			must(e)
		}
	}
	_, kd, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuth := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: "getTypeSettings"}
	prepared, err := schemaservice.ReadConfiguration(ctx, s, keyAuth, "getTypeSettings", schemaservice.ConfigurationTarget{TypeID: typeID})
	must(err)
	oversized := prepared
	oversized.Data = strings.Repeat("x", schemaservice.ResponseLimit+1)
	if _, err = schemaservice.EncodeConfigurationAndFence(ctx, s, oversized); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("unbounded schema response", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = schemaservice.EncodeConfigurationAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released schema", err)
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuth := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuth, err := s.LookupRemoteMCPOperation(ctx, remoteAuth, "getFieldGroup")
	must(err)
	prepared, err = schemaservice.ReadConfiguration(ctx, s, oauthAuth, "getFieldGroup", schemaservice.ConfigurationTarget{Location: "options", Key: "sample"})
	must(err)
	must(s.RevokeAgentConnection(ctx, authority, grant))
	if _, err = schemaservice.EncodeConfigurationAndFence(ctx, s, prepared); err == nil {
		t.Fatal("revoked OAuth released schema")
	}
	prepared, err = schemaservice.ReadConfiguration(ctx, s, storage.OperationAuthority(authority), "getTypeSettings", schemaservice.ConfigurationTarget{TypeID: typeID})
	must(err)
	// The last administrator cannot be demoted.
	_, err = identity.CreateUser(ctx, site, "second-admin", uuid.NewString(), access.Admin, "", false)
	must(err)
	must(identity.ChangeGrant(ctx, site, "target-protocol", access.Editor, ""))
	if _, err = schemaservice.EncodeConfigurationAndFence(ctx, s, prepared); err == nil {
		t.Fatal("demoted operator released schema")
	}
}
