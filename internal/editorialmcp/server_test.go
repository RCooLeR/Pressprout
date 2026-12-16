package editorialmcp

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectionToken() string {
	var key [32]byte
	rand.Read(key[:])
	return base64.RawURLEncoding.EncodeToString(key[:])
}

// Exercise discovery, schema validation and tool results through the same SDK
// session used by stdio clients. Only the upstream CMS is a test double here.
func connectClient(t *testing.T, origin, token string) *mcp.ClientSession {
	t.Helper()
	server, err := NewServer(origin, token, "test")
	if err != nil {
		t.Fatal(err)
	}
	peer, local := mcp.NewInMemoryTransports()
	s, err := server.Connect(t.Context(), local, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "editorial-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), peer, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func TestEditorialMCPTools(t *testing.T) {
	token := connectionToken()
	const prefix = "archive & books"
	const cover = "6535f557-d08a-4012-a209-a681729afa07"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Cookie") != "" || strings.Contains(r.URL.String(), token) {
			t.Error("unexpected credential transport")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/external-editorial/draft":
			io.WriteString(w, `{"content_id":"abc","locale":"uk","version":2,"revision":1,"share_text":false,"share_seo":true,"share_media":true,"seo_description":"","text_truncated":false,"unlisted":"private field"}`)
		case "GET /api/v1/external-editorial/media":
			if r.URL.Query().Get("cursor") == "second" && r.URL.Query().Get("prefix") == prefix {
				io.WriteString(w, `{"items":[]}`)
				return
			}
			if r.URL.Query().Get("prefix") != prefix || len(r.URL.Query()) != 1 {
				t.Error("filename prefix changed")
			}
			io.WriteString(w, `{"next_cursor":"second","items":[{"version_id":"`+cover+`","name":"books.jpg","url":"private field"}]}`)
		case "POST /api/v1/external-editorial/proposal":
			var fields map[string]string
			if err := json.NewDecoder(r.Body).Decode(&fields); err != nil || len(fields) != 1 || fields["featured_image_version_id"] != cover {
				t.Error("unexpected proposal")
			}
			w.WriteHeader(http.StatusAccepted)
			io.WriteString(w, `{"id":"grant","status":"held_for_desk"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	// The alias must reach the loopback server independently of public DNS.
	client := connectClient(t, strings.Replace(upstream.URL, "127.0.0.1", "desk.localhost", 1), token)
	list, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"list_cover_images", "read_draft", "submit_proposal"}) {
		t.Fatalf("unexpected tool inventory %v", names)
	}
	for _, call := range []struct {
		name string
		args map[string]string
		want string
	}{
		{"read_draft", nil, `"seo_description":""`},
		{"list_cover_images", map[string]string{"prefix": prefix}, "next_cursor"},
		{"list_cover_images", map[string]string{"prefix": prefix, "cursor": "second"}, "items"},
		{"submit_proposal", map[string]string{"featured_image_version_id": cover}, "held_for_desk"},
	} {
		t.Run(call.name, func(t *testing.T) {
			args := call.args
			if args == nil {
				args = map[string]string{}
			}
			res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: call.name, Arguments: args})
			if err != nil || res.IsError {
				t.Fatalf("tool failed: %v (%v)", err, res)
			}
			result, err := json.Marshal(res.StructuredContent)
			if err != nil || !strings.Contains(string(result), call.want) || strings.Contains(string(result), "private field") ||
				(call.name == "read_draft" && strings.Contains(string(result), `"title"`)) {
				t.Error("unexpected structured tool result")
			}
		})
	}
}

func TestEditorialMCPDiscoveryFollowsCurrentGrant(t *testing.T) {
	token := connectionToken()
	var scope atomic.Int32
	var checked atomic.Int32
	const discarded = "upstream details"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || strings.Contains(r.URL.String(), token) {
			t.Error("unexpected credential transport")
		}
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/external-editorial/draft" ||
			r.URL.Query().Get("view") != "permissions" || len(r.URL.Query()) != 1 {
			t.Error("expected a permissions-only request")
		}
		checked.Add(1)
		grant := scope.Load()
		if grant < 0 {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, discarded+token)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"share_text": grant&1 != 0, "share_seo": grant&2 != 0, "share_media": grant&4 != 0, "share_artwork": grant&8 != 0,
			"title": discarded, "private": token,
		})
	}))
	defer upstream.Close()
	client := connectClient(t, upstream.URL, token)
	if checked.Load() != 0 {
		t.Fatal("connecting to the MCP server should not fetch the draft")
	}
	for grant := range int32(16) {
		scope.Store(grant)
		list, err := client.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if list.GetCacheScope() != "private" || list.GetTTLMs() != 0 {
			t.Fatalf("grant-dependent tools returned cache hints %+v", list.Cacheable)
		}
		encoded, err := json.Marshal(list)
		if err != nil || strings.Contains(string(encoded), discarded) || strings.Contains(string(encoded), token) {
			t.Fatal("discovery exposed CMS response data")
		}
		var tools []string
		var properties []string
		for _, tool := range list.Tools {
			tools = append(tools, tool.Name)
			if tool.Name != "submit_proposal" {
				continue
			}
			data, err := json.Marshal(tool.InputSchema)
			var schema proposalInputSchema
			if err != nil || json.Unmarshal(data, &schema) != nil || schema.Type != "object" || schema.AdditionalProperties || schema.MinProperties != 1 {
				t.Fatal("unexpected proposal schema")
			}
			for field := range schema.Properties {
				properties = append(properties, field)
			}
			for field, max := range map[string]int{"paragraph": storage.MaxEditorialMCPParagraphBytes, "seo_description": storage.MaxEditorialMCPSEOBytes} {
				if raw, ok := schema.Properties[field].(map[string]any); ok && raw["maxLength"] != float64(max) {
					t.Fatalf("incorrect %s length limit", field)
				}
			}
		}
		wantTools := []string{"read_draft"}
		if grant&4 != 0 {
			wantTools = append(wantTools, "list_cover_images")
		}
		if grant != 0 {
			wantTools = append(wantTools, "submit_proposal")
		}
		var wantProperties []string
		for bit, field := range []string{"paragraph", "seo_description", "featured_image_version_id", "artwork_brief"} {
			if grant&(1<<bit) != 0 {
				wantProperties = append(wantProperties, field)
			}
		}
		slices.Sort(tools)
		slices.Sort(wantTools)
		slices.Sort(properties)
		slices.Sort(wantProperties)
		if !slices.Equal(tools, wantTools) || !slices.Equal(properties, wantProperties) {
			t.Fatalf("grant %04b advertised %v / %v, want %v / %v", grant, tools, properties, wantTools, wantProperties)
		}
	}
	scope.Store(-1)
	list, err := client.ListTools(t.Context(), nil)
	if list != nil || err == nil || !strings.Contains(err.Error(), "the article connection is unavailable") ||
		strings.Contains(err.Error(), discarded) || strings.Contains(err.Error(), token) {
		t.Fatal("revoked connection should fail discovery with a safe error")
	}
	if checked.Load() != 17 {
		t.Fatal("expected one live permission check per discovery request")
	}
}

func TestEditorialMCPArtworkProposal(t *testing.T) {
	token := connectionToken()
	var forwarded atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/external-editorial/draft":
			_, _ = io.WriteString(w, `{"content_id":"abc","locale":"en","version":1,"revision":1,"share_artwork":true}`)
		case "POST /api/v1/external-editorial/proposal":
			forwarded.Add(1)
			var artwork proposal
			if err := json.NewDecoder(r.Body).Decode(&artwork); err != nil || artwork.ArtworkBrief == nil ||
				artwork.ArtworkBrief.Brief != "A paper map" || artwork.ArtworkBrief.Placement != "inline" {
				t.Error("valid structured artwork brief was changed")
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"connection","status":"held_for_desk","job_id":"unexpected"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client := connectClient(t, upstream.URL, token)
	read, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_draft", Arguments: map[string]any{}})
	if err != nil || read.IsError {
		t.Fatal("could not read the artwork scope")
	}
	result, err := json.Marshal(read.StructuredContent)
	if err != nil || !strings.Contains(string(result), `"share_artwork":true`) ||
		strings.Contains(string(result), `"title"`) || strings.Contains(string(result), `"seo_description"`) {
		t.Fatal("artwork scope exposed unshared fields")
	}
	submit := func(args map[string]any) (*mcp.CallToolResult, error) {
		t.Helper()
		return client.CallTool(t.Context(), &mcp.CallToolParams{Name: "submit_proposal", Arguments: args})
	}
	for _, invalid := range []any{
		nil, true, map[string]any{"brief": "missing placement"},
		map[string]any{"brief": "bad placement", "placement": "cover"},
		map[string]any{"brief": "unknown option", "placement": "inline", "publish": true},
		map[string]any{"brief": strings.Repeat("é", 2049), "placement": "featured"},
		map[string]any{"brief": " \t\n", "placement": "featured"},
	} {
		if reply, err := submit(map[string]any{"artwork_brief": invalid}); err == nil && !reply.IsError {
			t.Fatal("invalid artwork input reached the CMS")
		}
	}
	proposed, err := submit(map[string]any{"artwork_brief": map[string]any{"brief": "A paper map", "placement": "inline"}})
	if err != nil || proposed.IsError || forwarded.Load() != 1 {
		t.Fatal("artwork proposal did not forward exactly once")
	}
	held, err := json.Marshal(proposed.StructuredContent)
	if err != nil || !strings.Contains(string(held), "held_for_desk") || strings.Contains(string(held), "job_id") {
		t.Fatal("artwork proposal did not return only the held receipt")
	}
}

func TestEditorialMCPFailures(t *testing.T) {
	token := connectionToken()
	var redirected atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Add(1) }))
	defer other.Close()
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"expired", http.StatusUnauthorized, "upstream details"},
		{"scope", http.StatusForbidden, "upstream details"},
		{"redirect", http.StatusTemporaryRedirect, "upstream details"},
		{"null", http.StatusOK, "null"},
		{"oversize", http.StatusOK, strings.Repeat("a", (256<<10)+1)},
		{"unshared text", http.StatusOK, `{"content_id":"abc","locale":"uk","version":2,"revision":1,"title":"upstream details"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", other.URL)
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer upstream.Close()
			client := connectClient(t, upstream.URL, token)
			res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_draft", Arguments: map[string]string{}})
			if err != nil || !res.IsError {
				t.Fatalf("expected tool error, got protocol error %v", err)
			}
			data, err := json.Marshal(res)
			if err != nil || strings.Contains(string(data), "upstream details") || strings.Contains(string(data), token) || len(data) > 2048 {
				t.Fatal("tool error disclosed upstream response data")
			}
			if list, err := client.ListTools(t.Context(), nil); list != nil || err == nil ||
				strings.Contains(err.Error(), "upstream details") || strings.Contains(err.Error(), token) || len(err.Error()) > 2048 {
				t.Fatal("expected a bounded, safe discovery error")
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("client followed an upstream redirect")
	}
}

func TestEditorialMCPConfiguration(t *testing.T) {
	token := connectionToken()
	for _, origin := range []string{"http://cms.example", "https://user@cms.example", "https://cms.example/admin", "https://cms.example?site=1"} {
		if _, err := NewServer(origin, token, "test"); err == nil {
			t.Errorf("accepted invalid origin %s", origin)
		}
	}
	for _, invalid := range []string{"", "too short", token + "=", token + "\n"} {
		if _, err := NewServer("https://cms.example", invalid, "test"); err == nil {
			t.Error("accepted malformed token")
		}
	}
}
