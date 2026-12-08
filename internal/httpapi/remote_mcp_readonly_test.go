package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestRemoteMCPReadOnlyConsentHTTPContract(t *testing.T) {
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
	admin, err := identity.CreateUser(ctx, site, "mcp-consent-admin", password, access.Admin, "", true)
	must(err)
	_, err = identity.CreateUser(ctx, site, "mcp-consent-reader", password, access.Publisher, "", false)
	must(err)
	session, err := identity.SignIn(ctx, site, "mcp-consent-reader", password)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "consent", Key: "article", Label: "Consent article"}))
	article, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Read-only consent article", Body: []byte("[]")})
	must(err)
	origin, _ := url.Parse("https://desk.example")
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: origin.String() + "/oauth", Resource: origin.String() + "/mcp", Clients: []oauthserver.Client{{ID: "consent-client", Name: "Consent client", RedirectURIs: []string{"https://client.example/callback"}}}, Scopes: []string{"article:text", "article:seo", "article:media", "article:full-read", "article:save"}})
	must(err)
	configuration, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, configuration.Generation, origin.String())
	must(err)
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote})
	must(err)
	verifier, _, err := oauthserver.NewSecret(nil)
	must(err)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	query := url.Values{"response_type": {"code"}, "client_id": {"consent-client"}, "redirect_uri": {"https://client.example/callback"}, "resource": {origin.String() + "/mcp"}, "scope": {"article:text article:seo article:media article:full-read article:save"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	authorize := httptest.NewRecorder()
	remote.AuthorizationHandler().ServeHTTP(authorize, httptest.NewRequest(http.MethodGet, origin.String()+"/oauth/authorize?"+query.Encode(), nil))
	if authorize.Code != 200 {
		t.Fatal("native authorization request refused", authorize.Code)
	}
	var flow *http.Cookie
	for _, cookie := range authorize.Result().Cookies() {
		if cookie.Name == remotemcp.FlowCookieName(true) {
			flow = cookie
		}
	}
	if flow == nil {
		t.Fatal("missing browser-bound consent flow")
	}
	request := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, err = json.Marshal(body)
			must(err)
		}
		req := httptest.NewRequest(method, origin.String()+path, strings.NewReader(string(raw)))
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
		req.AddCookie(flow)
		if body != nil {
			req.Header.Set("Origin", origin.String())
			req.Header.Set("Content-Type", "application/json")
		}
		out := httptest.NewRecorder()
		api.ServeHTTP(out, req)
		// Response bodies can contain a one-time authorization code: never log them.
		if out.Code != want {
			t.Fatalf("consent %s status=%d want=%d", method, out.Code, want)
		}
		return out
	}
	pending := request("GET", "/api/v1/remote-mcp/pending", nil, 200)
	var review struct {
		PendingID                            uuid.UUID
		ReviewContext                        string
		CanFullRead, CanSave, CanShareLegacy bool
	}
	var payload map[string]json.RawMessage
	must(json.Unmarshal(pending.Body.Bytes(), &payload))
	must(json.Unmarshal(payload["pending_id"], &review.PendingID))
	must(json.Unmarshal(payload["review_context"], &review.ReviewContext))
	must(json.Unmarshal(payload["can_full_read"], &review.CanFullRead))
	must(json.Unmarshal(payload["can_save"], &review.CanSave))
	must(json.Unmarshal(payload["can_share_legacy"], &review.CanShareLegacy))
	if !review.CanFullRead || review.CanSave || review.CanShareLegacy {
		t.Fatal("read-only owner eligibility incorrect")
	}
	listed := request("GET", "/api/v1/content?page=1&per_page=50", nil, 200)
	if !strings.Contains(listed.Body.String(), article.ContentID.String()) {
		t.Fatal("read-only owner cannot reach selected article list")
	}
	body := map[string]any{"pending_id": review.PendingID, "review_context": review.ReviewContext, "content_id": article.ContentID, "version": article.Version, "revision": article.Revision, "text": false, "seo": false, "media": false, "full_read": true, "save": true}
	request("POST", "/api/v1/remote-mcp/pending/approve", body, 404)
	body["save"] = false
	body["text"] = true
	request("POST", "/api/v1/remote-mcp/pending/approve", body, 404)
	body["text"] = false
	approved := request("POST", "/api/v1/remote-mcp/pending/approve", body, 200)
	var redirect struct{ Redirect string }
	must(json.Unmarshal(approved.Body.Bytes(), &redirect))
	callback, err := url.Parse(redirect.Redirect)
	must(err)
	tokenBody := url.Values{"grant_type": {"authorization_code"}, "code": {callback.Query().Get("code")}, "client_id": {"consent-client"}, "redirect_uri": {"https://client.example/callback"}, "resource": {origin.String() + "/mcp"}, "code_verifier": {verifier}}
	tokenReq := httptest.NewRequest(http.MethodPost, origin.String()+"/oauth/token", strings.NewReader(tokenBody.Encode()))
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenResponse := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(tokenResponse, tokenReq)
	if tokenResponse.Code != 200 {
		t.Fatal("read-only code exchange refused", tokenResponse.Code)
	}
	var token map[string]json.RawMessage
	must(json.Unmarshal(tokenResponse.Body.Bytes(), &token))
	var accessToken string
	must(json.Unmarshal(token["access_token"], &accessToken))
	digest, err := oauthserver.DigestSecret(accessToken)
	must(err)
	permissions, err := store.RemoteMCPPermissions(ctx, storage.RemoteMCPAuthority{SiteID: site, TokenDigest: digest, Configuration: protocol.Fingerprint(), Generation: configuration.Generation, Resource: origin.String() + "/mcp"})
	must(err)
	if !permissions.ShareFullRead || permissions.ShareSave || permissions.ShareText || permissions.ShareSEO || permissions.ShareMedia {
		t.Fatal("read-only approval broadened privilege")
	}
}
