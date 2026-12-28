package app

import (
	"bytes"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestImageGalleryPublicationContract(t *testing.T) {
	ctx, primary, _ := restoreDB(t, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	replica, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	must(err)
	defer replica.Close()

	const public, admin, private = "https://gallery.example.test", "https://gallery-desk.example.test", "https://gallery-preview.example.test"
	const route, linkRoute = "/en/gallery", "/en/recommended"
	site, host, kind, targetKind := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, primary, site)
	dir := t.TempDir()
	config := siteConfig{public: public, admin: admin, preview: private, privateFiles: dir,
		themesDir: filepath.Join(dir, "themes"), cacheEpoch: uuid.NewString()}
	repository, err := themes.Open(config.themesDir)
	must(err)
	source := filepath.Join(dir, "source")
	must(os.MkdirAll(filepath.Join(source, "templates"), 0o700))
	must(os.WriteFile(filepath.Join(source, "theme.json"),
		[]byte(`{"id":"test.gallery","version":"1.0.0","theme_api":"1.0.0","entrypoints":["single"]}`), 0o600))
	must(os.WriteFile(filepath.Join(source, "templates", "single.html"), []byte(
		`<main><h1>{{.Content.Title}}</h1>
{{with index .Content.Fields "sections"}}{{range .Value}}{{with index .Fields "photos"}}{{range .Value}}<img src="{{.URL}}" width="{{.Width}}" height="{{.Height}}">{{end}}{{end}}{{end}}{{end}}
{{with index .Content.Fields "links"}}{{range .Value}}<a href="{{.URL}}">{{.Title}}</a>{{end}}{{end}}</main>`), 0o600))
	release, err := repository.Install(source)
	must(err)
	_, err = primary.SetTheme(ctx, site, 0, &storage.ThemeReference{ID: release.ID, Version: release.Version, Digest: release.Digest})
	must(err)

	node := func(store *storage.Store, hostID uuid.UUID, cfg siteConfig) http.Handler {
		t.Helper()
		h, err := siteHandler(ctx, site, hostID, store, cfg)
		must(err)
		return h
	}
	left, right := node(primary, host, config), node(replica, host, config)
	withoutFiles := config
	withoutFiles.privateFiles = ""
	textOnly := node(replica, host, withoutFiles)
	request := func(h http.Handler, method, address string, headers map[string]string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, address, nil).WithContext(ctx)
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			// Preview addresses contain a credential. Report only the host.
			t.Fatalf("%s %s returned %d, want %d", method, r.Host, w.Code, want)
		}
		return w
	}
	get := func(h http.Handler, address, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return request(h, http.MethodGet, address, map[string]string{"If-None-Match": tag}, want)
	}
	assertOrder := func(w *httptest.ResponseRecorder, present, absent []string) {
		t.Helper()
		html := w.Body.String()
		offset := 0
		for _, fragment := range present {
			index := strings.Index(html[offset:], fragment)
			if index == -1 {
				t.Fatal("the gallery did not render the expected items in order")
			}
			offset += index + len(fragment)
		}
		for _, fragment := range absent {
			if strings.Contains(html, fragment) {
				t.Fatal("the theme rendered a gallery item outside the active policy")
			}
		}
	}

	identity := access.New(primary)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "gallery-operator", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "gallery-operator", password)
	must(err)
	parseOrigin := func(origin string) *url.URL {
		t.Helper()
		parsed, err := url.Parse(origin)
		must(err)
		return parsed
	}
	previews, err := preview.New(site, host, parseOrigin(private), parseOrigin(admin), parseOrigin(public), primary, repository, dir, nil)
	must(err)
	issue := func(snap storage.Snapshot) preview.Link {
		t.Helper()
		grant, err := previews.Issue(ctx, session.Token, preview.Request{ContentID: snap.ContentID, Revision: snap.Revision})
		must(err)
		return grant
	}

	section, photos, links, row, link := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	layout := "repeater"
	definition := storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "gallery", Key: "report", Label: "Gallery report", Fields: []storage.FieldDefinition{
		{ID: section, Key: "sections", Kind: "container", Layout: layout, Public: true},
		{ID: photos, ParentID: section, Key: "photos", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true},
		{ID: links, Key: "links", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, Public: true},
	}}
	must(primary.ProvisionType(ctx, definition))
	must(primary.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: targetKind, Namespace: "gallery", Key: "recommendation", Label: "Recommendation"}))
	create := func(kind uuid.UUID, title, slug string, values []storage.FieldValue) storage.Snapshot {
		t.Helper()
		snap, err := primary.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: title, Slug: slug, Body: []byte("[]"), Values: values, CanSelectPrivateMedia: true})
		must(err)
		return snap
	}
	publish := func(snap storage.Snapshot, path string) {
		t.Helper()
		_, err := primary.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
			SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: snap.Version,
		}, Revision: snap.Revision, HostID: host, Path: path, Visibility: "public"})
		must(err)
	}
	related := create(targetKind, "Recommended article", "recommended", nil)
	publish(related, linkRoute)
	wide := importTestCover(t, ctx, primary, dir, site, uuid.Nil, 120, 60)
	tall := importTestCover(t, ctx, primary, dir, site, wide.FileID, 60, 120)
	unprepared := importTestCover(t, ctx, primary, dir, site, uuid.Nil, 20, 30)
	for _, version := range []uuid.UUID{wide.ID, tall.ID} {
		must(downloads.PrepareInlineImage(ctx, dir, primary, site, version))
	}
	selection := func(ordinal int64, version uuid.UUID) storage.FieldValue {
		return storage.FieldValue{ID: uuid.New(), FieldID: photos, ParentID: &row, Ordinal: ordinal, State: "scalar", Kind: "reference", Reference: &version}
	}
	values := []storage.FieldValue{
		{ID: row, FieldID: section, RowID: &row, State: "container", Kind: "container", Layout: &layout},
		{ID: link, FieldID: links, Ordinal: 1, State: "scalar", Kind: "reference", Reference: &related.ContentID},
		selection(2, wide.ID), selection(1, unprepared.ID), selection(0, tall.ID),
	}
	draft := create(kind, "Gallery", "gallery", values)
	imagePath := func(version uuid.UUID) string {
		return content.GalleryImagePath(draft.ContentID, version, content.JPEGRendition)
	}
	wideURL, tallURL, unavailableURL := imagePath(wide.ID), imagePath(tall.ID), imagePath(unprepared.ID)
	grant := issue(draft)
	previewAsset := func(version uuid.UUID) string { return grant.URL + "/gallery/" + version.String() + ".jpg" }
	widePreview, tallPreview := previewAsset(wide.ID), previewAsset(tall.ID)
	widePreviewPath, tallPreviewPath := strings.TrimPrefix(widePreview, private), strings.TrimPrefix(tallPreview, private)
	privatePage := get(right, grant.URL, "", http.StatusOK)
	assertOrder(privatePage, []string{tallPreviewPath, widePreviewPath, public + linkRoute},
		[]string{wideURL, tallURL, unprepared.ID.String()})
	if privatePage.Header().Get("ETag") != "" || !strings.Contains(privatePage.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("preview HTML is cacheable")
	}
	privateBytes := get(right, widePreview, "", http.StatusOK)
	if privateBytes.Header().Get("Content-Type") != "image/jpeg" || privateBytes.Header().Get("ETag") != "" ||
		!strings.Contains(privateBytes.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("preview gallery bytes lost their private JPEG response policy")
	}
	get(right, previewAsset(unprepared.ID), "", http.StatusNotFound)
	get(right, grant.URL+"/inline/"+wide.ID.String()+".jpg", "", http.StatusNotFound)
	get(right, public+widePreviewPath, "", http.StatusNotFound)
	get(right, public+wideURL, "", http.StatusNotFound)
	get(textOnly, widePreview, "", http.StatusNotFound)
	assertOrder(get(textOnly, grant.URL, "", http.StatusOK), []string{public + linkRoute}, []string{wide.ID.String(), tall.ID.String()})

	publish(draft, route)
	page := get(left, public+route, "", http.StatusOK)
	pageTag := page.Header().Get("ETag")
	assertOrder(page, []string{tallURL + `" width="60" height="120"`, wideURL + `" width="120" height="60"`}, []string{unavailableURL})
	image := get(right, public+wideURL, "", http.StatusOK)
	imageTag := image.Header().Get("ETag")
	dimensions, err := jpeg.DecodeConfig(bytes.NewReader(image.Body.Bytes()))
	must(err)
	if imageTag == "" || pageTag == "" || image.Header().Get("Content-Type") != "image/jpeg" ||
		dimensions.Width != 120 || dimensions.Height != 60 || bytes.Contains(image.Body.Bytes(), []byte(featuredSourceMarker)) {
		t.Fatal("public gallery did not identify and serve the sanitized JPEG")
	}
	get(left, public+route, pageTag, http.StatusNotModified)
	request(left, http.MethodHead, public+wideURL, map[string]string{"If-None-Match": imageTag}, http.StatusNotModified)
	head := request(left, http.MethodHead, public+wideURL, nil, http.StatusOK)
	partial := request(right, http.MethodGet, public+wideURL, map[string]string{"Range": "bytes=0-7"}, http.StatusPartialContent)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != image.Header().Get("Content-Length") ||
		!bytes.Equal(partial.Body.Bytes(), image.Body.Bytes()[:8]) || !strings.HasPrefix(partial.Header().Get("Content-Range"), "bytes 0-7/") {
		t.Fatal("gallery byte ranges or HEAD headers differ from the full JPEG")
	}
	get(left, public+unavailableURL, "", http.StatusNotFound)
	get(left, public+content.InlineImagePath(draft.ContentID, wide.ID, content.JPEGRendition), "", http.StatusNotFound)
	get(node(replica, uuid.New(), config), public+wideURL, imageTag, http.StatusNotFound)
	get(textOnly, public+wideURL, imageTag, http.StatusNotFound)
	assertOrder(get(textOnly, public+route, pageTag, http.StatusOK), nil, []string{wideURL, tallURL})

	must(replica.SetInlineRendition(ctx, site, wide.ID, nil))
	for _, h := range []http.Handler{left, right} {
		denied := get(h, public+wideURL, imageTag, http.StatusNotFound)
		if !strings.Contains(denied.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("a revoked gallery response allowed caching")
		}
		assertOrder(get(h, public+route, pageTag, http.StatusOK), []string{tallURL}, []string{wideURL})
		get(h, widePreview, "", http.StatusNotFound)
	}
	must(downloads.PrepareInlineImage(ctx, dir, primary, site, wide.ID))
	assertOrder(get(right, public+route, "", http.StatusOK), []string{tallURL, wideURL}, nil)

	// An active ancestor can suppress a retained gallery immediately. A
	// subsequent opt-in cannot expose a revision saved while it was private.
	definition.Fields[0].Public = false
	schemaVersion, err := primary.UpdateTypeSchema(ctx, definition, 1)
	must(err)
	get(right, public+wideURL, imageTag, http.StatusNotFound)
	get(right, widePreview, "", http.StatusNotFound)
	assertOrder(get(right, public+route, pageTag, http.StatusOK), []string{linkRoute}, []string{wideURL, tallURL})
	status, err := primary.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	editedValues := slices.Clone(values[:len(values)-1])
	edited, err := primary.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: status.Version, Title: draft.Title, Slug: draft.Slug, Body: draft.Body, Values: editedValues, CanSelectPrivateMedia: true})
	must(err)
	definition.Fields[0].Public = true
	_, err = primary.UpdateTypeSchema(ctx, definition, schemaVersion)
	must(err)
	assertOrder(get(right, public+route, "", http.StatusOK), []string{tallURL, wideURL}, nil)
	pinnedPrivate := issue(edited)
	assertOrder(get(right, pinnedPrivate.URL, "", http.StatusOK), []string{public + linkRoute}, []string{wide.ID.String(), tall.ID.String()})
	get(right, pinnedPrivate.URL+"/gallery/"+wide.ID.String()+".jpg", "", http.StatusNotFound)
	publish(edited, route)
	assertOrder(get(right, public+route, pageTag, http.StatusOK), nil, []string{wideURL, tallURL})
	get(left, public+wideURL, imageTag, http.StatusNotFound)
	get(left, widePreview, "", http.StatusOK)
	must(previews.Revoke(ctx, session.Token, draft.ContentID, grant.ID))
	get(right, widePreview, "", http.StatusNotFound)

	retained, err := replica.GetRevision(ctx, draft.ContentID, kind, draft.Revision)
	must(err)
	if retained.SchemaVersion != draft.SchemaVersion || retained.SchemaVersion == edited.SchemaVersion || len(retained.Values) != len(values) {
		t.Fatal("schema changes or republish changed the saved gallery revision")
	}
}
