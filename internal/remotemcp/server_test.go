package remotemcp

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestConfiguredHostAndOriginGuard(t *testing.T) {
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Clients: []oauthserver.Client{{ID: "client", Name: "Client", RedirectURIs: []string{"https://client.example/cb"}}}, Scopes: []string{"article:seo"}})
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(&storage.Store{}, uuid.New(), protocol, 1, "https://desk.example")
	if err != nil {
		t.Fatal(err)
	}
	handlers := []http.Handler{server.Handler(), server.TokenHandler(), server.AuthorizationHandler(), server.AuthorizationMetadataHandler(), server.ResourceMetadataHandler()}
	for _, handler := range handlers {
		for _, tc := range []struct {
			host      string
			origins   []string
			forwarded string
		}{{"127.0.0.1:8080", nil, "desk.example"}, {"wrong.example", nil, "desk.example"}, {"desk.example", []string{"https://evil.example"}, ""}, {"desk.example", []string{"https://desk.example", "https://evil.example"}, ""}} {
			req := httptest.NewRequest(http.MethodGet, "https://desk.example/", nil)
			req.Host = tc.host
			for _, origin := range tc.origins {
				req.Header.Add("Origin", origin)
			}
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-Host", tc.forwarded)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Fatalf("guard accepted host %q origins %v: %d", tc.host, tc.origins, w.Code)
			}
			if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("guard response lacks private headers")
			}
		}
	}
	for _, method := range []string{"GET", "DELETE"} {
		req := httptest.NewRequest(method, "https://desk.example/mcp", nil)
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "POST" {
			t.Fatalf("%s status=%d", method, w.Code)
		}
	}
}

func TestTokenBodyReadDeadline(t *testing.T) {
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Clients: []oauthserver.Client{{ID: "client", Name: "Client", RedirectURIs: []string{"https://client.example/cb"}}}, Scopes: []string{"article:seo"}})
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(&storage.Store{}, uuid.New(), protocol, 1, "https://desk.example")
	if err != nil {
		t.Fatal(err)
	}
	server.bodyTimeout = 100 * time.Millisecond
	httpServer := httptest.NewServer(server.TokenHandler())
	defer httpServer.Close()
	address := strings.TrimPrefix(httpServer.URL, "http://")
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	_, err = fmt.Fprintf(conn, "POST /oauth/token HTTP/1.1\r\nHost: desk.example\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: 100\r\n\r\nx")
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("body deadline did not terminate the request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status=%d", response.StatusCode)
	}
}
