package remotemcp

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A client may hold a subscriptions/listen stream open. It must not hold the
// large-payload slot, or every call made meanwhile is refused.
func TestToolsWhileAListenStreamIsHeld(t *testing.T) {
	s := &Server{nativeSlots: make(chan struct{}, 1), slotWait: time.Second, bodyTimeout: 5 * time.Second}
	// The SDK's default capabilities offer list changes, so it holds the stream.
	server := mcp.NewServer(&mcp.Implementation{Name: "held", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "noop", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	var held atomic.Int32
	listening := make(chan struct{}, 1)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		release, ok := s.admitNative(w, r, 1<<20)
		if !ok {
			return
		}
		defer release()
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if bytes.Contains(raw, []byte(`"method":"subscriptions/listen"`)) {
			held.Add(1)
			defer held.Add(-1)
			listening <- struct{}{}
		}
		handler.ServeHTTP(w, r)
	}))
	defer host.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "listener", Version: "1"}, &mcp.ClientOptions{ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {}})
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: host.URL, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	select {
	case <-listening:
	case <-time.After(10 * time.Second):
		t.Fatal("the client opened no listen stream")
	}
	if _, err := session.ListTools(t.Context(), nil); err != nil {
		t.Fatalf("listing while a stream is held: %v", err)
	}
	if _, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "noop"}); err != nil {
		t.Fatalf("calling while a stream is held: %v", err)
	}
	if held.Load() != 1 {
		t.Fatal("the stream ended before the calls, so they proved nothing")
	}
}

// The remote server announces no list changes, so a client has no reason to
// subscribe, and one that does anyway is answered at once.
func TestNoListenStreamIsHeldOpen(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{Capabilities: statelessCapabilities()})
	server.AddTool(&mcp.Tool{Name: "noop", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	host := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	defer host.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "listener", Version: "1"}, &mcp.ClientOptions{ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {}})
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: host.URL, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if tools := session.InitializeResult().Capabilities.Tools; tools == nil || tools.ListChanged {
		t.Fatalf("tools capability %+v", tools)
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{"notifications":{"toolsListChanged":true},"_meta":{"` +
		mcp.MetaKeyProtocolVersion + `":"2026-07-28","` + mcp.MetaKeyClientInfo + `":{"name":"listener","version":"1"},"` + mcp.MetaKeyClientCapabilities + `":{}}}}`
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, host.URL, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2026-07-28", "Mcp-Method": "subscriptions/listen"} {
		request.Header.Set(name, value)
	}
	response, err := host.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != 200 || !bytes.Contains(answer, []byte(`"result"`)) {
		t.Fatalf("listen was not answered at once: HTTP %d %q (%v)", response.StatusCode, answer, err)
	}
}
