package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMediaContract(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" ||
		os.Getenv("PRESSPROUT_TEST_DATABASE") != "pressprout_restore" {
		t.Skip("media contract requires a disposable restored database")
	}
	ctx := t.Context()
	store, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	site, otherSite := uuid.New(), uuid.New()
	dir := t.TempDir()
	foreign, err := downloads.Import(ctx, dir, store, otherSite, uuid.Nil, "foreign.txt", "", strings.NewReader("other site only"))
	if err != nil {
		t.Fatal(err)
	}
	adminOrigin, _ := url.Parse("https://media-desk.example")
	publicOrigin, _ := url.Parse("https://media-site.example")
	host := uuid.New()
	settings, err := store.ReadingSettings(ctx, site, host)
	if err != nil {
		t.Fatal(err)
	}
	// Saving them makes host the main garden, which uploads need.
	if _, err := store.SetReadingSettings(ctx, site, host, 0, settings); err != nil {
		t.Fatal(err)
	}
	handler, err := httpapi.New(httpapi.Config{SiteID: site, HostID: host, Store: store,
		AdminOrigin: adminOrigin, PublicOrigin: publicOrigin, PrivateFilesDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	service := access.New(store)
	password := uuid.NewString()
	login := func(user string, role access.Role) *http.Cookie {
		t.Helper()
		if _, err := service.CreateUser(ctx, site, user, password, role, "", false); err != nil {
			t.Fatal(err)
		}
		session, err := service.SignIn(ctx, site, user, password)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: "__Host-pressprout", Value: session.Token}
	}
	admin := login("media-admin", access.Admin)
	// An author writes content but holds no media capability, which editors have: it cannot upload
	// and may reference only media shared for editorial use.
	if _, err := store.SetSiteRole(ctx, site, "custom:author", "Author", []string{"content"}, 0); err != nil {
		t.Fatal(err)
	}
	author := login("media-author", "custom:author")
	call := func(method, path, contentType, origin string, data []byte, cookie *http.Cookie, want int, etag ...string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, adminOrigin.String()+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Origin", origin)
		if len(etag) != 0 {
			req.Header.Set("If-Match", etag[0])
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != want || out.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("media %s returned %d, want %d", method, out.Code, want)
		}
		return out
	}
	const files = "/api/v1/media/files"
	const packages = "/api/v1/media/packages"
	const binary = "application/octet-stream"
	const jsonType = "application/json"
	const upload = files + "?name=private.txt"
	const payload = "<html><body>private media</body></html>"
	call(http.MethodGet, files, "", "", nil, nil, 401)
	call(http.MethodPost, upload, binary, adminOrigin.String(), []byte(payload), author, 403)
	call(http.MethodPost, upload, binary, publicOrigin.String(), []byte(payload), admin, 403)
	call(http.MethodPost, upload, jsonType, adminOrigin.String(), []byte(payload), admin, 415)
	call(http.MethodPost, files+"?name=%2e%2e%2fsecret", binary, adminOrigin.String(), []byte(payload), admin, 422)
	foreignVersions := files + "/" + foreign.FileID.String() + "/versions"
	call(http.MethodGet, foreignVersions, "", "", nil, admin, 404)
	call(http.MethodPost, foreignVersions+"?name=foreign.txt", binary, adminOrigin.String(), []byte(payload), admin, 404)
	call(http.MethodPost, packages, jsonType, adminOrigin.String(),
		[]byte(`{"version_id":"`+foreign.ID.String()+`","label":"foreign"}`), admin, 404)

	out := call(http.MethodPost, upload, binary, adminOrigin.String(), []byte(payload), admin, 201)
	var first, replacement storage.PrivateFileVersion
	if err = json.Unmarshal(out.Body.Bytes(), &first); err != nil || first.ContentType != "text/html; charset=utf-8" ||
		first.Size != int64(len(payload)) || first.FileID == uuid.Nil || first.ID == uuid.Nil {
		t.Fatalf("upload receipt did not describe detected bytes: %v", err)
	}
	history := files + "/" + first.FileID.String() + "/versions"
	out = call(http.MethodPost, history+"?name=updated.txt", binary, adminOrigin.String(), []byte("replacement"), admin, 201)
	if err = json.Unmarshal(out.Body.Bytes(), &replacement); err != nil || replacement.FileID != first.FileID ||
		replacement.ID == first.ID || replacement.Checksum == first.Checksum {
		t.Fatalf("replacement did not get an immutable identity: %v", err)
	}
	for _, version := range []storage.PrivateFileVersion{first, replacement} {
		if err = downloads.VerifyBlob(ctx, dir, version); err != nil {
			t.Fatalf("an earlier or new version failed integrity verification: %v", err)
		}
	}
	out = call(http.MethodGet, files+"?limit=1", "", "", nil, admin, 200)
	var page struct {
		Items []storage.MediaVersion `json:"items"`
		Next  uuid.UUID              `json:"next"`
	}
	if err = json.Unmarshal(out.Body.Bytes(), &page); err != nil || len(page.Items) != 1 ||
		page.Items[0].ID != replacement.ID || page.Next != replacement.ID || strings.Contains(out.Body.String(), "token") {
		t.Fatalf("media listing did not page metadata only: %v", err)
	}
	out = call(http.MethodGet, history+"?before="+page.Next.String(), "", "", nil, admin, 200)
	if err = json.Unmarshal(out.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Items[0].ID != first.ID {
		t.Fatalf("media history cursor did not find the retained version: %v", err)
	}
	out = call(http.MethodPost, packages, jsonType, adminOrigin.String(),
		[]byte(`{"version_id":"`+first.ID.String()+`","label":"Retained private file","quota":2}`), admin, 201)
	var registered map[string]json.RawMessage
	if err = json.Unmarshal(out.Body.Bytes(), &registered); err != nil || len(registered) != 1 || registered["package_id"] == nil {
		t.Fatalf("registering package unexpectedly issued a credential: %v", err)
	}
	// A package pins the version and is managed on the Downloads screen, so making one needs
	// both capabilities and the Downloads module.
	operator := func(name string, capabilities ...string) *http.Cookie {
		t.Helper()
		if _, err := store.SetSiteRole(ctx, site, "custom:"+name, name, capabilities, 0); err != nil {
			t.Fatal(err)
		}
		return login("media-"+name, access.Role("custom:"+name))
	}
	packageCount := func() string {
		t.Helper()
		return call(http.MethodGet, "/api/v1/downloads/packages/counts", "", "", nil, admin, 200).Body.String()
	}
	request := []byte(`{"version_id":"` + first.ID.String() + `","label":"Second package"}`)
	before := packageCount()
	call(http.MethodPost, packages, jsonType, adminOrigin.String(), request, operator("media-only", "media"), 403)
	call(http.MethodPost, packages, jsonType, adminOrigin.String(), request, operator("downloads-only", "downloads"), 403)
	turnOffModules(t, store, builtinmodules.Downloads)
	call(http.MethodPost, packages, jsonType, adminOrigin.String(), request, admin, 404)
	if _, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Versions: []uuid.UUID{first.ID}, Label: "Late"}); !errors.Is(err, storage.ErrModuleDisabled) {
		t.Fatalf("package created with downloads off: %v", err)
	}
	turnOnModules(t, store, builtinmodules.Downloads)
	if after := packageCount(); after != before {
		t.Fatalf("a refused request created a package: %s, then %s", before, after)
	}
	call(http.MethodPost, packages, jsonType, adminOrigin.String(), request, operator("files", "media", "downloads"), 201)
	if packageCount() == before {
		t.Fatal("an operator with both capabilities created no package")
	}
	typeID, fileField, imageField := uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "contract", Key: "media", Label: "Media",
		Fields: []storage.FieldDefinition{
			{ID: fileField, Key: "file", Kind: "reference", ReferenceEditor: "file"},
			{ID: imageField, Key: "image", Kind: "reference", ReferenceEditor: "image"},
		}}); err != nil {
		t.Fatal(err)
	}
	const content = "/api/v1/content"
	ref := func(field, version uuid.UUID) storage.FieldValue {
		return storage.FieldValue{ID: uuid.New(), FieldID: field, Kind: "reference", State: "scalar", Reference: &version}
	}
	body := func(value storage.FieldValue, extra map[string]any) []byte {
		t.Helper()
		fields := map[string]any{"title": "Media draft", "slug": "media", "body": []any{}, "values": []storage.FieldValue{value}}
		for key, item := range extra {
			fields[key] = item
		}
		data, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	create := map[string]any{"type_id": typeID, "locale": "en"}
	call(http.MethodPost, content, jsonType, adminOrigin.String(), body(ref(fileField, first.ID), create), author, 422)
	call(http.MethodPost, content, jsonType, adminOrigin.String(), body(ref(imageField, first.ID), create), admin, 422)
	uploadedImage := call(http.MethodPost, files+"?name=fixture.gif", binary, adminOrigin.String(),
		[]byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\xff\xff\xff\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"), admin, 201)
	var image storage.PrivateFileVersion
	if err := json.Unmarshal(uploadedImage.Body.Bytes(), &image); err != nil || image.ContentType != "image/gif" {
		t.Fatalf("image fixture was not detected as GIF: %v", err)
	}
	if err := store.SetMediaEditorial(ctx, site, image.ID, true); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, content, jsonType, adminOrigin.String(), body(ref(imageField, image.ID), create), author, 201)
	call(http.MethodPost, content, jsonType, adminOrigin.String(), body(ref(fileField, foreign.ID), create), admin, 422)
	call(http.MethodPost, content, jsonType, adminOrigin.String(), body(ref(fileField, first.ID),
		map[string]any{"type_id": typeID, "locale": "en", "can_select_private_media": true}), author, 400)
	call(http.MethodPost, content, jsonType, adminOrigin.String(), body(ref(fileField, first.ID), create), admin, 201)
	if err := store.SetMediaEditorial(ctx, site, first.ID, true); err != nil {
		t.Fatal(err)
	}
	selected := ref(fileField, first.ID)
	created := call(http.MethodPost, content, jsonType, adminOrigin.String(), body(selected, create), author, 201)
	location, version := created.Header().Get("Location"), created.Header().Get("ETag")
	if location == "" || version == "" {
		t.Fatal("editorial draft did not return a location and version")
	}
	call(http.MethodPut, location, jsonType, adminOrigin.String(), body(ref(fileField, replacement.ID), nil), author, 422, version)
	translation := map[string]any{"locale": "fr", "source_revision": 1}
	call(http.MethodPost, location+"/translations", jsonType, adminOrigin.String(), body(ref(fileField, replacement.ID), translation), author, 422, version)
	call(http.MethodPost, location+"/translations", jsonType, adminOrigin.String(), body(ref(fileField, first.ID), translation), author, 201, version)
	if err := store.SetMediaEditorial(ctx, site, first.ID, false); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPut, location, jsonType, adminOrigin.String(), body(ref(fileField, first.ID), nil), author, 422, version)
	call(http.MethodPut, location, jsonType, adminOrigin.String(), body(selected, nil), author, 200, version)
}

