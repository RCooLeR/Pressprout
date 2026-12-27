package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// TestBilingualPublicationTimeline follows the first site's 3→4→5→6
// sequence against two serving instances and a separately opened worker.
func TestBilingualPublicationTimeline(t *testing.T) {
	testBilingualPublicationTimeline(t, "")
}

func TestBilingualPublicationWorkerRestart(t *testing.T) {
	cli := os.Getenv("PRESSPROUT_TEST_WORKER_CLI")
	if cli == "" {
		t.Skip("requires a Linux fixture CLI")
	}
	testBilingualPublicationTimeline(t, cli)
}

func testBilingualPublicationTimeline(t *testing.T, cli string) {
	t.Helper()
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" ||
		os.Getenv("PRESSPROUT_TEST_DATABASE") != "pressprout_restore" {
		t.Skip("requires the disposable restored test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	var instant atomic.Int64
	fixtureTime := time.Now()
	if cli != "" {
		// The publishing fixture can move its clock from before to after the
		// due time, while the real CLI sees the due time on its wall clock.
		fixtureTime = fixtureTime.Add(-2 * time.Hour)
	}
	instant.Store(fixtureTime.UnixMicro())
	clock := func() time.Time { return time.UnixMicro(instant.Load()).UTC() }
	open := func() *storage.Store {
		t.Helper()
		store, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")),
			os.Getenv("PRESSPROUT_TEST_DSN"), storage.WithClock(clock))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	store, reader, worker := open(), open(), open()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, kind, host := uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	typeKey := "guide"
	var restart *publicationWorkerRestart
	if cli != "" {
		typeKey = "resource"
		restart = newPublicationWorkerRestart(t, ctx, cli, store, site)
	}
	summary, shared, attachment := uuid.New(), uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "acceptance", Key: typeKey, Label: "Guide",
		Fields: []storage.FieldDefinition{
			{ID: summary, Key: "summary", Kind: "text", Public: true},
			{ID: shared, Key: "document_edition", Kind: "integer", Public: true, TranslationPolicy: storage.TranslationShared},
			{ID: attachment, Key: "protected_file", Kind: "reference", TranslationPolicy: storage.TranslationShared},
		}}))
	identity := access.New(store)
	password := uuid.NewString()
	createUser := func(username string, role access.Role, locale string, bootstrap bool) uuid.UUID {
		t.Helper()
		id, err := identity.CreateUser(ctx, site, username, password, role, locale, bootstrap)
		check(err)
		return id
	}
	admin := createUser("timeline-admin", access.Admin, "", true)
	publisher := createUser("timeline-publisher", access.Publisher, "", false)
	_ = createUser("timeline-translator", access.Translator, "en", false)
	// The shared fields of an article need every language it has.
	check(store.ChangeSiteUserGrant(ctx, site, "timeline-translator", storage.UserGrant{Role: "translator",
		Grants: []storage.Grant{{Role: "translator", AllGardens: true, Locales: []string{"en", "uk"}, AllTypes: true}}}))
	session := func(username string) string {
		t.Helper()
		auth, err := identity.SignIn(ctx, site, username, password)
		check(err)
		return (&http.Cookie{Name: "__Host-pressprout", Value: auth.Token}).String()
	}
	publisherCookie, translatorCookie := session("timeline-publisher"), session("timeline-translator")

	// The PDF header makes these two distinct immutable test blobs readable by
	// the protected-file service. They contain only synthetic text.
	files := t.TempDir()
	file := func(logical uuid.UUID, marker string) storage.PrivateFileVersion {
		t.Helper()
		value, err := downloads.Import(ctx, files, store, site, logical, "guide.pdf", "", strings.NewReader("%PDF-1.4\n"+marker))
		check(err)
		return value
	}
	file3 := file(uuid.Nil, "Revision three")
	file4 := file(file3.FileID, "Revision four")
	text := func(value string) storage.FieldValue {
		return storage.FieldValue{ID: uuid.New(), FieldID: summary, Kind: "text", State: "scalar", Text: &value}
	}
	values := func(label string, version int64, pdf uuid.UUID) []storage.FieldValue {
		return []storage.FieldValue{text(label),
			{ID: uuid.New(), FieldID: shared, Ordinal: 1, Kind: "integer", State: "scalar", Integer: &version},
			{ID: uuid.New(), FieldID: attachment, Ordinal: 2, Kind: "reference", State: "scalar", Reference: &pdf}}
	}
	body := func(word string) json.RawMessage {
		raw, err := json.Marshal([]map[string]string{{"type": "paragraph", "text": word}})
		check(err)
		return raw
	}
	en, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: admin, EditorID: admin,
		Locale: "en", Title: "Original field guide", Slug: "field-guide", Body: body("heritage"), Values: values("English summary", 3, file3.ID)})
	check(err)
	pad := func(draft storage.Snapshot) storage.Snapshot {
		t.Helper()
		for draft.Revision < 3 {
			next, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: admin,
				ExpectedVersion: draft.Version, Title: draft.Title, Slug: draft.Slug, Body: draft.Body, Values: draft.Values})
			check(err)
			draft = next
		}
		return draft
	}
	en = pad(en)
	uk, err := store.CreateTranslationDraft(ctx, storage.TranslationDraftInput{SiteID: site, SourceContentID: en.ContentID,
		SourceRevision: 3, ExpectedSourceVersion: en.Version, OwnerID: admin, EditorID: admin,
		Locale: "uk", Title: "Польовий посібник", Slug: "polovyi-posibnyk", Body: body("маршрут"), Values: []storage.FieldValue{text("Український опис")}})
	check(err)
	uk = pad(uk)
	if uk.TranslationGroupID != en.TranslationGroupID || uk.SharedEditionID != en.SharedEditionID {
		t.Fatal("the translations did not share the initial edition")
	}
	const oldPath, newPath, ukPath = "/en/resources/field-guide", "/en/resources/revised-field-guide", "/uk/resources/polovyi-posibnyk"
	for _, publication := range []struct {
		draft storage.Snapshot
		path  string
	}{{en, oldPath}, {uk, ukPath}} {
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site,
			ContentID: publication.draft.ContentID, ActorID: publisher, ExpectedVersion: publication.draft.Version},
			HostID: host, Revision: 3, Path: publication.path, Visibility: "public"})
		check(err)
	}
	if restart != nil {
		restart.run("worker", "--site-id", site.String(), "--once")
	}

	themeDir := t.TempDir()
	source := filepath.Join(themeDir, "source")
	check(os.MkdirAll(filepath.Join(source, "templates"), 0700))
	entrypoint := "single-" + typeKey
	check(os.WriteFile(filepath.Join(source, "theme.json"), []byte(fmt.Sprintf(`{"id":"timeline","version":"1.0.0","theme_api":"^1.0.0","entrypoints":[%q]}`, entrypoint)), 0600))
	const entry = `<!doctype html><html lang="{{.Locale}}"><head>{{.Head}}</head><body><h1>{{.Content.Title}}</h1>
		{{with index .Content.Fields "summary"}}<p>{{.Value}}</p>{{end}}
		{{with index .Content.Fields "document_edition"}}<p>Document {{.Value}}</p>{{end}}</body></html>`
	check(os.WriteFile(filepath.Join(source, "templates", entrypoint+".html"), []byte(entry), 0600))
	repository := filepath.Join(themeDir, "installed")
	repo, err := themes.Open(repository)
	check(err)
	release, err := repo.Install(source)
	check(err)
	_, err = store.SetTheme(ctx, site, 0, &release.Reference)
	check(err)
	const public, desk, previewHost = "public.example", "desk.example", "preview.example"
	cfg := siteConfig{public: "https://" + public, admin: "https://" + desk, preview: "https://" + previewHost,
		themesDir: repository, privateFiles: files}
	start := func(db *storage.Store) *httptest.Server {
		t.Helper()
		handler, err := siteHandler(ctx, site, host, db, cfg)
		check(err)
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		return server
	}
	first, second := start(store), start(reader)
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(client.CloseIdleConnections)
	call := func(server *httptest.Server, method, hostname, path string, data any, headers http.Header, want int) (http.Header, string) {
		t.Helper()
		var payload []byte
		if data != nil {
			var err error
			payload, err = json.Marshal(data)
			check(err)
		}
		request, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(payload))
		check(err)
		request.Host = hostname
		request.Header = headers.Clone()
		if request.Header == nil {
			request.Header = make(http.Header)
		}
		if data != nil {
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal("timeline HTTP request failed")
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		check(err)
		if response.StatusCode != want {
			t.Fatalf("%s %s%s returned %d, want %d: %.300s", method, hostname, path, response.StatusCode, want, raw)
		}
		return response.Header, string(raw)
	}
	has := func(body string, markers ...string) {
		t.Helper()
		for _, marker := range markers {
			if !strings.Contains(body, marker) {
				t.Fatalf("response omitted %q", marker)
			}
		}
	}
	adminRequest := func(server *httptest.Server, method, path, cookie string, version int64, data any, want int) string {
		t.Helper()
		headers := http.Header{"Cookie": {cookie}, "Origin": {cfg.admin}}
		if version > 0 {
			headers.Set("If-Match", fmt.Sprintf(`"%d"`, version))
		}
		_, payload := call(server, method, desk, path, data, headers, want)
		return payload
	}
	assertPublic := func(server *httptest.Server, path, title, summary, edition string) http.Header {
		t.Helper()
		headers, html := call(server, "GET", public, path, nil, nil, 200)
		has(html, title, summary, edition, `rel="canonical" href="https://`+public+path+`"`)
		if strings.Contains(html, file3.ID.String()) || strings.Contains(html, file4.ID.String()) {
			t.Fatal("a public page disclosed a protected file ID")
		}
		return headers
	}
	search := func(server *httptest.Server, term, path string) {
		t.Helper()
		_, html := call(server, "GET", public, "/_pressprout/en/search?q="+url.QueryEscape(term), nil, nil, 200)
		if path == "" {
			has(html, "No articles match your search.")
			return
		}
		has(html, `href="https://`+public+path+`"`)
	}

	type grant struct{ path, token string }
	// Package policy is explicit today. Bind the selected file version to the
	// current publication generation and prove both instances authorize it.
	grantFor := func(contentID uuid.UUID, selected storage.PrivateFileVersion) grant {
		t.Helper()
		pkg, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, ContentID: contentID,
			Label: "Timeline protected guide", Versions: []uuid.UUID{selected.ID}})
		check(err)
		token, key, digest, err := downloads.GrantCredentials(bytes.Repeat([]byte{0x5a}, 32), site, pkg, "timeline-read")
		check(err)
		record, err := store.IssueDownloadGrant(ctx, site, pkg, selected.ID, key, digest, 2*time.Hour)
		check(err)
		return grant{downloads.PathPrefix + record.ID.String(), token}
	}
	download := func(server *httptest.Server, capability grant, want int, marker string) {
		t.Helper()
		headers, data := call(server, "GET", public, capability.path, nil,
			http.Header{"Authorization": {"Bearer " + capability.token}, "Range": {"bytes=9-"}}, want)
		if want == http.StatusPartialContent && (data != marker || !strings.Contains(headers.Get("Cache-Control"), "no-store")) {
			t.Fatal("qualified range did not resolve the immutable file")
		}
	}
	oldGrant, ukGrant := grantFor(en.ContentID, file3), grantFor(uk.ContentID, file3)
	call(first, "GET", public, oldGrant.path, nil, nil, 404)
	download(second, oldGrant, 206, "Revision three")
	for _, server := range []*httptest.Server{first, second} {
		assertPublic(server, oldPath, "Original field guide", "English summary", "Document 3")
		if headers := assertPublic(server, oldPath, "Original field guide", "English summary", "Document 3"); headers.Get("Cache-Status") != "Pressprout; hit" {
			t.Fatal("both readers must be warm before the timeline")
		}
		assertPublic(server, ukPath, "Польовий посібник", "Український опис", "Document 3")
	}

	path := "/api/v1/content/" + en.ContentID.String()
	save := func(version, rev int64, title, slug, word string) storage.ContentStatus {
		t.Helper()
		payload := adminRequest(first, "PUT", path, translatorCookie, version, map[string]any{"title": title, "slug": slug,
			"body": body(word), "values": values("Revised English summary", 4, file4.ID)}, 200)
		var result storage.ContentStatus
		check(json.Unmarshal([]byte(payload), &result))
		if result.DraftRevision != rev {
			t.Fatalf("expected draft revision %d, got %d", rev, result.DraftRevision)
		}
		return result
	}
	four := save(en.Version+1, 4, "Scheduled field guide", "revised-field-guide", "contour")
	due := clock().Add(time.Hour)
	schedule := map[string]any{"revision": 4, "path": newPath, "visibility": "public", "due_at": due,
		"timezone": "Europe/Kyiv", "expected_generation": 0}
	adminRequest(second, "PUT", path+"/schedule", translatorCookie, four.Version, schedule, 403)
	adminRequest(first, "PUT", path+"/schedule", publisherCookie, four.Version, schedule, 200)
	receipt := adminRequest(first, "POST", path+"/previews", publisherCookie, 0, map[string]any{"revision": 4}, 201)
	var link struct{ URL string }
	check(json.Unmarshal([]byte(receipt), &link))
	previewURL, err := url.Parse(link.URL)
	check(err)
	_, draft := call(second, "GET", previewHost, previewURL.RequestURI(), nil, nil, 200)
	has(draft, "Scheduled field guide", "Document 4")
	five := save(four.Version, 5, "Later field guide", "later-field-guide", "laterdraft")
	adminRequest(second, "PUT", path, translatorCookie, four.Version,
		map[string]any{"title": "Stale edit", "body": body("stale")}, 412)

	if _, err := worker.RunSchedule(ctx, site); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("scheduled revision ran early: %v", err)
	}
	for _, server := range []*httptest.Server{first, second} {
		assertPublic(server, oldPath, "Original field guide", "English summary", "Document 3")
		assertPublic(server, ukPath, "Польовий посібник", "Український опис", "Document 3")
		search(server, "heritage", oldPath)
		search(server, "contour", "")
		search(server, "laterdraft", "")
		_, archive := call(server, "GET", public, "/_pressprout/en/archive", nil, nil, 200)
		has(archive, oldPath, "Original field guide")
		download(server, oldGrant, 206, "Revision three")
	}

	instant.Store(due.UnixMicro())
	restoreCookie := translatorCookie
	if restart == nil {
		_, err = worker.RunSchedule(ctx, site)
		check(err)
	} else {
		restart.interruptAndResume(en.ContentID, func() {
			check(identity.ChangeGrant(ctx, site, "timeline-translator", access.Translator, "uk"))
			adminRequest(first, "GET", path, translatorCookie, 0, nil, 401)
			translatorCookie = session("timeline-translator")
			adminRequest(second, "GET", "/api/v1/content/"+uk.ContentID.String(), translatorCookie, 0, nil, 200)
			assertPublic(first, ukPath, "Польовий посібник", "Український опис", "Document 3")
		})
		adminRequest(first, "GET", path, translatorCookie, 0, nil, 404)
		restoreCookie = session("timeline-admin")
	}
	var tag string
	for _, server := range []*httptest.Server{first, second} {
		headers, _ := call(server, "GET", public, oldPath, nil, nil, 308)
		if headers.Get("Location") != cfg.public+newPath {
			t.Fatal("old English route redirected to the wrong publication")
		}
		assertPublic(server, newPath, "Scheduled field guide", "Revised English summary", "Document 4")
		// Warm revision four on both nodes before restoring or withdrawing it.
		tag = assertPublic(server, newPath, "Scheduled field guide", "Revised English summary", "Document 4").Get("ETag")
		assertPublic(server, ukPath, "Польовий посібник", "Український опис", "Document 3")
		search(server, "contour", newPath)
		search(server, "heritage", "")
		search(server, "laterdraft", "")
		_, archive := call(server, "GET", public, "/_pressprout/en/archive", nil, nil, 200)
		has(archive, newPath, "Scheduled field guide")
		download(server, oldGrant, 404, "")
	}
	status, err := reader.ContentStatus(ctx, site, en.ContentID)
	check(err)
	ukStatus, err := reader.ContentStatus(ctx, site, uk.ContentID)
	check(err)
	if status.DraftRevision != five.DraftRevision || status.PublishedRevision == nil || *status.PublishedRevision != 4 ||
		ukStatus.DraftRevision != 3 || ukStatus.PublishedRevision == nil || *ukStatus.PublishedRevision != 3 {
		t.Fatal("scheduled publication changed another draft or locale")
	}
	pinned, err := reader.GetRevision(ctx, en.ContentID, kind, 4)
	check(err)
	filePinned := false
	for _, value := range pinned.Values {
		filePinned = filePinned || value.FieldID == attachment && value.Reference != nil && *value.Reference == file4.ID
	}
	if !filePinned {
		t.Fatal("revision four lost its protected file version")
	}
	newGrant := grantFor(en.ContentID, file4)
	download(second, newGrant, 206, "Revision four")
	payload := adminRequest(second, "POST", path+"/revisions/3/restore", restoreCookie, status.Version, nil, 200)
	var restored storage.ContentStatus
	check(json.Unmarshal([]byte(payload), &restored))
	history, err := reader.GetRevision(ctx, en.ContentID, kind, 6)
	check(err)
	if restored.DraftRevision != 6 || restored.PublishedRevision == nil || *restored.PublishedRevision != 4 ||
		history.SharedEditionID != en.SharedEditionID || history.Title != en.Title {
		t.Fatal("restoring revision three did not create a separate revision six draft")
	}
	assertPublic(second, newPath, "Scheduled field guide", "Revised English summary", "Document 4")
	download(second, newGrant, 206, "Revision four")
	adminRequest(first, "DELETE", path+"/publication", publisherCookie, restored.Version, nil, 200)
	if restart != nil {
		call(first, "GET", public, newPath, nil, http.Header{"If-None-Match": {tag}}, 404)
		assertPublic(first, ukPath, "Польовий посібник", "Український опис", "Document 3")
	}
	call(second, "GET", public, newPath, nil, http.Header{"If-None-Match": {tag}}, 404)
	search(second, "contour", "")
	download(second, newGrant, 404, "")
	assertPublic(second, ukPath, "Польовий посібник", "Український опис", "Document 3")
	download(second, ukGrant, 206, "Revision three")
}
