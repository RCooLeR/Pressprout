package app

import (
	"bytes"
	"context"
	"encoding/json"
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

// This opt-in bridge uses the real embedded Desk, session service and native
// storage. Ephemeral fixture credentials flow only through the child's stdin.
func TestPersonalKeyDeskContract(t *testing.T) {
	if os.Getenv("PRESSPROUT_INTEGRATION_KEY_BROWSER") != "1" {
		t.Skip("native Desk browser proof is explicitly opt-in")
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
	owner, err := identity.CreateUser(ctx, site, "key-desk-owner", ownerPassword, access.Admin, "", uuid.Nil, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "keys", Key: "article", Label: "Article"}))
	article, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: owner, EditorID: owner, Locale: "en", Title: "Key Desk article", Body: []byte("[]")})
	must(err)
	other, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: owner, EditorID: owner, Locale: "en", Title: "Other scoped article", Body: []byte("[]")})
	must(err)
	writer, err := identity.CreateUser(ctx, site, "key-desk-writer", writerPassword, access.Editor, "en", article.ContentID, false)
	must(err)
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, admin: origin, themesDir: filepath.Join(t.TempDir(), "themes")})
	must(err)
	server.Config.Handler = handler
	server.Start()
	t.Cleanup(server.Close)
	data := map[string]any{"owner_username": "key-desk-owner", "owner_password": ownerPassword, "writer_username": "key-desk-writer", "writer_password": writerPassword, "writer_id": writer, "article_id": article.ContentID, "other_article_id": other.ContentID, "type_id": typ}
	encoded, err := json.Marshal(data)
	must(err)
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	must(err)
	command := exec.CommandContext(ctx, "node", filepath.Join(repository, "scripts", "test-integration-keys.mjs"), origin)
	command.Dir = filepath.Join(repository, "admin")
	command.Stdin = bytes.NewReader(encoded)
	// Do not forward a browser assertion's response bodies or one-time keys into
	// Go failure logs. The child owns bounded redacted diagnostics.
	output, err := command.CombinedOutput()
	marker := regexp.MustCompile("^key-desk-proof: [a-z -]{1,96}$")
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if marker.MatchString(line) {
			t.Log(line)
		}
	}
	if err != nil {
		t.Fatalf("native integration-key Desk browser contract failed (%T; captured %d diagnostic bytes)", err, len(output))
	}
	t.Log("native Desk owner/scoped-writer/operator integration-key browser contract passed")
	must(store.VerifyPersonalKeys(ctx))
}
