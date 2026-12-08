package remotemcp

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestNativeEnvelopeLimits(t *testing.T) {
	for _, test := range []struct {
		body  string
		limit int64
		want  int
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 1024, 200},
		{`{"jsonrpc":"2.0","id":"` + strings.Repeat("a", 129) + `","method":"tools/list"}`, 1024, 400},
		{`{"id":1,"id":2}`, 1024, 400},
		{`{"id":1,"method":"x","method":"y"}`, 1024, 400},
		{`{"id":1,"method":"` + strings.Repeat("a", 257) + `"}`, 1024, 400},
		{`{"id":1,"other":true}`, 1024, 400},
		{`{"id":1,"params":{"name":"` + strings.Repeat("a", 257) + `"}}`, 1024, 400},
		{`{"id":1,"params":{"name":"x","name":"y"}}`, 1024, 400},
		{`{"id":1,"params":{"` + strings.Repeat("a", 129) + `":true}}`, 1024, 400},
		{`{"id":1,"params":{"_meta":"` + strings.Repeat("a", 16<<10) + `"}}`, 32 << 10, 400},
		{`[{"id":1}]`, 1024, 400},
		{`{"id":1} {}`, 1024, 400},
		{`{"id":1}`, 4, 413},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(test.body))
		ok := prepareNativeRequest(w, req, test.limit)
		if ok != (test.want == 200) || w.Code != test.want {
			t.Fatalf("body %q: ok=%v status=%d", test.body, ok, w.Code)
		}
		if ok {
			got, err := io.ReadAll(req.Body)
			if err != nil || string(got) != test.body {
				t.Fatal("request was not replayed unchanged")
			}
		}
	}
}

func TestNativeChunkedEnvelopeLimit(t *testing.T) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"id":123}`))
	req.ContentLength = -1
	if prepareNativeRequest(w, req, 4) || w.Code != http.StatusRequestEntityTooLarge {
		t.Fatal("chunked limit was not enforced")
	}
}

func TestNativeTextResponseEscapingBound(t *testing.T) {
	// Native JSON encoder escapes control characters, HTML delimiters and the
	// two JavaScript separators before this text reaches SDK JSON encoding.
	source := strings.Repeat("quote\" slash\\ <>&\x00\n\u2028\u2029 العربية 中文", 1024)
	var native bytes.Buffer
	if err := json.NewEncoder(&native).Encode(map[string]string{"title": source}); err != nil {
		t.Fatal(err)
	}
	text := `{"etag":"\"42\"","article":` + native.String() + `}`
	result := mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	wire, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) > 2*len(text)+1024 {
		t.Fatalf("SDK text encoding exceeds twofold bound: %d / %d", len(wire), len(text))
	}
	id, err := jsonrpc.MakeID(strings.Repeat("q", 120))
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := jsonrpc.EncodeMessage(&jsonrpc.Response{ID: id, Result: wire})
	if err != nil {
		t.Fatal(err)
	}
	if len(envelope) > 2*len(text)+2048 {
		t.Fatalf("SDK wire envelope exceeds bound: %d / %d", len(envelope), len(text))
	}
	if bytes.Contains(wire, []byte(`"structuredContent"`)) {
		t.Fatal("draft duplicated in structured content")
	}
}

// Run explicitly with -bench BenchmarkNativeEnvelopeMaximum -benchtime=1x.
// This models a maximum native JSON-RPC request; it is not part of go test.
func BenchmarkNativeEnvelopeMaximum(b *testing.B) {
	limit := int64(storage.MaxFieldsDocumentBytes + storage.MaxJSONBytes + (1 << 20) + (64 << 10))
	prefix := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"save_draft","arguments":{"draft":{"body":"`
	suffix := `"}}}}`
	raw := prefix + strings.Repeat("x", int(limit)-len(prefix)-len(suffix)) + suffix
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(raw))
		if !prepareNativeRequest(w, req, limit) {
			b.Fatal("valid maximum native envelope refused")
		}
	}
}
func TestNativeReplayHTTPFraming(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "framing", Version: "1"}, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	host := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Second))
		if !prepareNativeRequest(w, r, 1<<20) {
			return
		}
		handler.ServeHTTP(w, r)
	}))
	host.Config.ReadHeaderTimeout = 5 * time.Second
	host.Config.ReadTimeout = 15 * time.Second
	host.Config.WriteTimeout = 30 * time.Second
	host.Config.IdleTimeout = 60 * time.Second
	host.Start()
	defer host.Close()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"framing","version":"1"}}}`
	req, err := http.NewRequest(http.MethodPost, host.URL, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	res, err := host.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	t.Logf("response proto=%s length=%d transfer=%v", res.Proto, res.ContentLength, res.TransferEncoding)
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("reading framed HTTP response: %v", err)
	}
	if res.StatusCode != 200 || !json.Valid(raw) {
		t.Fatalf("status=%d body=%s", res.StatusCode, raw)
	}
}

// BenchmarkNativeResponseMaximum measures the single-text SDK response path at
// the native encoded-output bound. Run explicitly with -benchtime=1x.
func BenchmarkNativeResponseMaximum(b *testing.B) {
	max := storage.MaxFieldsDocumentBytes + 6*storage.MaxJSONBytes + (1 << 20)
	// Backslashes in a native JSON string require escaping once in that JSON
	// and once again in its enclosing MCP text content.
	var native bytes.Buffer
	if err := json.NewEncoder(&native).Encode(map[string]string{"title": strings.Repeat(`\`, (max-64)/2)}); err != nil {
		b.Fatal(err)
	}
	if native.Len() > max {
		b.Fatal("benchmark exceeds native output bound")
	}
	id, err := jsonrpc.MakeID(strings.Repeat("q", 120))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(native.Len()))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		text := `{"etag":"\"42\"","article":` + native.String() + `}`
		result, err := json.Marshal(mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
		if err != nil {
			b.Fatal(err)
		}
		wire, err := jsonrpc.EncodeMessage(&jsonrpc.Response{ID: id, Result: result})
		if err != nil {
			b.Fatal(err)
		}
		if len(wire) > 2*len(text)+2048 {
			b.Fatal("response exceeds bound")
		}
	}
}
