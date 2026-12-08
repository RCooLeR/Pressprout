package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A client that asks for exactly what discovery names must be able to connect,
// whichever shared-article scopes the site also accepts.
func TestRemoteMCPAdvertisedScopesContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile := filepath.Join(dir, "db")
	passwordFile := filepath.Join(dir, "password")
	password := uuid.NewString()
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte(password), 0600))
	var out bytes.Buffer
	must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "site", "init", "--username", "mcp-owner", "--password-file", passwordFile, "--modules", "api-keys,agents,consent"}, &out))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	identity, err := store.InstalledSite(ctx)
	must(err)
	registry, err := modules.Compile()
	must(err)
	must(store.UseModuleRegistry(registry))
	configFile := filepath.Join(dir, "oauth.json")
	verifier := strings.Repeat("a", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)

	generation := int64(0)
	for _, site := range []struct{ name, options, article string }{
		{"without shared-article operations", "", "article:text article:seo article:media"},
		{"with shared-article operations", `"shared_article_operations":true,"shared_article_history":true,`, "article:full-read article:save article:history"},
	} {
		must(os.WriteFile(configFile, []byte(`{"issuer":"https://desk.example/oauth","resource":"https://desk.example/mcp",`+site.options+
			`"clients":[{"id":"agent","name":"Agent","redirect_uris":["https://agent.example/cb"]}]}`), 0600))
		protocol, err := loadRemoteMCPFile(configFile, false, nil)
		must(err)
		state, err := store.ConfigureRemoteMCP(ctx, identity.SiteID, generation, true, protocol.Fingerprint())
		must(err)
		generation = state.Generation
		cfg := siteConfig{public: "https://public.example", admin: "https://desk.example", themesDir: filepath.Join(dir, "themes"), remoteMCPFile: configFile}
		handler, err := newSiteHandler(ctx, identity.SiteID, identity.HostID, store, registry, cfg)
		must(err)
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		call := func(method, path, contentType string, body []byte, cookies ...*http.Cookie) (*http.Response, []byte) {
			t.Helper()
			req, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(body))
			must(err)
			req.Host = "desk.example"
			if contentType != "" {
				req.Header.Set("Origin", cfg.admin)
				req.Header.Set("Content-Type", contentType)
			}
			for _, c := range cookies {
				req.AddCookie(c)
			}
			res, err := server.Client().Do(req)
			must(err)
			defer res.Body.Close()
			data, err := io.ReadAll(res.Body)
			must(err)
			return res, data
		}
		authorize := func(scope string) (*http.Response, []byte) {
			t.Helper()
			query := url.Values{"response_type": {"code"}, "client_id": {"agent"}, "redirect_uri": {"https://agent.example/cb"}, "resource": {"https://desk.example/mcp"},
				"scope": {scope}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
			res, body := call("GET", "/oauth/authorize?"+query.Encode(), "", nil)
			// The endpoint admits one request a second.
			time.Sleep(1100 * time.Millisecond)
			return res, body
		}

		res, body := call("GET", "/.well-known/oauth-protected-resource/mcp", "", nil)
		var metadata struct {
			Scopes []string `json:"scopes_supported"`
		}
		must(json.Unmarshal(body, &metadata))
		if res.StatusCode != 200 || !slices.Equal(metadata.Scopes, storage.AgentScopeNames()) {
			t.Fatalf("%s: metadata HTTP %d scopes %v", site.name, res.StatusCode, metadata.Scopes)
		}
		advertised := strings.Join(metadata.Scopes, " ")
		res, _ = call("POST", "/mcp", "application/json", []byte(`{}`))
		if res.StatusCode != 401 || !strings.Contains(res.Header.Get("WWW-Authenticate"), `scope="`+advertised+`"`) {
			t.Fatalf("%s: challenge HTTP %d %q", site.name, res.StatusCode, res.Header.Get("WWW-Authenticate"))
		}

		login, err := json.Marshal(map[string]string{"username": "mcp-owner", "password": password})
		must(err)
		res, _ = call("POST", "/api/v1/session", "application/json", login)
		if res.StatusCode != 200 || len(res.Cookies()) == 0 {
			t.Fatalf("%s: login HTTP %d", site.name, res.StatusCode)
		}
		session := res.Cookies()[0]

		res, body = authorize(advertised)
		if res.StatusCode != 200 || len(res.Cookies()) == 0 {
			t.Fatalf("%s: advertised scopes refused: HTTP %d %s", site.name, res.StatusCode, body)
		}
		flow := res.Cookies()[0]
		res, body = call("GET", "/api/v1/remote-mcp/pending", "", nil, session, flow)
		var pending struct {
			ID            uuid.UUID `json:"pending_id"`
			ReviewContext string    `json:"review_context"`
			Kind          string    `json:"kind"`
			Requested     []string  `json:"requested_scopes"`
		}
		must(json.Unmarshal(body, &pending))
		if res.StatusCode != 200 || pending.Kind != "agent" || !slices.Equal(pending.Requested, metadata.Scopes) {
			t.Fatalf("%s: consent HTTP %d kind %q scopes %v", site.name, res.StatusCode, pending.Kind, pending.Requested)
		}
		approval, err := json.Marshal(map[string]any{"pending_id": pending.ID, "review_context": pending.ReviewContext, "scopes": metadata.Scopes})
		must(err)
		res, body = call("POST", "/api/v1/remote-mcp/pending/approve", "application/json", approval, session, flow)
		var approved struct{ Redirect string }
		must(json.Unmarshal(body, &approved))
		callback, err := url.Parse(approved.Redirect)
		must(err)
		if res.StatusCode != 200 || callback.Query().Get("code") == "" {
			t.Fatalf("%s: approval HTTP %d", site.name, res.StatusCode)
		}
		exchange := url.Values{"grant_type": {"authorization_code"}, "client_id": {"agent"}, "redirect_uri": {"https://agent.example/cb"}, "resource": {"https://desk.example/mcp"},
			"code": {callback.Query().Get("code")}, "code_verifier": {verifier}}
		res, body = call("POST", "/oauth/token", "application/x-www-form-urlencoded", []byte(exchange.Encode()))
		var issued struct {
			AccessToken string `json:"access_token"`
		}
		must(json.Unmarshal(body, &issued))
		if res.StatusCode != 200 || issued.AccessToken == "" {
			t.Fatalf("%s: token HTTP %d", site.name, res.StatusCode)
		}
		// Claude Code listens for tool list changes where a server offers them.
		client := mcp.NewClient(&mcp.Implementation{Name: "discovery-test", Version: "1"}, &mcp.ClientOptions{ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {}})
		connected, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", DisableStandaloneSSE: true, MaxRetries: -1,
			HTTPClient: &http.Client{Transport: remoteMCPRoundTripper{base: server.Client().Transport, token: issued.AccessToken}}}, nil)
		must(err)
		if offered := connected.InitializeResult().Capabilities.Tools; offered == nil || offered.ListChanged {
			t.Fatalf("%s: tools capability %+v", site.name, offered)
		}
		tools, err := connected.ListTools(ctx, nil)
		must(err)
		if !slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "get_article" }) ||
			!slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "setConsentSettings" }) {
			t.Fatalf("%s: connected agent lists no article or consent tools", site.name)
		}
		// Claude clients drop a tool whose input schema a strict reader rejects.
		for _, tool := range tools.Tools {
			if problems := strictToolSchemaProblems(tool.InputSchema, tool.Name); len(problems) > 0 {
				t.Errorf("%s: %v", site.name, problems)
			}
		}
		// Claude Code sends several requests at once; none may be refused as busy.
		var requests sync.WaitGroup
		for i := range 12 {
			requests.Go(func() {
				var err error
				if i%2 == 0 {
					_, err = connected.ListTools(ctx, nil)
				} else {
					var result *mcp.CallToolResult
					result, err = connected.CallTool(ctx, &mcp.CallToolParams{Name: "listArticles", Arguments: map[string]any{}})
					if err == nil && result.IsError {
						err = errors.New("tool error")
					}
				}
				if err != nil {
					t.Errorf("%s: concurrent request %d: %v", site.name, i, err)
				}
			})
		}
		requests.Wait()
		must(connected.Close())

		// The shared-article scopes stay accepted by name, and only on their own.
		res, body = authorize(site.article)
		if res.StatusCode != 200 {
			t.Fatalf("%s: shared-article scopes refused: HTTP %d %s", site.name, res.StatusCode, body)
		}
		res, body = authorize(site.article + " " + advertised)
		if res.StatusCode != 400 || !strings.Contains(string(body), "cannot be requested with agent scopes") {
			t.Fatalf("%s: mixed request HTTP %d %s", site.name, res.StatusCode, body)
		}
	}
}

