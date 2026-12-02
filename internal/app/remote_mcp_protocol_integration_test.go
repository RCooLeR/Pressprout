package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise the real host, OAuth authority and stateless HTTP handler, not an
// in-memory SDK server. The helper receives the already approved SEO grant.
func testRemoteMCPProtocolVersions(t *testing.T, server *httptest.Server, token string) {
	t.Helper()
	request := func(method, origin, credential, version string, body any) (int, http.Header, []byte) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, server.URL+"/mcp", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "desk.example"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		if version != "" {
			req.Header.Set("MCP-Protocol-Version", version)
		}
		if version == "2026-07-28" {
			message := body.(map[string]any)
			method := message["method"].(string)
			req.Header.Set("Mcp-Method", method)
			if method == "tools/call" {
				req.Header.Set("Mcp-Name", message["params"].(map[string]any)["name"].(string))
			}
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header, data
	}
	rpc := func(t *testing.T, version, method string, params map[string]any) map[string]any {
		t.Helper()
		if params == nil {
			params = map[string]any{}
		}
		if version == "2026-07-28" {
			params["_meta"] = map[string]any{mcp.MetaKeyProtocolVersion: version, mcp.MetaKeyClientInfo: map[string]any{"name": "protocol-contract", "version": "1"}, mcp.MetaKeyClientCapabilities: map[string]any{}}
		}
		status, header, body := request("POST", "", token, version, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if status != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
			t.Fatalf("%s %s: HTTP %d (%s)", version, method, status, body)
		}
		var envelope struct {
			Result map[string]any  `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil || len(envelope.Error) != 0 || envelope.Result == nil {
			t.Fatalf("%s %s: invalid RPC response %s (%v)", version, method, body, err)
		}
		if header.Get("Mcp-Session-Id") != "" {
			t.Fatal("stateless transport issued a session ID")
		}
		return envelope.Result
	}
	for _, version := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) {
			if version == "2026-07-28" {
				rpc(t, version, "server/discover", nil)
			} else {
				result := rpc(t, version, "initialize", map[string]any{"protocolVersion": version, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "protocol-contract", "version": "1"}})
				if result["protocolVersion"] != version {
					t.Fatalf("negotiated %v, wanted %s", result["protocolVersion"], version)
				}
			}
			listed := rpc(t, version, "tools/list", nil)
			tools, ok := listed["tools"].([]any)
			if !ok || len(tools) != 1 {
				t.Fatalf("unexpected tool list: %v", listed)
			}
			tool, ok := tools[0].(map[string]any)
			if !ok || tool["name"] != "read_draft" {
				t.Fatalf("unexpected tool: %v", tools[0])
			}
			result := rpc(t, version, "tools/call", map[string]any{"name": "read_draft", "arguments": map[string]any{}})
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte("Private title")) || !bytes.Contains(raw, []byte("Saved description")) {
				t.Fatalf("scope projection failed: %s", raw)
			}
		})
	}
	for _, tc := range []struct {
		method, origin, credential string
		want                       int
	}{
		{"POST", "", "", http.StatusUnauthorized},
		{"POST", "https://untrusted.example", token, http.StatusForbidden},
		{"GET", "", token, http.StatusMethodNotAllowed},
		{"DELETE", "", token, http.StatusMethodNotAllowed},
	} {
		status, _, _ := request(tc.method, tc.origin, tc.credential, "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
		if status != tc.want {
			t.Errorf("%s origin=%q: got %d, want %d", tc.method, tc.origin, status, tc.want)
		}
	}
}
