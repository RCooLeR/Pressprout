package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// Real Desk consent and personal keys must reach the same native reports and
// settings as the operator session. Fixture credentials stay on child stdin.
func TestAnalyticsOperationDeskContract(t *testing.T) {
	if os.Getenv("PRESSPROUT_ANALYTICS_OPERATIONS_BROWSER") != "1" {
		t.Skip("native analytics operation browser proof is explicitly opt-in")
	}
	_, _, store, _ := nativeAppStores(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	ownerPassword, writerPassword := uuid.NewString(), uuid.NewString()
	owner, err := identity.CreateUser(ctx, site, "analytics-desk-owner", ownerPassword, access.Admin, "", uuid.Nil, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "reports", Key: "article", Label: "Article"}))
	article, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: owner, EditorID: owner, Locale: "en", Title: "Analytics fixture article", Body: []byte("[]")})
	must(err)
	_, err = identity.CreateUser(ctx, site, "analytics-desk-writer", writerPassword, access.Editor, "en", article.ContentID, false)
	must(err)
	must(store.RecordAnalyticsDay(ctx, site, host, storage.AnalyticsDayBatch{
		At: time.Now(), Totals: storage.AnalyticsTotals{Views: 7, DirectViews: 7},
		Articles: []storage.AnalyticsArticleCount{{ContentID: article.ContentID, Locale: "en", Views: 7}},
	}))
	client := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<a id="connect">Connect</a><p>Disposable client callback</p>`)
	}))
	t.Cleanup(client.Close)
	clientOrigin := strings.Replace(client.URL, "127.0.0.1", "localhost", 1)
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	dir := t.TempDir()
	configuration, err := json.Marshal(map[string]any{
		"issuer": origin + "/oauth", "resource": origin + "/mcp", "shared_site_operations": true,
		"clients": []map[string]any{{"id": "analytics-browser", "name": "Analytics browser", "redirect_uris": []string{clientOrigin + "/cb"}}},
	})
	must(err)
	configFile := filepath.Join(dir, "oauth.json")
	must(os.WriteFile(configFile, configuration, 0600))
	protocol, err := loadRemoteMCPFile(configFile, true)
	must(err)
	_, err = store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, admin: origin, themesDir: filepath.Join(dir, "themes"), remoteMCPFile: configFile, remoteMCPLoopback: true})
	must(err)
	server.Config.Handler = handler
	server.Start()
	t.Cleanup(server.Close)
	fixture, err := json.Marshal(map[string]any{
		"owner_username": "analytics-desk-owner", "owner_password": ownerPassword,
		"writer_username": "analytics-desk-writer", "writer_password": writerPassword,
		"article_id": article.ContentID, "client_origin": clientOrigin,
	})
	must(err)
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	must(err)
	command := exec.CommandContext(ctx, "node", filepath.Join(repository, "scripts", "test-analytics-operations.mjs"), origin)
	command.Dir = filepath.Join(repository, "admin")
	command.Stdin = bytes.NewReader(fixture)
	output, err := command.CombinedOutput()
	marker := regexp.MustCompile("^(analytics-desk-proof: [a-z -]{1,96}|analytics-desk-location: [0-9]+:[0-9]+|analytics-desk-http-status: [1-5][0-9]{2}|analytics-desk-error: (AssertionError|SyntaxError|TypeError|Error|TimeoutError)|analytics-desk-cause: [A-Z][A-Z0-9_]{0,63})$")
	passed := false
	for _, line := range strings.Split(string(output), "\n") {
		if line = strings.TrimSuffix(line, "\r"); marker.MatchString(line) {
			t.Log(line)
			passed = passed || line == "analytics-desk-proof: passed"
		}
	}
	if err != nil {
		t.Fatalf("native analytics operation Desk contract failed (%T; captured %d diagnostic bytes)", err, len(output))
	}
	if !passed {
		t.Fatal("native analytics operation Desk contract did not report completion")
	}
	must(store.VerifyPersonalKeys(ctx))
}