// strictToolSchemaProblems lists what a strict JSON Schema reader, such as the
// Anthropic API behind Claude clients, rejects: required that is not an array of
// strings, or properties that are not an object.
func strictToolSchemaProblems(schema any, path string) []string {
	raw, err := json.Marshal(schema)
	if err != nil {
		return []string{path + ": " + err.Error()}
	}
	var node any
	if err := json.Unmarshal(raw, &node); err != nil {
		return []string{path + ": " + err.Error()}
	}
	var walk func(any, string) []string
	walk = func(value any, at string) []string {
		var problems []string
		switch node := value.(type) {
		case map[string]any:
			if required, ok := node["required"]; ok {
				list, isList := required.([]any)
				if !isList {
					problems = append(problems, at+"/required is not an array")
				}
				for _, name := range list {
					if _, isText := name.(string); !isText {
						problems = append(problems, at+"/required holds a non-string")
					}
				}
			}
			if properties, ok := node["properties"]; ok {
				if _, isObject := properties.(map[string]any); !isObject {
					problems = append(problems, at+"/properties is not an object")
				}
			}
			for key, child := range node {
				problems = append(problems, walk(child, at+"/"+key)...)
			}
		case []any:
			for i, child := range node {
				problems = append(problems, walk(child, at+"/"+strconv.Itoa(i))...)
			}
		}
		return problems
	}
	return walk(node, path)
}
