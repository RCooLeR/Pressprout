package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const agentSiteOrigin = "https://desk.example"

// agentSite is a site with the desk API and remote MCP. Its accounts connect
// agents the way people do: they sign in and approve the scopes they are offered.
type agentSite struct {
	t         *testing.T
	ctx       context.Context
	store     *storage.Store
	installed storage.InstalledSite
	identity  *access.Service
	remote    *remotemcp.Server
	config    storage.RemoteMCPConfig
	desk      func(method, path, token, tag string, body any, status int) *httptest.ResponseRecorder
}

func newAgentSite(t *testing.T) *agentSite {
	t.Helper()
	engine, dsn := editorialTestDatabase(t)
	site := &agentSite{t: t, ctx: t.Context()}
	site.must(storage.Migrate(site.ctx, engine, dsn))
	var err error
	site.store, err = storage.Open(site.ctx, engine, dsn)
	site.must(err)
	t.Cleanup(func() { _ = site.store.Close() })
	site.installed, err = site.store.InstallSite(site.ctx, "agent-site-owner", "fixture-verifier", builtinmodules.Defaults().With(builtinmodules.APIKeys, true).With(builtinmodules.Agents, true))
	site.must(err)
	site.identity = access.New(site.store)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: agentSiteOrigin + "/oauth", Resource: agentSiteOrigin + "/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Test client", RedirectURIs: []string{"https://client.example/cb"}}}})
	site.must(err)
	site.config, err = site.store.ConfigureRemoteMCP(site.ctx, site.installed.SiteID, 0, true, protocol.Fingerprint())
	site.must(err)
	site.remote, err = remotemcp.New(site.store, site.installed.SiteID, protocol, site.config.Generation, agentSiteOrigin, site.installed.HostID)
	site.must(err)
	origin, err := url.Parse(agentSiteOrigin)
	site.must(err)
	site.remote.PublicOrigin = origin
	api, err := New(Config{SiteID: site.installed.SiteID, HostID: site.installed.HostID, Store: site.store, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: site.remote})
	site.must(err)
	site.desk = editorialAIRequest(t, &api, origin)
	return site
}

func (s *agentSite) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

// account is a signed-in person of the site.
type agentAccount struct {
	*agentSite
	id        uuid.UUID
	token     string
	authority storage.EditorialAuthority
}

const agentSitePassword = "agent-site-password-1"

func (s *agentSite) signIn(name string, id uuid.UUID) agentAccount {
	s.t.Helper()
	session, err := s.identity.SignIn(s.ctx, s.installed.SiteID, name, agentSitePassword)
	s.must(err)
	digest, err := sessionDigest(session.Token)
	s.must(err)
	epoch, err := s.store.RuntimeEpoch(s.ctx)
	s.must(err)
	return agentAccount{s, id, session.Token, storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: s.installed.SiteID, ActorID: id, SessionDigest: digest, ExpectedEpoch: epoch}}
}

func (s *agentSite) administrator(name string) agentAccount {
	s.t.Helper()
	id, err := s.identity.CreateUser(s.ctx, s.installed.SiteID, name, agentSitePassword, access.Admin, "", false)
	s.must(err)
	return s.signIn(name, id)
}

// role defines a custom role of the site.
func (s *agentSite) role(name string, capabilities ...string) {
	s.t.Helper()
	_, err := s.store.SetSiteRole(s.ctx, s.installed.SiteID, "custom:"+name, name, capabilities, 0)
	s.must(err)
}

// person creates and signs in an account with exactly these grants.
func (s *agentSite) person(name string, grants ...storage.Grant) agentAccount {
	s.t.Helper()
	verifier, err := access.NewPasswordVerifier(agentSitePassword)
	s.must(err)
	id, err := s.store.CreateSiteUserWithGrants(s.ctx, s.installed.SiteID, name, verifier, grants, false)
	s.must(err)
	return s.signIn(name, id)
}

// garden adds a garden under its key as the address.
func (s *agentSite) garden(owner agentAccount, key string) uuid.UUID {
	s.t.Helper()
	created, err := s.store.CreateGarden(s.ctx, storage.CreateGardenInput{SiteID: s.installed.SiteID, ActorID: owner.id, Key: key, Name: key, Address: key, AllTypes: true})
	s.must(err)
	return created.GardenID
}

