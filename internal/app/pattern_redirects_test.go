package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPatternRedirectHTTPAndCLIContract(t *testing.T) {
	engine, dsn, database := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("pattern redirect contract requires a disposable database")
	}
	checkBackupTestDSN(t, engine, dsn, database)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	left, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer left.Close()
	right, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer right.Close()
	site, host, foreign, kind := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, left, site)
	actor, err := access.New(left).CreateUser(ctx, site, "redirect-operator", uuid.NewString(), access.Admin, "", true)
	must(err)
	must(left.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "pattern", Key: "story", Label: "Stories"}))
	publish := func(path, visibility, password string) storage.PublicationChange {
		t.Helper()
		draft, err := left.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: "Fixture story", Slug: "fixture", Body: []byte("[]")})
		must(err)
		change := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
		_, err = left.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: host, Path: path, Revision: 1, Visibility: visibility})
		must(err)
		change.ExpectedVersion++
		if password != "" {
			verifier, err := access.NewPasswordVerifier(password)
			must(err)
			must(left.SetArticlePassword(ctx, change, verifier))
			change.ExpectedVersion++
		}
		return change
	}
	const source, current = "/en/legacy/*", "/en/current/*"
	target := publish("/en/current/item", "public", "")
	for _, target := range []string{"/en/current/exact", "/en/current/private", "/en/current/password", "/en/current/withdrawn", "/en/current/alias"} {
		publish(target, "public", "")
	}
	target.ExpectedVersion, err = left.SetArticleRedirect(ctx, target, host, "/en/legacy/alias", http.StatusFound)
	must(err)
	publish("/en/legacy/exact", "public", "")
	publish("/en/legacy/private", "private", "")
	publish("/en/legacy/password", "private", uuid.NewString())
	withdrawn := publish("/en/legacy/withdrawn", "public", "")
	must(left.Unpublish(ctx, withdrawn))
	dsnFile := filepath.Join(t.TempDir(), "fixture.dsn")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	command := func(args ...string) ([]byte, error) {
		t.Helper()
		var out bytes.Buffer
		in := append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}, args...)
		err := Run(ctx, in, &out)
		return out.Bytes(), err
	}
	cli := func(sub string, args ...string) ([]byte, error) {
		t.Helper()
		return command(append([]string{"seo", "pattern-redirects", sub, "--site-id", site.String(), "--host-id", host.String()}, args...)...)
	}
	rule := func(source, target string) storage.PatternRedirect {
		t.Helper()
		raw, err := cli("set", "--source", source, "--target", target, "--expected-version", "0", "--status", "308")
		must(err)
		var got storage.PatternRedirect
		must(json.Unmarshal(raw, &got))
		if got.Source != source || got.Target != target || got.Version != 1 || got.Status != 308 {
			t.Fatalf("unexpected rule: %+v", got)
		}
		return got
	}
	rule(source, current)
	rule("/en/unused/*", "/en/new/*")
	page, err := cli("list", "--limit", "1")
	must(err)
	var listed struct {
		Items []storage.PatternRedirect `json:"items"`
		Next  string                    `json:"next"`
	}
	must(json.Unmarshal(page, &listed))
	if len(listed.Items) != 1 || listed.Items[0].Source != source || listed.Next != source {
		t.Fatalf("unstable first redirect page: %s", page)
	}
	raw, err := cli("list", "--after", listed.Next)
	must(err)
	if strings.Contains(string(raw), source) || !strings.Contains(string(raw), "/en/unused/*") {
		t.Fatal("redirect list cursor repeated or skipped a rule")
	}
	if _, err = cli("set", "--source", source, "--target", current, "--expected-version", "0"); err == nil {
		t.Fatal("a stale create replaced the existing rule")
	}
	const origin = "https://pattern.example.test"
	themes := t.TempDir()
	node := func(host uuid.UUID) http.Handler {
		t.Helper()
		handler, err := siteHandler(ctx, site, host, right, siteConfig{public: origin, themesDir: themes})
		must(err)
		return handler
	}
	live := node(host)
	request := func(h http.Handler, method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	request(node(foreign), "GET", "/en/legacy/item", 404)
	for _, check := range []struct{ method, path string }{{"GET", "/en/legacy/item"}, {"HEAD", "/en/legacy/item?utm_source=keep"}} {
		w := request(live, check.method, check.path, 308)
		_, query, _ := strings.Cut(check.path, "?")
		if w.Header().Get("Location") != strings.TrimSuffix(origin+"/en/current/item?"+query, "?") || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("redirect lost canonical target, query, or cache policy: %v", w.Header())
		}
	}
	request(live, "GET", "/en/legacy/exact", 200)
	if alias := request(live, "GET", "/en/legacy/alias", 302); alias.Header().Get("Location") != origin+"/en/current/item" {
		t.Fatal("wildcard took priority over the exact managed alias")
	}
	_, err = left.SetArticleRedirect(ctx, target, host, "/en/legacy/alias", 0)
	must(err)
	request(live, "GET", "/en/legacy/alias", 404)
	request(live, "GET", "/en/legacy/private", 404)
	request(live, "GET", "/en/legacy/withdrawn", 404)
	if w := request(live, "GET", "/en/legacy/password", 200); !strings.Contains(w.Body.String(), `type="password"`) {
		t.Fatal("pattern bypassed the live password form")
	}
	request(live, "GET", "/en/legacy/missing-target", 404)
	baseline := filepath.Join(t.TempDir(), "baseline.json")
	must(os.WriteFile(baseline, []byte(`[{"id":"legacy","path":"/en/legacy/item","status":308,"redirect_to":"/en/current/item","final_status":200}]`), 0600))
	_, err = command("verify-urls", "--site-id", site.String(), "--host-id", host.String(), "--public-origin", origin,
		"--themes-dir", themes, "--baseline", baseline)
	must(err)
	_, err = cli("remove", "--source", source, "--expected-version", "1")
	must(err)
	request(live, "GET", "/en/legacy/item", 404)
}
