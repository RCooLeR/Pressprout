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

func nativeAppStores(t *testing.T) (storage.Engine, string, *storage.Store, *storage.Store) {
	t.Helper()
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires a disposable native database")
	}
	checkBackupTestDSN(t, engine, dsn, os.Getenv("PRESSPROUT_TEST_DATABASE"))
	ctx := t.Context()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	peer, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	return engine, dsn, store, peer
}

// A definition authored through the installed CLI must be immediately usable
// by independent desk instances. No term metadata is supplied by the browser.
func TestTaxonomyFieldEditionsCLIAndHTTPContract(t *testing.T) {
	engine, dsn, store, peer := nativeAppStores(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	term, err := store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "category", Label: "Research", Slug: "research", Locale: "en"})
	must(err)
	_, err = store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, TermID: term.ID, Kind: "category", Label: "Дослідження", Slug: "research", Locale: "uk"})
	must(err)
	dir := t.TempDir()
	dsnFile, file := filepath.Join(dir, "database"), filepath.Join(dir, "fields.json")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	cli := func(args ...string) string {
		t.Helper()
		var output bytes.Buffer
		flags := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "taxonomy", "fields", args[0], "--site-id", site.String(), "--kind", "category"}
		must(Run(ctx, append(flags, args[1:]...), &output))
		return output.String()
	}
	field := storage.FieldDefinition{ID: uuid.New(), Key: "inventory", Kind: "integer"}
	define := func(key, title, version string) {
		t.Helper()
		raw, err := json.Marshal(optionPageInput{Title: title, Fields: []storage.FieldDefinition{field}})
		must(err)
		must(os.WriteFile(file, raw, 0600))
		cli("define", "--key", key, "--file", file, "--expected-version", version)
	}
	define("desk", "Desk settings", "0")
	define("tracking", "Tracking", "0")
	if page := cli("list", "--limit", "1"); !strings.Contains(page, `"next":"desk"`) || strings.Contains(page, "Tracking") {
		t.Fatalf("unexpected keyset page %s", page)
	}
	operator := access.New(store)
	session := func(name string, role access.Role, bootstrap bool) *http.Cookie {
		t.Helper()
		password := uuid.NewString()
		_, err := operator.CreateUser(ctx, site, name, password, role, "", bootstrap)
		must(err)
		login, err := operator.SignIn(ctx, site, name, password)
		must(err)
		return &http.Cookie{Name: "__Host-pressprout", Value: login.Token}
	}
	owner, editor := session("term-owner", access.Admin, true), session("term-editor", access.Editor, false)
	install := storage.InstalledSite{SiteID: site, HostID: host}
	first := networkProvisionFixtureHTTP(t, store, install, "term-fields")
	second := networkProvisionFixtureHTTP(t, peer, install, "term-fields")
	path := "/api/v1/taxonomy/terms/" + term.ID.String() + "/fields/category/desk/"
	first.do(t, editor, "GET", path+"en", nil, 0, 403, nil)
	first.do(t, owner, "GET", path+"de", nil, 0, 404, nil)
	first.do(t, owner, "GET", "/api/v1/taxonomy/field-groups/category?limit=1", nil, 0, 200, nil)
	if tag := first.do(t, owner, "GET", path+"en", nil, 0, 200, nil).Header().Get("ETag"); tag != `"1.0"` {
		t.Fatalf("initial field edition ETag %s", tag)
	}
	id := uuid.New()
	count := int64(9007199254740997)
	body, err := json.Marshal(map[string][]storage.FieldValue{
		"values": {{ID: id, FieldID: field.ID, Kind: "integer", State: "scalar", Integer: &count}},
	})
	must(err)
	save := func(server provisionHTTP, tag string, want int) {
		putFieldValues(t, server, owner, path+"en", tag, body, want)
	}
	save(first, "", 428)
	save(first, `W/"1.0"`, 412)
	save(first, `"1.0"`, 200)
	save(second, `"1.0"`, 409)
	define("desk", "Editorial settings", "1")
	save(first, `"1.1"`, 409)
	if got := second.do(t, owner, "GET", path+"en", nil, 0, 200, nil); got.Header().Get("ETag") != `"2.1"` {
		t.Fatal("definition-only edit did not invalidate the edition")
	}
	for _, locale := range []string{"en", "uk"} {
		var got storage.TaxonomyFieldEdition
		raw := cli("show", "--key", "desk", "--term-id", term.ID.String(), "--locale", locale)
		must(json.Unmarshal([]byte(raw), &got))
		if got.TermID != term.ID || got.Locale != locale || got.Group.Kind != "category" {
			t.Fatal("CLI lost term, kind or locale binding")
		}
		if locale == "en" {
			if len(got.Values) != 1 || got.Values[0].ID != id || got.Values[0].Integer == nil || *got.Values[0].Integer != 9007199254740997 {
				t.Fatal("CLI did not recover the exact saved value and identity")
			}
		} else if len(got.Values) != 0 || got.Version != 0 {
			t.Fatal("another term locale received English values")
		}
	}
}

func putFieldValues(t *testing.T, server provisionHTTP, cookie *http.Cookie, path, tag string, body []byte, want int) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), "PUT", server.desk+path, bytes.NewReader(body))
	req.AddCookie(cookie)
	req.Header.Set("Origin", server.desk)
	req.Header.Set("Content-Type", "application/json")
	if tag != "" {
		req.Header.Set("If-Match", tag)
	}
	reply := httptest.NewRecorder()
	server.handler.ServeHTTP(reply, req)
	if reply.Code != want {
		t.Fatalf("save returned %d, want %d: %s", reply.Code, want, reply.Body.String())
	}
}
