package remotemcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
)

func TestCallbackCookieIsolation(t *testing.T) {
	for _, tc := range []struct {
		desk, callback string
		allowed        bool
	}{
		{"http://localhost:8080", "http://LOCALHOST:9123/cb", false},
		{"https://localhost:8443", "http://localhost.:9123/cb", false},
		{"http://127.0.0.1:8080", "http://127.0.0.1:9001/cb", false},
		{"http://[::1]:8080", "http://[0:0:0:0:0:0:0:1]:5000/cb", false},
		{"http://localhost:8080", "http://127.0.0.1:9123/cb", true},
		{"https://desk.example", "http://localhost:9123/cb", true},
		{"https://desk.example", "https://client.example/cb", true},
	} {
		if (&Server{Origin: tc.desk}).AllowsCallback(tc.callback) != tc.allowed {
			t.Errorf("callback policy mismatch for %s and %s", tc.desk, tc.callback)
		}
	}
}

// A refused authorization request says what was wrong without repeating it.
func TestAuthorizationRefusalSaysWhy(t *testing.T) {
	const metadataClient = "https://agent.example/client.json"
	var lookup error
	scopes := append([]string{"article:text", "article:seo", "article:media", "article:full-read", "article:save", "article:history"}, storage.AgentScopeNames()...)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: scopes,
		Clients: []oauthserver.Client{{ID: "client", Name: "Client", RedirectURIs: []string{"https://client.example/cb"}}},
		ResolveClient: func(context.Context, string) (oauthserver.Client, error) {
			return oauthserver.Client{ID: metadataClient, Name: "Agent", RedirectURIs: []string{"https://client.example/cb"}}, lookup
		}})
	if err != nil {
		t.Fatal(err)
	}
	challenge, err := oauthserver.PKCEChallenge(strings.Repeat("a", 43))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, client, redirect, scope, want string
		lookup                              error
		status                              int
	}{
		{"mixed kinds", "client", "https://client.example/cb", "article:seo content", "cannot be requested with agent scopes", nil, 400},
		{"article scope for a metadata client", metadataClient, "https://client.example/cb", "article:seo", "only for clients registered", nil, 400},
		{"save without full read", "client", "https://client.example/cb", "article:save", "need article:full-read", nil, 400},
		{"unknown scope", "client", "https://client.example/cb", "content offline_access", "scope must list, once each", nil, 400},
		{"repeated scope", "client", "https://client.example/cb", "content content", "scope must list, once each", nil, 400},
		{"wrong redirect", "client", "https://evil.example/cb", "content", "check client_id, redirect_uri", nil, 400},
		{"lookup failure", metadataClient, "https://client.example/cb", "content", "temporarily unavailable", errors.New("database is down"), 503},
	} {
		// A fresh server, so the one-request-per-second admission never applies.
		server, err := New(&storage.Store{}, uuid.New(), protocol, 1, "https://desk.example", uuid.New())
		if err != nil {
			t.Fatal(err)
		}
		lookup = tc.lookup
		query := url.Values{"response_type": {"code"}, "client_id": {tc.client}, "redirect_uri": {tc.redirect}, "resource": {"https://desk.example/mcp"},
			"scope": {tc.scope}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
		w := httptest.NewRecorder()
		server.AuthorizationHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://desk.example/oauth/authorize?"+query.Encode(), nil))
		body := w.Body.String()
		if w.Code != tc.status || !strings.Contains(body, tc.want) {
			t.Errorf("%s: HTTP %d %q", tc.name, w.Code, body)
		}
		if strings.Contains(body, "offline_access") || strings.Contains(body, "evil.example") {
			t.Errorf("%s: refusal repeats the request: %q", tc.name, body)
		}
		if len(w.Result().Cookies()) != 0 {
			t.Errorf("%s: refused request started a flow", tc.name)
		}
	}
}
