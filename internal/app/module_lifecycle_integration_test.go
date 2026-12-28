package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestModuleLifecycleCLI(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" ||
		os.Getenv("PRESSPROUT_TEST_DATABASE") != "pressprout_restore" {
		t.Skip("requires the disposable restored test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	checkBackupTestDSN(t, engine, dsn, "pressprout_restore")
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dsnFile, passwordFile := filepath.Join(dir, "db.dsn"), filepath.Join(dir, "operator.credential")
	password := uuid.NewString()
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte(password), 0600))
	baseArgs := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}
	run := func(args ...string) ([]byte, error) {
		var output bytes.Buffer
		err := Run(ctx, append(baseArgs, args...), &output)
		return output.Bytes(), err
	}
	const owner = "library.resource-tools"
	toggle := func(action string) {
		t.Helper()
		_, err := run("module", action, "--module", owner)
		if err != nil {
			t.Fatalf("module %s: %v", action, err)
		}
	}
	_, err := run("migrate")
	must(err)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer done()
		if err := Run(cleanup, append(baseArgs, "module", "enable", "--module", owner), io.Discard); err != nil {
			t.Errorf("restore enabled fixture state: %v", err)
		}
	})
	toggle("enable")
	state := func(wantEnabled bool) int64 {
		t.Helper()
		raw, err := run("module", "status")
		must(err)
		var records []moduleStatus
		must(json.Unmarshal(raw, &records))
		for _, r := range records {
			if r.ID == owner {
				if !r.ReleaseMatches || r.InstalledVersion == "" || r.CompiledVersion != r.InstalledVersion || r.Enabled != wantEnabled || r.Generation < 1 {
					t.Fatal("operator status disagrees with the compiled or active package")
				}
				return r.Generation
			}
		}
		t.Fatal("operator status omitted the sample module")
		return 0
	}
	initialGeneration := state(true)
	site, host, typ, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err = run("user", "bootstrap", "--site-id", site.String(), "--username", "lifecycle-operator", "--password-file", passwordFile)
	must(err)
	_, err = run("user", "create", "--site-id", site.String(), "--username", "lifecycle-translator",
		"--password-file", passwordFile, "--role", "translator", "--locale", "uk")
	must(err)
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "module", Key: "resource", Label: "Module fixture"}))
	host = plainSite(t, store, site)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Module lifecycle", Slug: "module-lifecycle", Body: []byte(`[{"type":"paragraph","text":"Two words"}]`)})
	must(err)
	const articlePath = "/en/module-lifecycle"
	publish := func(snapshot storage.Snapshot) {
		t.Helper()
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
			SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: snapshot.Version,
		}, Revision: snapshot.Revision, HostID: host, Path: articlePath, Visibility: "public"})
		must(err)
	}
	publish(draft)
	const adminHost, publicHost = "module-desk.example", "module-public.example"
	cfg := siteConfig{public: "https://" + publicHost, admin: "https://" + adminHost, preview: "https://module-preview.example",
		themesDir: filepath.Join(dir, "themes"), traceEvery: 1}
	handler, err := siteHandler(ctx, site, host, store, cfg)
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	request := func(method, hostname, route string, body any, cookie *http.Cookie, status int) ([]byte, []*http.Cookie) {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			must(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+route, bytes.NewReader(raw))
		must(err)
		req.Host = hostname
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", cfg.admin)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, err := server.Client().Do(req)
		must(err)
		defer res.Body.Close()
		result, err := io.ReadAll(res.Body)
		must(err)
		if res.StatusCode != status {
			t.Fatalf("%s %s returned %d, want %d", method, route, res.StatusCode, status)
		}
		return result, res.Cookies()
	}
	login := func(user string) *http.Cookie {
		t.Helper()
		_, cookies := request(http.MethodPost, adminHost, "/api/v1/session", map[string]string{"username": user, "password": password}, nil, 200)
		// The session cookie comes first; the browser's device cookie may follow.
		if len(cookies) == 0 || !strings.Contains(cookies[0].Name, "pressprout") || strings.HasSuffix(cookies[0].Name, "device") {
			t.Fatal("login returned no session cookie")
		}
		return cookies[0]
	}
	operator, translator := login("lifecycle-operator"), login("lifecycle-translator")
	catalogPath := "/api/v1/content/" + draft.ContentID.String() + "/module-actions"
	readingTime := modules.AvailableAction{ID: resourcetools.ReadingTime, ModuleID: owner}
	catalog := func(revision int64, want ...modules.AvailableAction) {
		t.Helper()
		raw, _ := request(http.MethodGet, adminHost, catalogPath+"?revision="+strconv.FormatInt(revision, 10), nil, operator, 200)
		var result struct {
			Revision int64                     `json:"revision"`
			Actions  []modules.AvailableAction `json:"actions"`
		}
		must(json.Unmarshal(raw, &result))
		if result.Revision != revision || result.Actions == nil || !slices.Equal(result.Actions, want) {
			t.Fatalf("action catalog for revision %d = %s, want %v", revision, raw, want)
		}
	}
	action := func(cookie *http.Cookie, revision int64, status int) modules.Receipt {
		t.Helper()
		body, _ := request(http.MethodPost, adminHost, "/api/v1/modules/actions/"+resourcetools.ReadingTime,
			modules.ActionRequest{ContentID: draft.ContentID, Revision: revision}, cookie, status)
		var receipt modules.Receipt
		if status == 200 {
			must(json.Unmarshal(body, &receipt))
			if receipt.AuditID == uuid.Nil || receipt.ContentID != draft.ContentID || receipt.Revision != revision {
				t.Fatal("action omitted its audit or exact publication identity")
			}
		} else if bytes.Contains(body, []byte("audit_id")) || bytes.Contains(body, []byte("words")) {
			t.Fatal("denied module action exposed an audit or result")
		}
		return receipt
	}
	driver := "mysql"
	auditQuery := "SELECT COUNT(*) FROM audit_entries WHERE site_id=? AND action=?"
	var auditSite any = site[:]
	if engine == storage.PostgreSQL {
		driver = "pgx"
		auditQuery = "SELECT COUNT(*) FROM audit_entries WHERE site_id=$1 AND action=$2"
		auditSite = site.String()
	}
	database, err := sql.Open(driver, dsn)
	must(err)
	defer database.Close()
	audits := func(expected int) {
		t.Helper()
		var count int
		must(database.QueryRowContext(ctx, auditQuery, auditSite, resourcetools.ReadingTime).Scan(&count))
		if count != expected {
			t.Fatalf("module audit count = %d, want %d", count, expected)
		}
	}
	projection := func(wantErr error) storage.ModuleProjection {
		t.Helper()
		data, err := run("module", "projection", "--site-id", site.String(), "--consumer", resourcetools.Projection, "--content-id", draft.ContentID.String())
		if !errors.Is(err, wantErr) {
			t.Fatalf("projection lookup: %v, want %v", err, wantErr)
		}
		var value storage.ModuleProjection
		if err == nil {
			must(json.Unmarshal(data, &value))
		} else if len(data) != 0 {
			t.Fatal("failed projection lookup exposed output")
		}
		return value
	}
	worker := func() []byte {
		t.Helper()
		output, err := run("worker", "--site-id", site.String(), "--once")
		must(err)
		return output
	}
	request(http.MethodGet, adminHost, catalogPath+"?revision=1", nil, nil, 401)
	request(http.MethodGet, adminHost, catalogPath+"?revision=1", nil, translator, 403)
	for _, suffix := range []string{"", "?revision=0", "?revision=1&revision=2"} {
		request(http.MethodGet, adminHost, catalogPath+suffix, nil, operator, 400)
	}
	catalog(1, readingTime)
	audits(0)
	first := action(operator, 1, 200)
	action(translator, 1, 403)
	const diagnosticsPath = "/api/v1/diagnostics"
	request(http.MethodGet, adminHost, diagnosticsPath+"?view=summary", nil, translator, 403)
	rawSamples, _ := request(http.MethodGet, adminHost, diagnosticsPath+"?view=summary", nil, operator, 200)
	var samples struct{ Items []diagnostics.Summary }
	must(json.Unmarshal(rawSamples, &samples))
	if len(samples.Items) != 1 || samples.Items[0].ModuleHook.Hook != readingTime.ID {
		t.Fatalf("expected only the authorized compiled action sample, got %s", rawSamples)
	}
	detailPath := diagnosticsPath + "/" + samples.Items[0].ID.String()
	request(http.MethodGet, adminHost, detailPath, nil, translator, 403)
	rawTrace, _ := request(http.MethodGet, adminHost, detailPath, nil, operator, 200)
	var trace diagnostics.Trace
	must(json.Unmarshal(rawTrace, &trace))
	if trace.SiteID != site || trace.ModuleHook.Module != owner || trace.ModuleHook.Hook != readingTime.ID ||
		trace.Outcome != "ok" || trace.ModuleHook.Outcome != "ok" || trace.ModuleHook.Kind != "action" ||
		trace.ModuleHook.DurationUS < 0 || trace.SQLCalls != 0 || trace.RouteFingerprint == "" {
		t.Fatalf("unexpected compiled action sample: %s", rawTrace)
	}
	for _, secret := range []string{draft.ContentID.String(), first.AuditID.String(), actor.String(), articlePath, "Two words", password, operator.Value} {
		if bytes.Contains(rawTrace, []byte(secret)) {
			t.Fatal("compiled action sample contains private invocation data")
		}
	}
	audits(1)
	worker()
	original := projection(nil)
	if original.PublicationGeneration != 1 || !bytes.Contains(original.Data, []byte(`"words":2`)) {
		t.Fatal("worker did not materialize the first public revision")
	}
	toggle("disable")
	toggle("disable")
	if got := state(false); got != initialGeneration+1 {
		t.Fatalf("repeated disable advanced the generation from %d to %d", initialGeneration, got)
	}
	action(operator, 1, 404)
	catalog(1)
	action(translator, 1, 403)
	rawSamples, _ = request(http.MethodGet, adminHost, diagnosticsPath+"?view=summary", nil, operator, 200)
	must(json.Unmarshal(rawSamples, &samples))
	if len(samples.Items) != 1 {
		t.Fatalf("disabled and unauthorized actions created samples: %s", rawSamples)
	}
	audits(1)
	request(http.MethodGet, publicHost, articlePath, nil, nil, 200)
	request(http.MethodGet, adminHost, "/api/v1/content/"+draft.ContentID.String(), nil, operator, 200)
	projection(storage.ErrModuleDisabled)
	if _, err := run("module", "rebuild", "--site-id", site.String(), "--consumer", resourcetools.Projection); !errors.Is(err, storage.ErrModuleDisabled) {
		t.Fatalf("disabled projection accepted a rebuild: %v", err)
	}
	toggle("enable")
	retained := projection(nil)
	if retained.PublicationGeneration != 1 || !bytes.Equal(original.Data, retained.Data) {
		t.Fatal("disable and re-enable changed the stored projection")
	}
	if again := action(operator, 1, 200); again.AuditID == first.AuditID {
		t.Fatal("re-enabled action reused the earlier audit")
	}
	audits(2)

	next, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: 2,
		Title: draft.Title, Slug: draft.Slug, Body: []byte(`[{"type":"paragraph","text":"Now three words"}]`)})
	must(err)
	catalog(1, readingTime)
	request(http.MethodGet, adminHost, catalogPath+"?revision=2", nil, operator, 404)
	toggle("disable")
	publish(next)
	request(http.MethodGet, adminHost, catalogPath+"?revision=1", nil, operator, 404)
	catalog(2)
	workerOutput := worker()
	journal, err := store.PublicationJournal(ctx, site, 10)
	must(err)
	var later storage.JournalEntry
	for _, entry := range journal {
		if entry.ContentID == draft.ContentID && entry.Revision == next.Revision && entry.PublicationGeneration == 2 {
			later = entry
		}
	}
	if len(journal) != 2 || later.EventID == uuid.Nil {
		t.Fatalf("publication journal after disable = %+v, want two entries including revision %d; worker output: %s", journal, next.Revision, workerOutput)
	}
	if _, err := store.OutboxDeliveryStatus(ctx, site, later.EventID, resourcetools.Projection); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("disabled module claimed the later publication: %v", err)
	}
	projection(storage.ErrModuleDisabled)
	toggle("enable")
	projection(storage.ErrNotFound)
	worker()
	current := projection(nil)
	if current.PublicationGeneration != 2 || !bytes.Contains(current.Data, []byte(`"words":3`)) {
		t.Fatal("worker did not catch up to the revision published during disable")
	}
	delivery, err := store.OutboxDeliveryStatus(ctx, site, later.EventID, resourcetools.Projection)
	must(err)
	if delivery.State != "completed" || delivery.Attempts != 1 {
		t.Fatal("re-enabled consumer did not complete its first attempt")
	}
	catalog(2, readingTime)
	must(store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: next.Version + 1}))
	request(http.MethodGet, adminHost, catalogPath+"?revision=2", nil, operator, 404)
	action(operator, 2, 404)
	audits(2)
}