// page creates a draft of the built-in Page type.
func (s *agentSite) page(owner, garden uuid.UUID, locale, slug string) storage.Snapshot {
	s.t.Helper()
	draft, err := s.store.CreateDraft(s.ctx, storage.CreateDraftInput{SiteID: s.installed.SiteID, GardenID: garden, TypeID: s.installed.PageTypeID,
		OwnerID: owner, EditorID: owner, Locale: locale, Title: slug, Slug: slug, Body: []byte(`[]`)})
	s.must(err)
	return draft
}

// agent is a connection that a person approved.
type testAgent struct {
	agentAccount
	bearer string
	// query selects a tool profile for its calls, as in "?profile=start".
	query string
}

func (a agentAccount) connect(scopes ...string) testAgent {
	a.t.Helper()
	site := a.installed.SiteID
	browser, verifier := sha256.Sum256([]byte(uuid.NewString())), strings.Repeat("A", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	a.must(err)
	const callback = "https://client.example/cb"
	pending, err := a.store.CreateRemoteMCPPending(a.ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: a.config.Generation, Configuration: a.config.Fingerprint,
		BrowserDigest: browser, ClientID: "client", RedirectURI: callback, Resource: agentSiteOrigin + "/mcp", Challenge: challenge, RequestedScopes: strings.Join(storage.AgentScopeNames(), " ")})
	a.must(err)
	code, digest, err := oauthserver.NewSecret(nil)
	a.must(err)
	_, err = approveAgentScopes(a.ctx, a.store, a.authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: a.id, SessionDigest: a.authority.SessionDigest, BrowserDigest: browser,
		Generation: a.config.Generation, Configuration: a.config.Fingerprint, CodeDigest: digest}, scopes)
	a.must(err)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"}, "redirect_uri": {callback}, "resource": {agentSiteOrigin + "/mcp"}, "code_verifier": {verifier}}
	request := httptest.NewRequest(http.MethodPost, agentSiteOrigin+"/oauth/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reply := httptest.NewRecorder()
	a.remote.TokenHandler().ServeHTTP(reply, request)
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if reply.Code != http.StatusOK || json.Unmarshal(reply.Body.Bytes(), &token) != nil {
		a.t.Fatalf("token exchange: HTTP %d %s", reply.Code, reply.Body)
	}
	return testAgent{agentAccount: a, bearer: token.AccessToken}
}

func (a testAgent) send(method string, params map[string]any, query string) json.RawMessage {
	a.t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	a.must(err)
	request := httptest.NewRequest(http.MethodPost, agentSiteOrigin+"/mcp"+query, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+a.bearer)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("MCP-Protocol-Version", "2025-11-25")
	reply := httptest.NewRecorder()
	a.remote.Handler().ServeHTTP(reply, request)
	var out struct{ Result, Error json.RawMessage }
	if reply.Code == http.StatusOK && json.Unmarshal(reply.Body.Bytes(), &out) == nil && strings.Contains(string(out.Error), "unknown tool") {
		// A tool that the connection does not have is a refusal too.
		return json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"unknown tool"}]}`)
	}
	if reply.Code != http.StatusOK || len(out.Error) != 0 || len(out.Result) == 0 {
		a.t.Fatalf("%s: HTTP %d %s", method, reply.Code, reply.Body)
	}
	return out.Result
}

func (a testAgent) tools(query string) map[string]bool {
	a.t.Helper()
	var list struct{ Tools []struct{ Name string } }
	a.must(json.Unmarshal(a.send("tools/list", map[string]any{}, query), &list))
	names := make(map[string]bool, len(list.Tools))
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}
	return names
}

// try calls a tool and reports whether it refused.
func (a testAgent) try(name string, arguments map[string]any) (text string, refused bool) {
	a.t.Helper()
	var result struct {
		IsError bool
		Content []struct{ Text string }
	}
	a.must(json.Unmarshal(a.send("tools/call", map[string]any{"name": name, "arguments": arguments}, a.query), &result))
	if len(result.Content) == 0 {
		return "", result.IsError
	}
	return result.Content[0].Text, result.IsError
}

// call expects an answer and decodes it.
func (a testAgent) call(name string, arguments map[string]any, into any) string {
	a.t.Helper()
	text, refused := a.try(name, arguments)
	if refused {
		a.t.Fatalf("%s refused: %s", name, text)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(text), into); err != nil {
			a.t.Fatalf("%s: %v: %s", name, err, text)
		}
	}
	return text
}

// refused expects a refusal that contains reason.
func (a testAgent) refused(name string, arguments map[string]any, reason string) {
	a.t.Helper()
	if text, refused := a.try(name, arguments); !refused || !strings.Contains(text, reason) {
		a.t.Fatalf("%s: refused %v: %s; want a refusal with %q", name, refused, text, reason)
	}
}
