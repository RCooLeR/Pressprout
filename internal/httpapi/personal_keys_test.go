package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/machineops"
	"pressprout/internal/storage"
)

func TestPersonalKeyAdapterAllowlist(t *testing.T) {
	for _, route := range machineops.AnalyticsRoutes() {
		for _, method := range []string{route.Method, "HEAD"} {
			want := route.ID
			if method == "HEAD" && route.Method != "GET" {
				want = ""
			}
			if got := personalKeyOperation(method, route.Pattern); got != want {
				t.Fatal("analytics exact method binding changed")
			}
		}
		if personalKeyOperation("POST", route.Pattern) != "" || personalKeyOperation(route.Method, route.Pattern+"/other") != "" {
			t.Fatal("analytics adapter accepted an unreviewed route")
		}
	}

	for _, tc := range []struct{ method, pattern, want string }{
		{"GET", "GET /api/v1/content/{id}", storage.PersonalKeyArticle},
		{"HEAD", "GET /api/v1/content/{id}", storage.PersonalKeyArticle},
		{"PUT", "PUT /api/v1/content/{id}", storage.PersonalKeySave},
		{"GET", "GET /api/v1/content/{id}/revisions", storage.PersonalKeyHistory},
		{"HEAD", "GET /api/v1/content/{id}/revisions/{revision}", storage.PersonalKeyHistory},
		{"POST", "POST /api/v1/content/{id}/revisions/{revision}/restore", "restoreRevision"},
		{"POST", "POST /api/v1/content/{id}/publish", ""},
		{"GET", "GET /api/v1/content", "listArticles"},
		{"GET", "GET /api/v1/content/filters", "listArticleFilters"},
		{"GET", "GET /api/v1/session/integration-keys", ""},
	} {
		if got := personalKeyOperation(tc.method, tc.pattern); got != tc.want {
			t.Fatal("adapter allowlist changed", tc.method, tc.pattern)
		}
	}
	for _, tc := range []struct {
		origin  string
		allowed bool
	}{
		{"https://desk.example", true}, {"http://localhost:3000", true}, {"http://127.0.0.1:3000", true}, {"http://[::1]:3000", true},
		{"http://desk.example", false}, {"http://localhost.example", false}, {"http://127.0.0.1.example", false},
	} {
		origin, err := url.Parse(tc.origin)
		if err != nil {
			t.Fatal(err)
		}
		api := API{origin: origin}
		if api.personalKeyTransport() != tc.allowed {
			t.Fatal("configured transport mismatch", tc.origin)
		}
	}
}

func TestPersonalKeyHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	admin, err := identity.CreateUser(ctx, site, "keys-http-admin", password, access.Admin, "", uuid.Nil, true)
	must(err)
	session, err := identity.SignIn(ctx, site, "keys-http-admin", password)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "keys", Key: "article", Label: "Article"}))
	snap, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Private article", Body: []byte("[]")})
	must(err)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := func(method, path, cookie, key, tag string, body any, originHeader bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		var encoded []byte
		if body != nil {
			encoded, err = json.Marshal(body)
			must(err)
		}
		req := httptest.NewRequest(method, origin.String()+path, bytes.NewReader(encoded))
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: cookie})
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		if tag != "" {
			req.Header.Set("If-Match", tag)
		}
		if originHeader {
			req.Header.Set("Origin", origin.String())
		}
		out := httptest.NewRecorder()
		api.ServeHTTP(out, req)
		// Never include response bodies/credentials in a failed test report.
		if out.Code != want {
			t.Fatalf("%s %s status=%d want=%d", method, path, out.Code, want)
		}
		return out
	}
	lifecycle := "/api/v1/session/integration-keys"
	policy := storage.PersonalKeyPolicy{Operations: []string{storage.PersonalKeyArticle, storage.PersonalKeySave}, Scope: storage.PersonalKeyScope{Locale: "en", TypeID: &typ, ContentID: &snap.ContentID}, ExpiresAt: time.Now().UTC().Add(time.Hour)}
	create := map[string]any{"name": "HTTP fixture", "operations": policy.Operations, "scope": policy.Scope, "expires_at": policy.ExpiresAt}
	// The initial fixture is an ordinary cookie/Origin lifecycle request.
	created := request("POST", lifecycle, session.Token, "", "", create, true, 201)
	var issued storage.IssuedPersonalKey
	must(json.Unmarshal(created.Body.Bytes(), &issued))
	if len(issued.Credential) != 85 || issued.Key.Version != 1 || created.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("issuance contract changed")
	}
	path := "/api/v1/content/" + snap.ContentID.String()
	request("GET", path, "", issued.Credential, "", nil, false, 200)
	head := request("HEAD", path, "", issued.Credential, "", nil, false, 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != versionTag(1) {
		t.Fatal("key HEAD missing fenced metadata")
	}
	request("GET", path, "", issued.Credential, "", nil, true, 403)
	request("GET", path, session.Token, issued.Credential, "", nil, false, 400)
	request("GET", lifecycle, "", issued.Credential, "", nil, false, 401)
	request("GET", "/api/v1/content", "", issued.Credential, "", nil, false, 401)
	request("POST", path+"/publish", "", issued.Credential, "", nil, false, 401)
	draft := map[string]any{"title": "Saved by key", "body": json.RawMessage("[]"), "values": []any{}}
	request("PUT", path, "", issued.Credential, "", draft, false, 428)
	request("PUT", path, "", issued.Credential, versionTag(1), draft, false, 200)
	stale := request("PUT", path, "", issued.Credential, versionTag(1), draft, false, 412)
	if stale.Header().Get("ETag") != versionTag(2) {
		t.Fatal("authorized key CAS missing current ETag")
	}
	// Existing keys never gain retained-body access. History is independently
	// selected and its native representation does not carry a current ETag.
	request("GET", path+"/revisions", "", issued.Credential, "", nil, false, 401)
	create["operations"] = []string{storage.PersonalKeyHistory}
	historyIssued := request("POST", lifecycle, session.Token, "", "", create, true, 201)
	var history storage.IssuedPersonalKey
	must(json.Unmarshal(historyIssued.Body.Bytes(), &history))
	request("GET", path, "", history.Credential, "", nil, false, 401)
	request("PUT", path, "", history.Credential, versionTag(2), draft, false, 401)
	request("POST", path+"/revisions/1/restore", "", history.Credential, versionTag(2), nil, false, 401)
	for _, credential := range []string{"", history.Credential} {
		cookie := ""
		if credential == "" {
			cookie = session.Token
		}
		page := request("GET", path+"/revisions?limit=1", cookie, credential, "", nil, false, 200)
		var revisions struct {
			Items []storage.RevisionSummary `json:"items"`
			Next  int64                     `json:"next"`
		}
		must(json.Unmarshal(page.Body.Bytes(), &revisions))
		if len(revisions.Items) != 1 || revisions.Items[0].Revision != 2 || revisions.Next != 2 {
			t.Fatal("history page did not retain native cursor")
		}
		retained := request("GET", path+"/revisions/1", cookie, credential, "", nil, false, 200)
		var detail map[string]json.RawMessage
		must(json.Unmarshal(retained.Body.Bytes(), &detail))
		if string(detail["title"]) != `"Private article"` || detail["article"] != nil || detail["etag"] != nil || retained.Header().Get("ETag") != "" || retained.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("history detail changed native representation")
		}
		for _, suffix := range []string{"/revisions", "/revisions/1"} {
			head := request("HEAD", path+suffix, cookie, credential, "", nil, false, 200)
			if head.Body.Len() != 0 || head.Header().Get("ETag") != "" {
				t.Fatal("history HEAD exposed content or current ETag")
			}
		}
		for _, query := range []string{"limit=0", "limit=101", "limit=1&limit=2", "before=0", "before=01", "before=1&before=2"} {
			request("GET", path+"/revisions?"+query, cookie, credential, "", nil, false, 422)
		}
		for _, selector := range []string{"0", "01", "-1", "999999"} {
			request("GET", path+"/revisions/"+selector, cookie, credential, "", nil, false, 404)
		}
	}
	request("GET", path+"/revisions", "", history.Credential, "", nil, true, 403)
	request("GET", path+"/revisions", session.Token, history.Credential, "", nil, false, 400)
	t.Run("maximum-valid-snapshot", func(t *testing.T) {
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		largeType, largeField := uuid.New(), uuid.New()
		must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: largeType, Namespace: "keys", Key: "large", Label: "Large history", Fields: []storage.FieldDefinition{{ID: largeField, Key: "large", Kind: "text"}}}))
		// Exercise the native body maximum and combined snapshot maximum with
		// six-byte escaped field text; body/title share the field payload budget.
		// The encoded ceiling is a response bound, not a peak-memory guarantee.
		const largeTitle = "Maximum retained snapshot"
		largeBody := []byte(`{"legacy":"` + strings.Repeat("a", storage.MaxJSONBytes-len(`{"legacy":""}`)) + `"}`)
		largeText := strings.Repeat("\x01", storage.MaxSnapshotBytes-len(largeBody)-len(largeTitle))
		large, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: largeType, OwnerID: admin, EditorID: admin, Locale: "en", Title: largeTitle, Body: largeBody, Values: []storage.FieldValue{{ID: uuid.New(), FieldID: largeField, Kind: "text", State: "scalar", Text: &largeText}}})
		must(err)
		if len(largeBody) != storage.MaxJSONBytes || len(largeBody)+len(largeTitle)+len(largeText) != storage.MaxSnapshotBytes {
			t.Fatal("fixture does not reach native body and aggregate maxima")
		}
		largePath := "/api/v1/content/" + large.ContentID.String() + "/revisions/1"
		request("GET", largePath, "", history.Credential, "", nil, false, 404)
		create["scope"] = storage.PersonalKeyScope{Locale: "en", TypeID: &largeType, ContentID: &large.ContentID}
		issued := request("POST", lifecycle, session.Token, "", "", create, true, 201)
		var key storage.IssuedPersonalKey
		must(json.Unmarshal(issued.Body.Bytes(), &key))
		response := request("GET", largePath, "", key.Credential, "", nil, false, 200)
		var result struct {
			Body   json.RawMessage      `json:"body"`
			Values []storage.FieldValue `json:"values"`
		}
		must(json.Unmarshal(response.Body.Bytes(), &result))
		if !bytes.Equal(result.Body, largeBody) || len(result.Values) != 1 || result.Values[0].Text == nil || *result.Values[0].Text != largeText || response.Body.Len() <= 6*len(largeText) || response.Body.Len() > storage.MaxFieldsDocumentBytes+6*storage.MaxJSONBytes+(1<<20) {
			t.Fatal("maximum valid retained snapshot was truncated or rejected")
		}
	})
	rotatedResponse := request("POST", lifecycle+"/"+issued.Key.ID.String()+"/rotate", session.Token, "", versionTag(1), map[string]any{}, true, 200)
	var rotated storage.IssuedPersonalKey
	must(json.Unmarshal(rotatedResponse.Body.Bytes(), &rotated))
	request("GET", path, "", issued.Credential, "", nil, false, 401)
	request("GET", path, "", rotated.Credential, "", nil, false, 200)
	list := request("GET", lifecycle, session.Token, "", "", nil, false, 200)
	if strings.Contains(list.Body.String(), issued.Credential) || strings.Contains(list.Body.String(), rotated.Credential) || strings.Contains(list.Body.String(), "secret_digest") {
		t.Fatal("metadata exposed credential")
	}
	request("POST", lifecycle+"/"+issued.Key.ID.String()+"/rotate", session.Token, "", versionTag(1), map[string]any{}, true, 412)
	request("DELETE", lifecycle+"/"+issued.Key.ID.String(), session.Token, "", versionTag(2), nil, true, 200)
	request("GET", path, "", rotated.Credential, "", nil, false, 401)
	// A committed mutation followed by session loss is outcome-unknown, never a
	// definitive refusal that the Desk could safely resubmit with a new secret.
	digest, err := sessionDigest(session.Token)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: admin, SessionDigest: digest}
	committed, err := store.CreatePersonalKey(ctx, authority, "committed before release", policy)
	must(err)
	must(identity.Revoke(ctx, site, session.Token))
	output := httptest.NewRecorder()
	req := httptest.NewRequest("POST", origin.String()+lifecycle, nil)
	api.writePersonalKeyResult(output, req, committed, committed.Release, 201, committed.Key.Version)
	if output.Code != 503 || output.Header().Get("ETag") != "" || strings.Contains(output.Body.String(), committed.Credential) || !strings.Contains(output.Body.String(), "integration-key-outcome-unknown") {
		t.Fatal("committed mutation misreported as refusal", output.Code)
	}
	// List/read release failures remain ordinary authentication failures.
	output = httptest.NewRecorder()
	api.writePersonalKeyResult(output, httptest.NewRequest("GET", origin.String()+lifecycle, nil), map[string]any{}, committed.Release, 200, 0)
	if output.Code != 401 {
		t.Fatal("read release failure changed", output.Code)
	}
	must(store.VerifyPersonalKeys(ctx))
}

func TestPersonalKeyOpenAPISchemasResolve(t *testing.T) {
	var doc struct {
		Components struct{ Schemas map[string]json.RawMessage }
	}
	if err := json.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"PersonalIntegrationKeyScope", "PersonalIntegrationKeyPolicy", "PersonalIntegrationKeyCreate", "PersonalIntegrationKey", "PersonalIntegrationKeyResult", "IssuedPersonalIntegrationKey", "PersonalIntegrationKeyPage"} {
		if len(doc.Components.Schemas[name]) == 0 {
			t.Fatal("key DTO schema missing from components.schemas", name)
		}
	}
}
