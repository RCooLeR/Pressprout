package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

// TestAdminSite exercises cookie, host and grant boundaries through real HTTP
// requests with two independent instances reading the same restored database.
func TestAdminSite(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" || os.Getenv("PRESSPROUT_TEST_DATABASE") != "pressprout_restore" {
		t.Skip("requires a disposable restored database")
	}
	ctx := t.Context()
	dir := t.TempDir()
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	// The server sees a future schedule. The separately opened CLI worker sees
	// it already due, so the test exercises both clocks without sleeping.
	serverTime := time.Now().UTC().Add(-5 * time.Minute)
	store, err := storage.Open(ctx, engine, dsn, storage.WithClock(func() time.Time { return serverTime }))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	site, typ, host := uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	if err := store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "report", Label: "Report"}); err != nil {
		t.Fatal(err)
	}
	dsnFile := filepath.Join(dir, "db.dsn")
	if err := os.WriteFile(dsnFile, []byte(dsn), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(sub ...string) []byte {
		t.Helper()
		args := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}
		var output bytes.Buffer
		if err := Run(ctx, append(args, sub...), &output); err != nil {
			t.Fatalf("%s: %v", sub[0], err)
		}
		return output.Bytes()
	}
	password := uuid.NewString()
	pwFile := filepath.Join(dir, "operator.credential")
	if err := os.WriteFile(pwFile, []byte(password), 0600); err != nil {
		t.Fatal(err)
	}
	run("user", "bootstrap", "--site-id", site.String(), "--username", "admin", "--password-file", pwFile)
	run("user", "create", "--site-id", site.String(), "--username", "translator", "--password-file", pwFile, "--role", "translator", "--locale", "uk")
	const publicHost, adminHost, previewHost = "public.example", "desk.example", "preview.example"
	cfg := siteConfig{public: "https://" + publicHost, admin: "https://" + adminHost, preview: "https://" + previewHost, themesDir: filepath.Join(dir, "installed"), traceEvery: 1}
	start := func(db *storage.Store, config siteConfig) *httptest.Server {
		t.Helper()
		h, err := siteHandler(ctx, site, host, db, config)
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewServer(h)
		// Assert the status and cache headers on each response, including redirects.
		s.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		t.Cleanup(s.Close)
		return s
	}
	first := start(store, cfg)
	other, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	second := start(other, cfg)
	call := func(s *httptest.Server, method, hostname, path string, body any, cookie *http.Cookie, origin, version string, want int) (http.Header, []byte, []*http.Cookie) {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, s.URL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal("create request")
		}
		req.Host = hostname
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if version != "" {
			req.Header.Set("If-Match", version)
		}
		client := s.Client()
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal("HTTP request failed")
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			// Preview paths, credentials and session payloads must stay out of test logs.
			t.Fatalf("%s %s: HTTP %d, want %d", method, hostname, resp.StatusCode, want)
		}
		return resp.Header, b, resp.Cookies()
	}
	origin := cfg.admin
	logIn := func(user string) *http.Cookie {
		t.Helper()
		_, _, c := call(first, "POST", adminHost, "/api/v1/session", map[string]string{"username": user, "password": password}, nil, origin, "", 200)
		// The session cookie comes first; the sign-in device cookie follows it.
		if len(c) == 0 || !c[0].HttpOnly || !c[0].Secure || c[0].Domain != "" || c[0].SameSite != http.SameSiteStrictMode {
			t.Fatal("expected a secure host-only session")
		}
		return c[0]
	}
	call(first, "GET", publicHost, "/admin/", nil, nil, "", "", 404)
	h, ui, _ := call(first, "GET", adminHost, "/admin/", nil, nil, "", "", 200)
	if !bytes.Contains(ui, []byte("admin.js")) || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
		h.Get("Cache-Control") != "private, no-store" || h.Get("CDN-Cache-Control") != "no-store" ||
		h.Get("Pragma") != "no-cache" || h.Get("Expires") != "0" {
		t.Fatalf("missing admin app, CSP, or no-cache headers: %v", h)
	}
	for _, route := range []struct {
		path string
		want int
	}{{"/admin", http.StatusTemporaryRedirect}, {"/", 303}, {"/admin/admin.js", 200}, {"/api/v1/content", 401}} {
		rh, _, _ := call(first, "GET", adminHost, route.path, nil, nil, "", "", route.want)
		if route.want >= 300 && route.want < 400 && rh.Get("Location") != "/admin/" {
			t.Fatalf("%s redirects to %q", route.path, rh.Get("Location"))
		}
		if rh.Get("Cache-Control") != "private, no-store" || rh.Get("CDN-Cache-Control") != "no-store" ||
			rh.Get("Pragma") != "no-cache" || rh.Get("Expires") != "0" {
			t.Fatalf("%s missing no-cache headers: %v", route.path, rh)
		}
	}
	call(first, "GET", adminHost, "/api/v1/layouts", nil, nil, "", "", 401)
	call(first, "POST", adminHost, "/api/v1/session", map[string]string{"username": "admin", "password": password}, nil, cfg.public, "", 403)
	adminCookie, translator := logIn("admin"), logIn("translator")
	// Exchange an actual HTTP download with the CLI, then send the CLI export
	// back to the desk. Both entry points must understand the same artifact.
	checkDeskSchemaTransfer(t, site, string(engine), dsnFile, func(method, route string, body any, version string, want int) []byte {
		_, data, _ := call(second, method, adminHost, route, body, adminCookie, origin, version, want)
		return data
	})
	_, catalog, _ := call(first, "GET", adminHost, "/api/v1/layouts", nil, translator, "", "", 200)
	if !bytes.Contains(catalog, []byte(`"layouts":[]`)) {
		t.Fatal("built-in theme should offer only the implicit default")
	}
	original := map[string]any{"type_id": typ, "locale": "en", "title": "Draft one", "slug": "first", "body": []any{}}
	h, payload, _ := call(first, "POST", adminHost, "/api/v1/content", original, adminCookie, origin, "", 201)
	var receipt storage.ContentStatus
	if err := json.Unmarshal(payload, &receipt); err != nil || receipt.Version != 1 || receipt.DraftRevision != 1 || h.Get("ETag") != `"1"` {
		t.Fatal("invalid create receipt")
	}
	item := "/api/v1/content/" + receipt.ContentID.String()
	call(first, "GET", adminHost, item, nil, translator, "", "", 404)
	_, lst, _ := call(second, "GET", adminHost, "/api/v1/content", nil, translator, "", "", 200)
	if bytes.Contains(lst, []byte(receipt.ContentID.String())) {
		t.Fatal("list exposed out-of-scope content")
	}
	call(first, "POST", adminHost, "/api/v1/content", original, translator, origin, "", 403)
	original["locale"] = "uk"
	_, uk, _ := call(second, "POST", adminHost, "/api/v1/content", original, translator, origin, "", 201)
	var ukrainian storage.ContentStatus
	if err := json.Unmarshal(uk, &ukrainian); err != nil {
		t.Fatal(err)
	}
	// Both drafts contain the same term. Search must authorize the candidate
	// before returning it, independently on each instance.
	const draftSearch = "/api/v1/content?q=draft+one"
	searchIDs := func(instance *httptest.Server, session *http.Cookie) map[uuid.UUID]bool {
		t.Helper()
		_, payload, _ := call(instance, "GET", adminHost, draftSearch, nil, session, "", "", 200)
		var result struct {
			Items []struct {
				ContentID uuid.UUID `json:"content_id"`
			} `json:"items"`
		}
		if err := json.Unmarshal(payload, &result); err != nil {
			t.Fatalf("invalid editorial search receipt: %v", err)
		}
		ids := make(map[uuid.UUID]bool, len(result.Items))
		for _, item := range result.Items {
			ids[item.ContentID] = true
		}
		return ids
	}
	if ids := searchIDs(second, adminCookie); len(ids) != 2 || !ids[receipt.ContentID] || !ids[ukrainian.ContentID] {
		t.Fatal("operator search did not find both indexed drafts")
	}
	for _, instance := range []*httptest.Server{first, second} {
		if ids := searchIDs(instance, translator); len(ids) != 1 || !ids[ukrainian.ContentID] || ids[receipt.ContentID] {
			t.Fatal("translator search did not respect its Ukrainian locale grant")
		}
	}
	call(first, "POST", adminHost, "/api/v1/content/"+ukrainian.ContentID.String()+"/publication", map[string]any{"revision": 1, "path": "/uk/first", "visibility": "public"}, translator, origin, `"1"`, 403)
	edit := map[string]any{"title": "Second edition", "slug": "second", "body": []any{map[string]string{"type": "paragraph", "text": "Draft paragraph"}}}
	call(first, "PUT", adminHost, item, edit, adminCookie, origin, "", 428)
	call(first, "PUT", adminHost, item, edit, adminCookie, origin, `"1"`, 200)
	h, _, _ = call(second, "PUT", adminHost, item, edit, adminCookie, origin, `"1"`, 412)
	if h.Get("ETag") != `"2"` {
		t.Fatal("stale edit omitted current version")
	}
	_, ln, _ := call(first, "POST", adminHost, item+"/previews", map[string]int{"revision": 2}, adminCookie, origin, "", 201)
	var link struct {
		URL string
		ID  uuid.UUID
	}
	if err := json.Unmarshal(ln, &link); err != nil {
		t.Fatal("invalid preview receipt")
	}
	u, err := url.Parse(link.URL)
	if err != nil || u.Host != previewHost || u.RawQuery != "" {
		t.Fatal("invalid preview origin")
	}
	h, b, _ := call(second, "GET", previewHost, u.Path, nil, nil, "", "", 200)
	if !strings.Contains(h.Get("Cache-Control"), "no-store") || !bytes.Contains(b, []byte("Draft paragraph")) {
		t.Fatal("invalid preview")
	}
	shared := cfg
	shared.admin, shared.preview = cfg.public, cfg.public
	combined := start(store, shared)
	for _, route := range []struct {
		path string
		want int
	}{{"/admin", http.StatusTemporaryRedirect}, {"/admin/", 200}} {
		sh, _, _ := call(combined, "GET", publicHost, route.path, nil, nil, "", "", route.want)
		if route.path == "/admin" && sh.Get("Location") != "/admin/" {
			t.Fatal("missing redirect to the admin directory")
		}
		if sh.Get("Cache-Control") != "private, no-store" || sh.Get("CDN-Cache-Control") != "no-store" ||
			sh.Get("Pragma") != "no-cache" || sh.Get("Expires") != "0" {
			t.Fatalf("shared-origin %s missing no-cache headers: %v", route.path, sh)
		}
	}
	call(combined, "POST", publicHost, item+"/previews", map[string]int{"revision": 2}, adminCookie, cfg.admin, "", 403)
	_, rawLink, _ := call(combined, "POST", publicHost, item+"/previews", map[string]int{"revision": 2}, adminCookie, cfg.public, "", 201)
	var issued struct{ URL string }
	if json.Unmarshal(rawLink, &issued) != nil || !strings.HasPrefix(issued.URL, cfg.public+"/preview/") {
		t.Fatal("expected a preview on the public origin")
	}
	header, page, _ := call(combined, "GET", publicHost, strings.TrimPrefix(issued.URL, cfg.public), nil, nil, "", "", 200)
	if !bytes.Contains(page, []byte("Draft paragraph")) || header.Get("Cache-Control") != "private, no-store" ||
		!strings.Contains(header.Get("Content-Security-Policy"), "script-src 'none'") {
		t.Fatal("expected a private, script-free draft preview")
	}
	call(combined, "GET", publicHost, "/preview/missing", nil, adminCookie, "", "", 404)
	call(first, "GET", publicHost, "/en/report", nil, nil, "", "", 404)
	pub := map[string]any{"revision": 1, "path": "/en/report", "visibility": "public"}
	const eventsPath = "/api/v1/diagnostics/events/"
	eventIDFrom := func(body []byte) uuid.UUID {
		t.Helper()
		var envelope struct {
			EventID uuid.UUID `json:"publication_event_id"`
		}
		if json.Unmarshal(body, &envelope) != nil || envelope.EventID == uuid.Nil {
			t.Fatal("expected a committed publication event receipt")
		}
		return envelope.EventID
	}
	eventOn := func(server *httptest.Server, id, contentID uuid.UUID, name string, revision int64) storage.PublicationEventStatus {
		t.Helper()
		header, raw, _ := call(server, "GET", adminHost, eventsPath+id.String(), nil, adminCookie, "", "", 200)
		var event storage.PublicationEventStatus
		if json.Unmarshal(raw, &event) != nil || event.EventID != id || event.ContentID != contentID || event.EventName != name ||
			event.Revision != revision || event.PublicationGeneration < 1 || event.OccurredAt.IsZero() || event.Deliveries == nil ||
			!strings.Contains(header.Get("Cache-Control"), "no-store") || bytes.Contains(raw, []byte("lease_token")) || bytes.Contains(raw, []byte("payload")) {
			t.Fatal("operator event endpoint lost the transition or included private job data")
		}
		return event
	}
	pubHeader, publishedBody, _ := call(first, "POST", adminHost, item+"/publication", pub, adminCookie, origin, `"2"`, 200)
	directEvent := eventIDFrom(publishedBody)
	traceID, err := uuid.Parse(pubHeader.Get("Pressprout-Trace-ID"))
	if err != nil || traceID == uuid.Nil {
		t.Fatal("sampled publication omitted its instance trace link")
	}
	_, trace, _ := call(first, "GET", adminHost, "/api/v1/diagnostics/"+traceID.String(), nil, adminCookie, "", "", 200)
	if eventIDFrom(trace) != directEvent {
		t.Fatal("request trace points to a different transaction")
	}
	call(second, "GET", adminHost, "/api/v1/diagnostics/"+traceID.String(), nil, adminCookie, "", "", 404)
	call(second, "GET", adminHost, eventsPath+directEvent.String(), nil, translator, "", "", 403)
	call(second, "GET", adminHost, eventsPath+directEvent.String(), nil, nil, "", "", 401)
	call(second, "GET", adminHost, eventsPath+directEvent.String()+"?after=Invalid!", nil, adminCookie, "", "", 400)
	if len(eventOn(second, directEvent, receipt.ContentID, "content.published", 1).Deliveries) != 0 {
		t.Fatal("fresh event reported a worker run before the worker started")
	}
	failedHeader, rejected, _ := call(first, "POST", adminHost, item+"/publication", pub, adminCookie, origin, `"2"`, 412)
	if failedHeader.Get("Pressprout-Trace-ID") != "" || bytes.Contains(rejected, []byte("publication_event_id")) {
		t.Fatal("rejected publish returned a committed receipt")
	}
	_, b, _ = call(second, "GET", publicHost, "/en/report", nil, nil, "", "", 200)
	if !bytes.Contains(b, []byte("Draft one")) || bytes.Contains(b, []byte("Second edition")) {
		t.Fatal("public page exposed an unpublished draft")
	}
	call(second, "GET", publicHost, "/en/report", nil, nil, "", "", 200)
	_, listing, _ := call(second, "GET", publicHost, "/_pressprout/en/archive", nil, nil, "", "", 200)
	if bytes.Contains(listing, []byte("builtin/default-archive.html")) || bytes.Contains(listing, []byte("public_archive_listing")) {
		t.Fatal("public archive exposed operator diagnostics")
	}
	call(second, "GET", adminHost, "/api/v1/diagnostics", nil, translator, "", "", 403)
	_, samples, _ := call(second, "GET", adminHost, "/api/v1/diagnostics", nil, adminCookie, "", "", 200)
	if !bytes.Contains(samples, []byte(`"cache":"hit"`)) || bytes.Contains(samples, []byte("/en/report")) {
		t.Fatal("expected a redacted warm-cache trace in the operator desk")
	}
	for _, marker := range []string{`"template_source":"builtin/default-archive.html"`, `"template_source":"builtin/default.html"`,
		`"cache":"live_archive"`, `"name":"public_archive_listing"`, `"name":"active_theme"`} {
		if !bytes.Contains(samples, []byte(marker)) {
			t.Fatalf("operator diagnostics omitted %s", marker)
		}
	}
	diagnosticPath := item + "/diagnostics"
	call(second, "POST", adminHost, diagnosticPath, nil, nil, origin, "", 401)
	call(second, "POST", adminHost, diagnosticPath, nil, adminCookie, "", "", 403)
	call(second, "POST", adminHost, diagnosticPath, nil, translator, origin, "", 403)
	call(second, "POST", adminHost, diagnosticPath+"?url=https://other.example", nil, adminCookie, origin, "", 400)
	header, forced, _ := call(second, "POST", adminHost, diagnosticPath, nil, adminCookie, origin, "", 200)
	if header.Get("Cache-Control") != "private, no-store" || header.Get("ETag") != "" {
		t.Fatal("trace returned response metadata from the public HEAD")
	}
	for _, marker := range []string{`"method":"HEAD"`, `"cache":"bypass_debug"`, `"revision":1`, `"template_source":"builtin/default.html"`, `"candidates":`, `"sql_calls":`} {
		if !bytes.Contains(forced, []byte(marker)) {
			t.Fatalf("explicit trace omitted %s", marker)
		}
	}
	warmed, _, _ := call(second, "GET", publicHost, "/en/report", nil, nil, "", "", 200)
	if warmed.Get("Cache-Status") != "Pressprout; hit" {
		t.Fatal("explicit trace disturbed the warm public cache")
	}
	cfg.traceEvery = 10000
	sparseSampler := start(other, cfg)
	call(sparseSampler, "POST", adminHost, diagnosticPath, nil, adminCookie, origin, "", 200)
	cfg.traceEvery = 1
	run("user", "grant", "--site-id", site.String(), "--username", "translator", "--role", "translator", "--locale", "en")
	call(second, "GET", adminHost, "/api/v1/content", nil, translator, "", "", 401)
	translator = logIn("translator")
	call(first, "GET", adminHost, item, nil, translator, "", "", 200)
	call(first, "GET", adminHost, "/api/v1/content/"+ukrainian.ContentID.String(), nil, translator, "", "", 404)
	sched := map[string]any{"revision": 2, "path": "/en/report", "visibility": "public", "due_at": time.Now().Add(-time.Minute).UTC(), "timezone": "UTC", "expected_generation": 0}
	_, pendingSchedule, _ := call(first, "PUT", adminHost, item+"/schedule", sched, adminCookie, origin, `"3"`, 200)
	if bytes.Contains(pendingSchedule, []byte("publication_event_id")) {
		t.Fatal("pending schedule reported a publication event")
	}
	run("worker", "--site-id", site.String(), "--once")
	_, completedSchedule, _ := call(second, "GET", adminHost, item+"/schedule", nil, adminCookie, "", "", 200)
	scheduledEvent := eventIDFrom(completedSchedule)
	if scheduledEvent == directEvent {
		t.Fatal("scheduled publication reused the earlier event receipt")
	}
	for id, revision := range map[uuid.UUID]int64{directEvent: 1, scheduledEvent: 2} {
		event := eventOn(second, id, receipt.ContentID, "content.published", revision)
		recorded := false
		for _, delivery := range event.Deliveries {
			if delivery.Consumer == storage.PublicationJournalConsumer && delivery.State == "completed" && delivery.Attempts == 1 {
				recorded = true
			}
		}
		if !recorded {
			t.Fatal("worker completion did not reach the originating publication receipt")
		}
		output := run("outbox", "event", "--site-id", site.String(), "--event-id", id.String())
		expected, _ := json.Marshal(event)
		if !bytes.Equal(bytes.TrimSpace(output), expected) {
			t.Fatal("operator command returned a different event from the desk")
		}
	}
	_, b, _ = call(second, "GET", publicHost, "/en/report", nil, nil, "", "", 200)
	if !bytes.Contains(b, []byte("Second edition")) {
		t.Fatal("schedule did not publish its pinned revision")
	}

	// Activate using the CLI while both HTTP servers and a preview remain live.
	src := filepath.Join(dir, "source")
	if err := os.MkdirAll(filepath.Join(src, "templates"), 0700); err != nil {
		t.Fatal(err)
	}
	const manifest = `{"id":"test.editor","version":"1.0.0","theme_api":"1.0.0","entrypoints":["single"],"layouts":{"brief":"Brief"}}`
	if err := os.WriteFile(filepath.Join(src, "theme.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "templates", "single.html"), []byte(`<main>Theme test {{.Content.Title}}</main>`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "templates", "layout-brief.html"), []byte(`<main>Brief layout {{.Content.Title}}</main>`), 0600); err != nil {
		t.Fatal(err)
	}
	run("theme", "install", "--themes-dir", cfg.themesDir, "--source", src)
	run("theme", "activate", "--themes-dir", cfg.themesDir, "--site-id", site.String(), "--id", "test.editor", "--version", "1.0.0", "--expected-generation", "0")
	for _, instance := range []*httptest.Server{first, second} {
		_, b, _ = call(instance, "GET", publicHost, "/en/report", nil, nil, "", "", 200)
		if !bytes.Contains(b, []byte("Theme test Second edition")) {
			t.Fatal("new theme did not reach both instances")
		}
	}
	_, b, _ = call(second, "GET", previewHost, u.Path, nil, nil, "", "", 200)
	if bytes.Contains(b, []byte("Theme test")) {
		t.Fatal("preview lost its pinned theme")
	}
	_, catalog, _ = call(second, "GET", adminHost, "/api/v1/layouts", nil, translator, "", "", 200)
	if !bytes.Contains(catalog, []byte(`"key":"brief"`)) || !bytes.Contains(catalog, []byte(`"label":"Brief"`)) {
		t.Fatal("second instance did not observe the active layout")
	}
	// A revision keeps its logical assignment across a theme switch. Check
	// both what readers see and what the editor can keep or change afterwards.
	layoutDraft := map[string]any{"type_id": typ, "locale": "en", "title": "Brief article", "slug": "brief", "body": []any{}, "layout_key": "unknown"}
	call(second, "POST", adminHost, "/api/v1/content", layoutDraft, adminCookie, origin, "", 422)
	layoutDraft["layout_key"] = "brief"
	_, data, _ := call(second, "POST", adminHost, "/api/v1/content", layoutDraft, adminCookie, origin, "", 201)
	var assigned storage.ContentStatus
	if err := json.Unmarshal(data, &assigned); err != nil || assigned.ContentID == uuid.Nil || !bytes.Contains(data, []byte(`"layout_key":"brief"`)) {
		t.Fatal("article creation lost its layout")
	}
	assignedItem := "/api/v1/content/" + assigned.ContentID.String()
	const briefPath = "/en/brief"
	call(first, "POST", adminHost, assignedItem+"/publication", map[string]any{"revision": 1, "path": briefPath, "visibility": "public"}, adminCookie, origin, `"1"`, 200)
	_, b, _ = call(second, "GET", publicHost, briefPath, nil, nil, "", "", 200)
	if !bytes.Contains(b, []byte("Brief layout Brief article")) {
		t.Fatal("publication did not render its assigned layout")
	}
	run("theme", "rollback", "--themes-dir", cfg.themesDir, "--site-id", site.String(), "--expected-generation", "1")
	_, b, _ = call(second, "GET", publicHost, briefPath, nil, nil, "", "", 200)
	if bytes.Contains(b, []byte("Brief layout")) || !bytes.Contains(b, []byte("Brief article")) {
		t.Fatal("theme rollback did not refresh the cached article using the fallback")
	}
	delete(layoutDraft, "type_id")
	delete(layoutDraft, "locale")
	call(first, "PUT", adminHost, assignedItem, layoutDraft, adminCookie, origin, `"2"`, 200)
	layoutDraft["layout_key"] = "unknown"
	call(first, "PUT", adminHost, assignedItem, layoutDraft, adminCookie, origin, `"3"`, 422)
	layoutDraft["layout_key"] = ""
	_, data, _ = call(second, "PUT", adminHost, assignedItem, layoutDraft, adminCookie, origin, `"3"`, 200)
	if !bytes.Contains(data, []byte(`"layout_key":""`)) {
		t.Fatal("editor could not clear the unavailable layout")
	}
	_, data, _ = call(first, "GET", adminHost, assignedItem+"/revisions/1", nil, adminCookie, "", "", 200)
	if !bytes.Contains(data, []byte(`"layout_key":"brief"`)) {
		t.Fatal("history lost a retired layout assignment")
	}
	_, b, _ = call(second, "GET", publicHost, "/en/report", nil, nil, "", "", 200)
	if bytes.Contains(b, []byte("Theme test")) {
		t.Fatal("rollback did not reach the second instance")
	}
	call(first, "DELETE", adminHost, item+"/previews/"+link.ID.String(), nil, adminCookie, origin, "", 204)
	call(second, "GET", previewHost, u.Path, nil, nil, "", "", 404)
	_, withdrawn, _ := call(first, "DELETE", adminHost, item+"/publication", nil, adminCookie, origin, `"4"`, 200)
	eventOn(second, eventIDFrom(withdrawn), receipt.ContentID, "content.unpublished", 2)
	call(second, "GET", publicHost, "/en/report", nil, nil, "", "", 404)
	// An independent instance holds a public representation and a signed
	// preview while the publisher moves the item to Trash and restores it.
	queued := map[string]any{"revision": 3, "path": briefPath, "visibility": "public", "due_at": time.Now().Add(time.Hour).UTC(), "timezone": "UTC", "expected_generation": 0}
	call(first, "PUT", adminHost, assignedItem+"/schedule", queued, adminCookie, origin, `"4"`, 200)
	_, data, _ = call(first, "POST", adminHost, assignedItem+"/previews", map[string]int{"revision": 3}, adminCookie, origin, "", 201)
	if err := json.Unmarshal(data, &link); err != nil {
		t.Fatal("could not read preview receipt")
	}
	pinned, err := url.Parse(link.URL)
	if err != nil || pinned.Host != previewHost {
		t.Fatal("invalid preview origin")
	}
	call(second, "GET", previewHost, pinned.Path, nil, nil, "", "", 200)
	call(second, "GET", publicHost, briefPath, nil, nil, "", "", 200)
	call(second, "GET", adminHost, "/api/v1/content?state=trash", nil, translator, "", "", 403)
	// This translator was re-granted only the English report above.
	call(second, "PUT", adminHost, "/api/v1/content/"+ukrainian.ContentID.String()+"/trash", nil, translator, origin, `"1"`, 404)
	call(second, "PUT", adminHost, item+"/trash", nil, translator, origin, `"5"`, 403)
	call(first, "PUT", adminHost, assignedItem+"/trash", nil, adminCookie, origin, "", 428)
	call(first, "PUT", adminHost, assignedItem+"/trash", nil, adminCookie, origin, `"3"`, 412)
	h, data, _ = call(first, "PUT", adminHost, assignedItem+"/trash", nil, adminCookie, origin, `"4"`, 200)
	eventOn(second, eventIDFrom(data), assigned.ContentID, "content.unpublished", 1)
	if h.Get("ETag") != `"5"` || !bytes.Contains(data, []byte(`"trashed":true`)) {
		t.Fatal("trash did not return the committed state")
	}
	call(second, "GET", publicHost, briefPath, nil, nil, "", "", 404)
	call(second, "GET", previewHost, pinned.Path, nil, nil, "", "", 404)
	call(second, "GET", adminHost, assignedItem, nil, adminCookie, "", "", 404)
	articleID := []byte(assigned.ContentID.String())
	_, data, _ = call(second, "GET", adminHost, "/api/v1/content", nil, adminCookie, "", "", 200)
	if bytes.Contains(data, articleID) {
		t.Fatal("ordinary list returned a trashed article")
	}
	_, data, _ = call(second, "GET", adminHost, "/api/v1/content?state=trash&limit=1", nil, adminCookie, "", "", 200)
	if !bytes.Contains(data, articleID) || bytes.Contains(data, []byte(`"body":`)) {
		t.Fatal("Trash did not return a bounded summary")
	}
	call(second, "DELETE", adminHost, assignedItem+"/trash", nil, adminCookie, origin, `"4"`, 412)
	h, data, _ = call(second, "DELETE", adminHost, assignedItem+"/trash", nil, adminCookie, origin, `"5"`, 200)
	if h.Get("ETag") != `"6"` || bytes.Contains(data, []byte(`"published_revision":`)) || !bytes.Contains(data, []byte(`"draft_revision":3`)) {
		t.Fatal("restore lost the last draft or republished the article")
	}
	call(first, "GET", publicHost, briefPath, nil, nil, "", "", 404)
	call(first, "GET", previewHost, pinned.Path, nil, nil, "", "", 404)
	call(first, "GET", adminHost, assignedItem+"/revisions/1", nil, adminCookie, "", "", 200)
	_, data, _ = call(first, "GET", adminHost, assignedItem+"/schedule", nil, adminCookie, "", "", 200)
	if !bytes.Contains(data, []byte(`"state":"canceled"`)) {
		t.Fatal("restoring an article reactivated its schedule")
	}
	// Trashing an unpublished draft returns no withdrawal receipt, and only the
	// operator restores it. (Grants cover a site or a language, not one article.)
	_, trashedDraft, _ := call(second, "PUT", adminHost, item+"/trash", nil, adminCookie, origin, `"5"`, 200)
	if bytes.Contains(trashedDraft, []byte("publication_event_id")) {
		t.Fatal("trashing an unpublished draft returned a withdrawal receipt")
	}
	call(first, "DELETE", adminHost, item+"/trash", nil, translator, origin, `"6"`, 404)
	call(first, "DELETE", adminHost, item+"/trash", nil, adminCookie, origin, `"6"`, 200)
	// An operator can open the saved receipt after the originating process has
	// stopped, including on a replacement that has request sampling disabled.
	first.Close()
	cfg.traceEvery = 0
	replacement := start(other, cfg)
	call(replacement, "POST", adminHost, diagnosticPath, nil, adminCookie, origin, "", 503)
	eventOn(replacement, directEvent, receipt.ContentID, "content.published", 1)
	call(replacement, "GET", adminHost, "/api/v1/diagnostics/"+traceID.String(), nil, adminCookie, "", "", 404)
	unsampled, cliArticle, _ := call(replacement, "POST", adminHost, assignedItem+"/publication",
		map[string]any{"revision": 3, "path": briefPath, "visibility": "public"}, adminCookie, origin, `"6"`, 200)
	if unsampled.Get("Pressprout-Trace-ID") != "" {
		t.Fatal("disabled sampler issued a timing record")
	}
	eventOn(second, eventIDFrom(cliArticle), assigned.ContentID, "content.published", 3)

	checkLiveOperations := func() {
		const operations = "/api/v1/settings/operations"
		var version int
		save := func(server *httptest.Server, hostname, deskOrigin string, every int, message string) {
			t.Helper()
			call(server, "PUT", hostname, operations, map[string]any{
				"expected_version": version, "trace_every": every, "trace_retention_minutes": 15,
				"maintenance_mode": message != "", "maintenance_message": message,
			}, adminCookie, deskOrigin, "", 200)
			version++
		}
		seen := make(map[uuid.UUID]bool)
		for step, every := range []int{0, 1, 0} {
			if step > 0 {
				save(replacement, adminHost, origin, every, "")
			}
			call(replacement, "GET", publicHost, briefPath, nil, nil, "", "", 200)
			call(replacement, "GET", publicHost, "/_pressprout/en/archive", nil, nil, "", "", 200)
			want := 503
			if every == 1 {
				want = 200
			}
			call(replacement, "POST", adminHost, assignedItem+"/diagnostics", nil, adminCookie, origin, "", want)
			_, raw, _ := call(replacement, "GET", adminHost, "/api/v1/diagnostics?view=summary", nil, adminCookie, "", "", 200)
			var summary struct {
				Enabled bool
				Items   []struct{ ID uuid.UUID }
			}
			if err := json.Unmarshal(raw, &summary); err != nil || summary.Enabled != (every == 1) {
				t.Fatalf("step %d: incorrect sampling state", step)
			}
			fresh := 0
			for _, trace := range summary.Items {
				if !seen[trace.ID] && trace.ID != uuid.Nil {
					seen[trace.ID] = true
					fresh++
				}
			}
			if fresh != 3*every || len(summary.Items) != len(seen) {
				t.Fatalf("step %d: %d new traces, %d retained", step, fresh, len(summary.Items))
			}
		}
		for _, letter := range []string{"ї", "🌻"} {
			message := strings.Repeat(letter, 500)
			save(replacement, adminHost, origin, 0, message)
			// A host-only Desk cookie is absent from the public request.
			call(replacement, "GET", adminHost, operations, nil, adminCookie, "", "", 200)
			_, body, _ := call(replacement, "GET", publicHost, briefPath, nil, nil, "", "", 503)
			if !bytes.Contains(body, []byte(message)) {
				t.Fatal("maintenance page lost the saved message")
			}
		}
		save(combined, publicHost, cfg.public, 0, "Maintenance")
		call(combined, "GET", publicHost, briefPath, nil, nil, "", "", 503)
		call(combined, "GET", publicHost, briefPath, nil, adminCookie, "", "", 200)
		save(replacement, adminHost, origin, 0, "")
	}
	checkLiveOperations()
	adminUser, err := store.SiteUserCredential(ctx, site, "admin")
	if err != nil {
		t.Fatal("could not load CLI fixture actor")
	}
	change := storage.PublicationChange{SiteID: site, ContentID: assigned.ContentID, ExpectedVersion: 7, ActorID: adminUser.UserID}
	for _, command := range []string{"unpublish", "publish", "trash"} {
		var input any = change
		eventName := "content.unpublished"
		if command == "publish" {
			input = storage.PublishInput{PublicationChange: change, Revision: 3, HostID: host, Path: briefPath, Visibility: "public"}
			eventName = "content.published"
		}
		file := filepath.Join(dir, command+".json")
		raw, err := json.Marshal(input)
		if err != nil || os.WriteFile(file, raw, 0600) != nil {
			t.Fatal("could not write CLI fixture")
		}
		output := run("content", command, "--file", file)
		eventOn(second, eventIDFrom(output), assigned.ContentID, eventName, 3)
		change.ExpectedVersion++
	}
	call(replacement, "DELETE", adminHost, "/api/v1/session", nil, adminCookie, origin, "", 204)
	call(second, "GET", adminHost, item, nil, adminCookie, "", "", 401)
}
