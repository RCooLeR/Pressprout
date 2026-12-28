package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/mp4/mp4test"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// An operator uploads an MP4 with a poster and subtitles over the Admin API,
// allows playback and places the film in a repeated row. The public page then
// plays exactly that file until the permission is withdrawn.
func TestVideoPublicationContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("video publication requires a disposable database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { store.Close() })

	const public, admin, private = "https://video.example.test", "https://video-desk.example.test", "https://video-preview.example.test"
	const route = "/en/film"
	installed, err := store.InstallSite(ctx, "video-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site, host, kind := installed.SiteID, installed.HostID, uuid.New()
	withoutClosingSlash(t, store, site)
	dir := t.TempDir()
	config := siteConfig{public: public, admin: admin, preview: private, privateFiles: filepath.Join(dir, "files"),
		themesDir: filepath.Join(dir, "themes"), cacheEpoch: uuid.NewString()}
	must(os.Mkdir(config.privateFiles, 0o700))
	repository, err := themes.Open(config.themesDir)
	must(err)
	source := filepath.Join(dir, "source")
	must(os.MkdirAll(filepath.Join(source, "templates"), 0o700))
	must(os.WriteFile(filepath.Join(source, "theme.json"),
		[]byte(`{"id":"test.video","version":"1.0.0","theme_api":"1.0.0","entrypoints":["single"]}`), 0o600))
	must(os.WriteFile(filepath.Join(source, "templates", "single.html"), []byte(
		`<main><h1>{{.Content.Title}}</h1>{{with index .Content.Fields "sections"}}{{range .Value}}<section>{{with index .Fields "film"}}{{renderField .}}{{end}}</section>{{end}}{{end}}</main>`), 0o600))
	release, err := repository.Install(source)
	must(err)
	_, err = store.SetTheme(ctx, site, 0, &storage.ThemeReference{ID: release.ID, Version: release.Version, Digest: release.Digest})
	must(err)
	handler, err := siteHandler(ctx, site, host, store, config)
	must(err)

	identity := access.New(store)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "video-operator", password, access.Admin, "", false)
	must(err)
	_, err = identity.CreateUser(ctx, site, "video-editor", password, access.Publisher, "", false)
	must(err)
	signIn := func(name string) string {
		t.Helper()
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	operator, editor := signIn("video-operator"), signIn("video-editor")
	send := func(method, address, token string, headers map[string]string, body io.Reader, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, address, body).WithContext(ctx)
		if token != "" {
			r.Header.Set("Origin", admin)
			r.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		}
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %.300s", method, r.URL.Path, w.Code, want, w.Body)
		}
		return w
	}
	const api = admin + "/api/v1/media/"
	upload := func(name string, raw []byte) storage.PrivateFileVersion {
		t.Helper()
		var version storage.PrivateFileVersion
		w := send(http.MethodPost, api+"files?name="+url.QueryEscape(name), operator, map[string]string{"Content-Type": "application/octet-stream"}, bytes.NewReader(raw), 201)
		must(json.Unmarshal(w.Body.Bytes(), &version))
		return version
	}
	put := func(version uuid.UUID, setting, token string, body any, want int) map[string]any {
		t.Helper()
		raw, err := json.Marshal(body)
		must(err)
		w := send(http.MethodPut, api+"versions/"+version.String()+"/"+setting, token, map[string]string{"Content-Type": "application/json"}, bytes.NewReader(raw), want)
		var out map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	problem := func(out map[string]any, code, reason string) {
		t.Helper()
		if out["type"] != "urn:pressprout:problem:"+code || !strings.Contains(fmt.Sprint(out["title"]), reason) {
			t.Fatalf("problem %v, want %s with %q", out, code, reason)
		}
	}
	enabled, disabled := map[string]bool{"enabled": true}, map[string]bool{"enabled": false}

	film := upload("film.mp4", mp4test.Movie(mp4test.Options{Width: 1620, Height: 1080, MovieLast: true, Media: bytes.Repeat([]byte("frame "), 4000)}))
	if film.ContentType != "video/mp4" {
		t.Fatalf("film detected as %s", film.ContentType)
	}
	problem(put(upload("modern.mp4", mp4test.Movie(mp4test.Options{Video: "hvc1"})).ID, "public-video", operator, enabled, 422), "video-format", "H.264, not H.265")
	problem(put(upload("notes.mp4", []byte("only the name says video")).ID, "public-video", operator, enabled, 422), "invalid", "")
	put(film.ID, "public-video", editor, enabled, 403)
	problem(put(film.ID, "public-video", operator, map[string]any{}, 422), "invalid", "")
	put(uuid.New(), "public-video", operator, enabled, 404)
	if got := put(film.ID, "public-video", operator, enabled, 200); got["public_video"] != true || got["width"] != 1620.0 || got["height"] != 1080.0 || got["duration_ms"] != 2000.0 {
		t.Fatalf("approval %v", got)
	}
	// The operator plays the private original with seeking before and after approval.
	reviewed := send(http.MethodGet, api+"versions/"+film.ID.String()+"/preview", operator, map[string]string{"Range": "bytes=4-7"}, nil, 206)
	if reviewed.Body.String() != "ftyp" || reviewed.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(reviewed.Header())
	}
	send(http.MethodGet, api+"versions/"+film.ID.String()+"/preview", editor, nil, nil, 403)

	var still bytes.Buffer
	must(png.Encode(&still, image.NewGray(image.Rect(0, 0, 1620, 1080))))
	poster, captions := upload("poster.png", still.Bytes()), upload("film.uk.vtt", []byte("WEBVTT\n\n00:00.000 --> 00:01.500\nПривіт\n"))
	if captions.ContentType != storage.SubtitlesMediaType {
		t.Fatalf("subtitles detected as %s", captions.ContentType)
	}
	track := func(version uuid.UUID, locale string) map[string]any {
		return map[string]any{"version_id": version, "locale": locale, "label": "Українська"}
	}
	previewURL := api + "versions/" + captions.ID.String() + "/preview"
	send(http.MethodGet, previewURL, editor, nil, nil, 403)
	send(http.MethodGet, previewURL, operator, nil, nil, 200)
	var initial storage.VideoCompanions
	must(json.Unmarshal(send(http.MethodGet, api+"versions/"+film.ID.String()+"/video-companions", operator, nil, nil, 200).Body.Bytes(), &initial))
	if initial.Revision == "" {
		t.Fatal("missing revision")
	}
	companions := map[string]any{"revision": initial.Revision, "poster_version_id": poster.ID, "subtitles": []any{track(captions.ID, "uk")}}
	problem(put(film.ID, "video-companions", operator, companions, 422), "video-poster", "inline rendition")
	put(poster.ID, "inline-rendition", operator, enabled, 200)
	put(film.ID, "video-companions", editor, companions, 403)
	problem(put(film.ID, "video-companions", operator, map[string]any{"poster_version_id": poster.ID}, 422), "invalid", "")
	problem(put(film.ID, "video-companions", operator, map[string]any{"subtitles": []any{track(upload("empty.vtt", []byte("WEBVTT\n")).ID, "uk")}}, 422), "video-subtitles", "timed cue")
	problem(put(film.ID, "video-companions", operator, map[string]any{"subtitles": []any{track(captions.ID, "uk"), track(captions.ID, "uk")}}, 422), "invalid", "")
	put(film.ID, "video-companions", operator, companions, 200)
	saved := send(http.MethodGet, api+"versions/"+film.ID.String()+"/video-companions", operator, nil, nil, 200).Body.String()
	var current storage.VideoCompanions
	must(json.Unmarshal([]byte(saved), &current))
	if current.Revision == "" || current.Revision == initial.Revision {
		t.Fatal("revision did not change")
	}
	if want := fmt.Sprintf(`{"revision":"%s","poster_version_id":"%s","subtitles":[{"version_id":"%s","locale":"uk","label":"Українська","kind":"subtitles"}]}`, current.Revision, poster.ID, captions.ID); strings.TrimSpace(saved) != want {
		t.Fatalf("companions %s, want %s", saved, want)
	}
	must(store.SetMediaEditorial(ctx, site, film.ID, true))
	picker := send(http.MethodGet, api+"selections?kind=video", editor, nil, nil, 200).Body.String()
	if !strings.Contains(picker, film.ID.String()) || strings.Count(picker, `"version_id"`) != 1 {
		t.Fatalf("video picker %s", picker)
	}

	section, field := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "video", Key: "lesson", Label: "Lesson", Fields: []storage.FieldDefinition{
		{ID: section, Key: "sections", Kind: "container", Layout: "repeater", Public: true},
		{ID: field, ParentID: section, Key: "film", Kind: "reference", ReferenceEditor: "video", Public: true},
	}}))
	row, rowID, layout := uuid.New(), uuid.New(), "repeater"
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Film", Slug: "film", Body: []byte("[]"), Values: []storage.FieldValue{
			{ID: row, FieldID: section, RowID: &rowID, Layout: &layout, State: "container", Kind: "container"},
			{ID: uuid.New(), ParentID: &row, FieldID: field, State: "scalar", Kind: "reference", Reference: &film.ID},
		}})
	must(err)

	films := public + content.VideoPath(draft.ContentID, film.ID)
	posterAddress := public + content.VideoPosterPath(draft.ContentID, film.ID, poster.ID, content.JPEGRendition)
	captionsAddress := public + content.VideoSubtitlesPath(draft.ContentID, film.ID, captions.ID)
	everything := []string{films, posterAddress, captionsAddress}
	for _, address := range everything {
		send(http.MethodGet, address, "", nil, nil, 404)
	}

	// A preview has no addresses for video: it leaves the player out.
	parseOrigin := func(origin string) *url.URL {
		t.Helper()
		parsed, err := url.Parse(origin)
		must(err)
		return parsed
	}
	previews, err := preview.New(site, host, parseOrigin(private), parseOrigin(admin), parseOrigin(public), store, repository, config.privateFiles, nil)
	must(err)
	grant, err := previews.Issue(ctx, operator, preview.Request{ContentID: draft.ContentID, Revision: draft.Revision})
	must(err)
	if html := send(http.MethodGet, grant.URL, "", nil, nil, 200).Body.String(); !strings.Contains(html, "<h1>Film</h1>") || strings.Contains(html, "<video") {
		t.Fatal("the preview showed a player it cannot serve")
	}

	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version,
	}, Revision: draft.Revision, HostID: host, Path: route, Visibility: "public"})
	must(err)
	page := func() string {
		t.Helper()
		return send(http.MethodGet, public+route, "", nil, nil, 200).Body.String()
	}
	player := `<section><video controls playsinline preload="metadata" width="1620" height="1080" poster="` + strings.TrimPrefix(posterAddress, public) +
		`" src="` + strings.TrimPrefix(films, public) + `"><track kind="subtitles" src="` + strings.TrimPrefix(captionsAddress, public) +
		`" srclang="uk" label="Українська"></video></section>`
	if html := page(); !strings.Contains(html, player) {
		t.Fatalf("page lacks the player:\n%s", html)
	}

	whole := send(http.MethodGet, films, "", nil, nil, 200)
	if whole.Body.Len() != int(film.Size) || whole.Header().Get("Content-Type") != "video/mp4" || whole.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(whole.Header())
	}
	seek := send(http.MethodGet, films, "", map[string]string{"Range": fmt.Sprintf("bytes=%d-", film.Size-5)}, nil, 206)
	if seek.Body.Len() != 5 || seek.Header().Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", film.Size-5, film.Size-1, film.Size) {
		t.Fatal(seek.Header())
	}
	send(http.MethodGet, films, "", map[string]string{"Range": fmt.Sprintf("bytes=%d-", film.Size)}, nil, 416)
	tag := whole.Header().Get("ETag")
	send(http.MethodGet, films, "", map[string]string{"If-None-Match": tag}, nil, 304)
	// A second editor opened the empty selection and only changed the poster.
	put(film.ID, "video-companions", operator, map[string]any{"revision": initial.Revision, "poster_version_id": poster.ID, "subtitles": []any{}}, 409)
	if got := send(http.MethodGet, captionsAddress, "", nil, nil, 200); got.Header().Get("Content-Type") != "text/vtt; charset=utf-8" || !strings.Contains(got.Body.String(), "Привіт") {
		t.Fatal(got.Header())
	}
	if got := send(http.MethodGet, posterAddress, "", nil, nil, 200); got.Header().Get("Content-Type") != content.JPEGRendition {
		t.Fatal(got.Header())
	}
	put(poster.ID, "inline-rendition", operator, disabled, 200)
	current.Subtitles[0].Label = "Changed"
	put(film.ID, "video-companions", operator, current, 200)
	send(http.MethodGet, posterAddress, "", nil, nil, 404)
	current.Subtitles[0].VersionID = poster.ID
	put(film.ID, "video-companions", operator, current, 422)
	send(http.MethodGet, posterAddress, "", nil, nil, 404)
	put(poster.ID, "inline-rendition", operator, enabled, 200)
	send(http.MethodGet, posterAddress, "", nil, nil, 200)
	// A request must name the article that plays the film.
	send(http.MethodGet, public+content.VideoPath(uuid.New(), film.ID), "", nil, nil, 404)

	send(http.MethodDelete, api+"files/"+captions.FileID.String(), operator, nil, nil, 409)
	usage := send(http.MethodGet, api+"versions/"+film.ID.String()+"/usage?scope=public", editor, nil, nil, 200).Body.String()
	if !strings.Contains(usage, draft.ContentID.String()) || !strings.Contains(usage, `"field_key":"film"`) {
		t.Fatalf("usage %s", usage)
	}
	report, err := verifySiteAssets(ctx, store, site, config.privateFiles, config.themesDir)
	must(err)
	if report.failed() || report.Files.Verified == 0 {
		t.Fatalf("verification %+v", report)
	}
	pruned, err := downloads.Prune(ctx, config.privateFiles, store, downloads.PruneOptions{Grace: downloads.DefaultPruneGrace})
	must(err)
	if pruned.Local.Referenced.Files == 0 || pruned.Local.Unclocked.Files+pruned.Local.Waiting.Files+pruned.Local.Deleted.Files != 0 {
		t.Fatalf("prune would touch video files: %+v", pruned.Local)
	}

	put(film.ID, "public-video", operator, disabled, 200)
	for _, address := range everything {
		send(http.MethodGet, address, "", map[string]string{"If-None-Match": tag}, nil, 404)
	}
	if html := page(); strings.Contains(html, "<video") {
		t.Fatal("the player outlived the permission")
	}
	put(film.ID, "public-video", operator, enabled, 200)
	send(http.MethodGet, films, "", nil, nil, 200)

	// A node without the private files shows the page without a broken player.
	config.privateFiles = ""
	handler, err = siteHandler(ctx, site, host, store, config)
	must(err)
	if html := page(); !strings.Contains(html, "<h1>Film</h1>") || strings.Contains(html, "<video") {
		t.Fatal("a node without private files offered a player")
	}
	send(http.MethodGet, films, "", nil, nil, 404)
}