func TestMaintenanceCommandsHelp(t *testing.T) {
	for _, group := range []struct {
		args, commands string
	}{
		{"media", "prune retire-version"},
		{"discussion", "limits"},
		{"discussion limits", "show set"},
		{"outbox journal", "--after recorded_at,event_id"},
	} {
		var output bytes.Buffer
		args := append([]string{"pressprout"}, strings.Fields(group.args)...)
		if err := Run(t.Context(), append(args, "--help"), &output); err != nil {
			t.Fatal(err)
		}
		for _, name := range strings.Fields(group.commands) {
			if !strings.Contains(output.String(), name) {
				t.Fatalf("missing %q in %s", name, output.String())
			}
		}
	}
}

func TestIncompletePruneReport(t *testing.T) {
	var output bytes.Buffer
	failure := errors.New("listing interrupted")
	report := downloads.PruneReport{Applied: true, Mirror: &downloads.PruneScope{Deleted: downloads.PruneCount{Files: 1, Bytes: 10}}}
	if err := writePruneReport(&output, report, failure); !errors.Is(err, failure) || !strings.Contains(output.String(), `"complete":false`) || !strings.Contains(output.String(), `"deleted":{"files":1,"bytes":10}`) {
		t.Fatalf("partial report %s, %v", output.String(), err)
	}
}

func TestMediaPruneHelp(t *testing.T) {
	var output bytes.Buffer
	if err := Run(t.Context(), []string{"pressprout", "media", "prune", "--help"}, &output); err != nil {
		t.Fatal(err)
	}
	for _, phrase := range []string{"--apply", "dry run restores", "temporary names"} {
		if !strings.Contains(output.String(), phrase) {
			t.Fatalf("missing %q in %s", phrase, output.String())
		}
	}
}
