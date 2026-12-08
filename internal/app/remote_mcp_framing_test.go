package app

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/http/httputil"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// strictHTTP11 sends one request over a fresh connection and checks the
// response the way a strict client such as Bun does: canonical header names,
// and a body framed by Content-Length or valid chunking, never both and never
// a Transfer-Encoding header on an unframed body.
func strictHTTP11(t *testing.T, address, request string) (int, http11Head, []byte) {
	t.Helper()
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read the response: %v", err)
	}
	head, body, found := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !found {
		t.Fatalf("no header terminator in %q", raw)
	}
	lines := strings.Split(string(head), "\r\n")
	parts := strings.SplitN(lines[0], " ", 3)
	if len(parts) < 2 || parts[0] != "HTTP/1.1" {
		t.Fatalf("status line %q", lines[0])
	}
	status, err := strconv.Atoi(parts[1])
	if err != nil {
		t.Fatalf("status line %q", lines[0])
	}
	fields := http11Head{}
	for _, line := range lines[1:] {
		name, value, ok := strings.Cut(line, ":")
		if !ok || name != textproto.CanonicalMIMEHeaderKey(name) {
			t.Fatalf("header line %q is not a canonical field", line)
		}
		fields[name] = append(fields[name], strings.TrimSpace(value))
	}
	length, chunked := fields["Content-Length"], fields["Transfer-Encoding"]
	switch {
	case len(length) > 0 && len(chunked) > 0:
		t.Fatalf("both Content-Length and Transfer-Encoding: %q", head)
	case len(length) == 1:
		n, err := strconv.Atoi(length[0])
		if err != nil || n != len(body) {
			t.Fatalf("Content-Length %q for a %d-byte body", length[0], len(body))
		}
	case len(chunked) == 1 && chunked[0] == "chunked":
		decoded, err := io.ReadAll(httputil.NewChunkedReader(bufio.NewReader(bytes.NewReader(body))))
		if err != nil {
			t.Fatalf("Transfer-Encoding: chunked on a body that is not chunked: %v %q", err, body)
		}
		body = decoded
	default:
		t.Fatalf("unframed body: %q", head)
	}
	return status, fields, body
}

type http11Head map[string][]string

// Claude Code reads the protected resource metadata, the 401 of /mcp, the
// authorization server metadata and the token endpoint before it connects.
// On a site whose desk shares the public origin each must be valid HTTP/1.1.
func TestRemoteMCPStrictHTTP11Contract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile, passwordFile := filepath.Join(dir, "db"), filepath.Join(dir, "password")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte(uuid.NewString()), 0600))
	var out bytes.Buffer
	must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "site", "init", "--username", "framing-owner", "--password-file", passwordFile, "--modules", "api-keys,agents"}, &out))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	identity, err := store.InstalledSite(ctx)
	must(err)
	configFile := filepath.Join(dir, "oauth.json")
	must(os.WriteFile(configFile, []byte(`{"issuer":"https://site.example/oauth","resource":"https://site.example/mcp","clients":[{"id":"claude-code","name":"Claude Code","redirect_uris":["https://client.example/cb"]}]}`), 0600))
	protocol, err := loadRemoteMCPFile(configFile, false, nil)
	must(err)
	_, err = store.ConfigureRemoteMCP(ctx, identity.SiteID, 0, true, protocol.Fingerprint())
	must(err)
	registry, err := modules.Compile()
	must(err)
	must(store.UseModuleRegistry(registry))
	handler, err := newSiteHandler(ctx, identity.SiteID, identity.HostID, store, registry, siteConfig{public: "https://site.example", admin: "https://site.example",
		themesDir: filepath.Join(dir, "themes"), remoteMCPFile: configFile})
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	address := server.Listener.Addr().String()
	get := func(path string) string {
		return "GET " + path + " HTTP/1.1\r\nHost: site.example\r\nAccept: application/json\r\nConnection: close\r\n\r\n"
	}
	post := func(path, contentType, body string) string {
		return fmt.Sprintf("POST %s HTTP/1.1\r\nHost: site.example\r\nContent-Type: %s\r\nAccept: application/json, text/event-stream\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", path, contentType, len(body), body)
	}
	for _, check := range []struct {
		name, request string
		status        int
		body          string
	}{
		{"protected resource metadata", get("/.well-known/oauth-protected-resource/mcp"), 200, `"resource":"https://site.example/mcp"`},
		{"unauthorized MCP call", post("/mcp", "application/json", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`), 401, "unauthorized"},
		{"authorization server metadata", get("/.well-known/oauth-authorization-server/oauth"), 200, `"issuer":"https://site.example/oauth"`},
		{"token error", post("/oauth/token", "application/x-www-form-urlencoded", "grant_type=authorization_code&code=unknown&client_id=claude-code"), 400, "invalid"},
	} {
		status, head, body := strictHTTP11(t, address, check.request)
		if status != check.status || !strings.Contains(string(body), check.body) {
			t.Fatalf("%s: HTTP %d %q", check.name, status, body)
		}
		if check.status == 401 && !strings.Contains(strings.Join(head["Www-Authenticate"], ""), "resource_metadata=") {
			t.Fatalf("%s: WWW-Authenticate %q", check.name, head["Www-Authenticate"])
		}
	}
}
