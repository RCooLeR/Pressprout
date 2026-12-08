package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/federation"
)

// Provider signature and claim verification have their own signed-token
// fixtures. This adapter counts exchanges at the browser/session boundary.
type deskTestProvider struct{ exchanges atomic.Int32 }

func (*deskTestProvider) Issuer() string { return "https://accounts.example" }
func (p *deskTestProvider) AuthorizationURL(_ context.Context, attempt federation.Attempt) (string, error) {
	return p.Issuer() + "/authorize?state=" + url.QueryEscape(attempt.State), nil
}
func (p *deskTestProvider) Exchange(_ context.Context, code string, _ federation.Attempt) (federation.Identity, error) {
	p.exchanges.Add(1)
	return federation.Identity{Issuer: p.Issuer(), Subject: code}, nil
}

func TestFederatedSignInHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	origin := &url.URL{Scheme: "https", Host: "desk.example"}
	provider := new(deskTestProvider)
	config := Config{SiteID: uuid.New(), HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin}
	api, err := New(config)
	must(err)
	request := editorialAIRequest(t, &api, origin)
	const base = "/api/v1/federation"
	request(http.MethodPost, base+"/start", "", "", struct{}{}, 404)
	config.Federation = provider
	api, err = New(config)
	must(err)
	replica, err := New(config)
	must(err)
	auth := access.New(store)
	password := uuid.NewString()
	id, err := auth.CreateUser(ctx, config.SiteID, "local-owner", password, access.Admin, "", true)
	must(err)
	must(store.LinkFederatedIdentity(ctx, config.SiteID, id, provider.Issuer(), "shared-owner"))
	old, err := auth.SignIn(ctx, config.SiteID, "local-owner", password)
	must(err)
	start := func(previous string) (string, *http.Cookie) {
		t.Helper()
		res := request(http.MethodPost, base+"/start", previous, "", struct{}{}, 200)
		var result struct {
			URL string `json:"authorization_url"`
		}
		must(json.Unmarshal(res.Body.Bytes(), &result))
		u, err := url.Parse(result.URL)
		must(err)
		cookies := res.Result().Cookies()
		if u.Host != "accounts.example" || u.Query().Get("state") == "" || len(cookies) != 1 ||
			!cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].MaxAge <= 0 {
			t.Fatal("sign-in did not bind the provider redirect to this browser")
		}
		return u.Query().Get("state"), cookies[0]
	}
	callback := func(api *API, state, code string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		params := url.Values{"state": {state}, "code": {code}}
		req := httptest.NewRequest(http.MethodGet, origin.String()+FederationCallbackPath+"?"+params.Encode(), nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		return res
	}
	denied := func(res *httptest.ResponseRecorder) {
		t.Helper()
		if res.Code != 303 || res.Header().Get("Location") != "/admin/?signin=failed" || res.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("failed provider callback did not return to the fixed desk address")
		}
	}
	state, cookie := start(old.Token)
	denied(callback(replica, state, "shared-owner", nil))
	denied(callback(replica, state+"x", "shared-owner", cookie))
	if provider.exchanges.Load() != 0 {
		t.Fatal("a callback without the correct browser binding contacted the issuer")
	}
	// Only one replica can consume the saved attempt. The returning browser
	// sends the Lax attempt cookie, and may omit its original Strict session.
	outcomes := make(chan *httptest.ResponseRecorder, 2)
	for _, handler := range []*API{api, replica} {
		go func() { outcomes <- callback(handler, state, "shared-owner", cookie) }()
	}
	var newToken string
	for range 2 {
		res := <-outcomes
		if res.Header().Get("Location") == "/admin/?signin=failed" {
			denied(res)
			continue
		}
		if res.Code != 303 || res.Header().Get("Location") != "/admin/" || newToken != "" {
			t.Fatal("callback was accepted twice or redirected outside the desk")
		}
		for _, c := range res.Result().Cookies() {
			if c.Name == api.cookie && c.HttpOnly && c.Secure && c.SameSite == http.SameSiteStrictMode {
				newToken = c.Value
			}
		}
	}
	if provider.exchanges.Load() != 1 || newToken == "" {
		t.Fatal("the browser attempt did not result in exactly one fresh local session")
	}
	request(http.MethodGet, "/api/v1/session", old.Token, "", nil, 401)
	if got := request(http.MethodGet, "/api/v1/session", newToken, "", nil, 200); !strings.Contains(got.Body.String(), id.String()) {
		t.Fatal("shared identity did not resolve to its linked local account")
	}
	state, cookie = start("")
	denied(callback(replica, state, "unlinked-subject", cookie))
	must(store.UnlinkFederatedIdentity(ctx, config.SiteID, id, provider.Issuer(), "shared-owner"))
	request(http.MethodGet, "/api/v1/session", newToken, "", nil, 401)
}
