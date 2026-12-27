package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/importjob"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestRoutingHTTPContract covers General settings, a type's archive move, the WXR export and a
// background WordPress import with an uploads ZIP that the import worker runs to completion.
func TestRoutingHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, kind, other := uuid.New(), uuid.New(), uuid.New()
	host := site // the main garden of a site that was not installed
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}))
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: other, Namespace: "library", Key: "book", Label: "Book"}))
	identity := access.New(store)
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, session.Token
	}
	actor, operator := login("routing-admin", access.Admin, "")
	editorID, editor := login("routing-editor", access.Editor, "en")
	runner, err := importjob.New(importjob.Config{Store: store, SiteID: site, Dir: t.TempDir(), PrivateFilesDir: t.TempDir(), Lease: 3 * time.Second, Idle: 200 * time.Millisecond})
	must(err)
	t.Cleanup(func() { runner.Close() })
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public, ImportJobs: runner})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	decodeBody := func(reply *httptest.ResponseRecorder, value any) {
		t.Helper()
		must(json.Unmarshal(reply.Body.Bytes(), value))
	}

	t.Run("general settings", func(t *testing.T) {
		const path = "/api/v1/site/general"
		request("GET", path, "", "", nil, 401)
		request("GET", path, editor, "", nil, 403)
		var settings storage.SiteGeneralSettings
		initial := request("GET", path, operator, "", nil, 200)
		decodeBody(initial, &settings)
		if initial.Header().Get("ETag") != versionTag(0) || settings.TimeZone != "UTC" || settings.DateFormat != "Y-m-d" || settings.WeekStart != 1 {
			t.Fatalf("defaults: %+v", settings)
		}
		body := map[string]any{"time_zone": "Europe/Kyiv", "date_format": "j F Y", "time_format": "H:i", "week_start": 1, "admin_email": "owner@example.com"}
		request("PUT", path, editor, versionTag(0), body, 403)
		request("PUT", path, operator, "", body, 428)
		for _, invalid := range []map[string]any{
			{"time_zone": "Mars/Base", "date_format": "Y", "time_format": "H", "week_start": 1},
			{"time_zone": "UTC", "date_format": "--", "time_format": "H", "week_start": 1},
			{"time_zone": "UTC", "date_format": "Y", "time_format": "H"},
			{"time_zone": "UTC", "date_format": "Y", "time_format": "H", "week_start": 9},
			{"time_zone": "UTC", "date_format": "Y", "time_format": "H", "week_start": 1, "admin_email": "not mail"},
		} {
			request("PUT", path, operator, versionTag(0), invalid, 422)
		}
		request("PUT", path, operator, versionTag(0), map[string]any{"time_zone": "UTC", "extra": 1}, 400)
		saved := request("PUT", path, operator, versionTag(0), body, 200)
		decodeBody(saved, &settings)
		if saved.Header().Get("ETag") != versionTag(1) || settings.TimeZone != "Europe/Kyiv" || settings.AdminEmail != "owner@example.com" {
			t.Fatalf("saved: %+v", settings)
		}
		stale := request("PUT", path, operator, versionTag(0), body, 412)
		if stale.Header().Get("ETag") != versionTag(1) {
			t.Fatal("a stale save must report the current version")
		}
		var session struct {
			SiteDates struct {
				TimeZone   string `json:"time_zone"`
				DateFormat string `json:"date_format"`
				WeekStart  int    `json:"week_start"`
			} `json:"site_dates"`
		}
		decodeBody(request("GET", "/api/v1/session", editor, "", nil, 200), &session)
		if session.SiteDates.TimeZone != "Europe/Kyiv" || session.SiteDates.DateFormat != "j F Y" || session.SiteDates.WeekStart != 1 {
			t.Fatalf("session dates: %+v", session.SiteDates)
		}
	})

	t.Run("archive moves and export", func(t *testing.T) {
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Slug: "books", Title: "Reading list", Body: json.RawMessage(`[]`)})
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID,
			ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/books", Visibility: "public"})
		must(err)
		settingsPath := "/api/v1/types/" + other.String() + "/settings"
		collision := request("PUT", settingsPath, operator, versionTag(0), map[string]any{"archive_slug": "books"}, 422)
		if !strings.Contains(collision.Body.String(), "/books") {
			t.Fatalf("collision detail: %s", collision.Body)
		}
		request("PUT", settingsPath, operator, versionTag(0), map[string]any{"archive_slug": "/books"}, 422)
		request("PUT", settingsPath, operator, versionTag(0), map[string]any{"path_template": "/{slug}"}, 422)
		var status storage.TypeSettingsStatus
		decodeBody(request("PUT", settingsPath, operator, versionTag(0), map[string]any{"archive_slug": "library", "path_template": "/{locale}/{base}/{slug}"}, 200), &status)
		if status.Version != 1 || status.Settings.ArchiveSlug != "library" {
			t.Fatalf("archive move: %+v", status)
		}

		const export = "/api/v1/export/wordpress"
		request("GET", export, editor, "", nil, 403)
		request("GET", export+"?status=future", operator, "", nil, 400)
		request("GET", export+"?status=all&status=draft", operator, "", nil, 400)
		for _, value := range []string{"", "invalid", uuid.Nil.String(), kind.String() + "&type_id=" + other.String()} {
			request("GET", export+"?type_id="+value, operator, "", nil, 400)
		}
		reply := request("GET", export+"?status=publish&types=post", operator, "", nil, 200)
		document := reply.Body.String()
		if !strings.HasPrefix(reply.Header().Get("Content-Type"), "application/xml") || !strings.Contains(reply.Header().Get("Content-Disposition"), "attachment") ||
			!strings.Contains(document, "<wp:wxr_version>1.2</wp:wxr_version>") || !strings.Contains(document, "<link>https://public.example/books</link>") ||
			!strings.Contains(document, "<wp:author_login><![CDATA[routing-admin]]></wp:author_login>") || !strings.HasSuffix(document, "</rss>\n") {
			t.Fatalf("export: %s", document)
		}
		second := uuid.New()
		must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: second, Namespace: "library", Key: "post", Label: "Post"}))
		_, err = store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: second, OwnerID: editorID, EditorID: actor,
			Locale: "en", Title: "Library draft", Body: json.RawMessage(`[]`)})
		must(err)
		for _, tc := range []struct {
			query         string
			core, library bool
		}{
			{"?type_id=" + kind.String(), true, false},
			{"?type_id=" + second.String(), false, true},
			{"?types=post", true, true},
			{"", true, true},
		} {
			xml := request("GET", export+tc.query, operator, "", nil, 200).Body.String()
			if strings.Contains(xml, "Reading list") != tc.core || strings.Contains(xml, "Library draft") != tc.library ||
				strings.Contains(xml, "<wp:author_login><![CDATA[routing-admin]]>") != tc.core ||
				strings.Contains(xml, "<wp:author_login><![CDATA[routing-editor]]>") != tc.library {
				t.Errorf("incorrect articles or authors for %q", tc.query)
			}
		}
		if drafts := request("GET", export+"?status=draft", operator, "", nil, 200).Body.String(); strings.Contains(drafts, "Reading list") {
			t.Fatal("a draft export included a published article")
		}
	})

	t.Run("background import with attachments", func(t *testing.T) {
		const wxr = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:wp="http://wordpress.org/export/1.2/">
<channel><title>Fixture</title><wp:wxr_version>1.2</wp:wxr_version>
<item><title>Imported note</title><dc:creator>fixture</dc:creator><wp:post_id>7</wp:post_id><wp:post_date_gmt>2026-01-02 10:00:00</wp:post_date_gmt><wp:post_name>imported-note</wp:post_name><wp:post_type>post</wp:post_type><wp:status>draft</wp:status><content:encoded><![CDATA[<p>Hello from WordPress.</p>]]></content:encoded>
<wp:postmeta><wp:meta_key>_thumbnail_id</wp:meta_key><wp:meta_value>42</wp:meta_value></wp:postmeta></item>
<item><title>Seed photo</title><wp:post_id>42</wp:post_id><wp:post_type>attachment</wp:post_type><wp:status>inherit</wp:status>
<wp:postmeta><wp:meta_key>_wp_attached_file</wp:meta_key><wp:meta_value>2026/01/seed.png</wp:meta_value></wp:postmeta></item>
</channel></rss>`
		mapping := `{"source_key":"desk-job","types":{"post":{"type_id":"` + kind.String() + `","locale":"en"}}}`
		var picture bytes.Buffer
		must(png.Encode(&picture, image.NewGray(image.Rect(0, 0, 4, 3))))
		var archive bytes.Buffer
		zipped := zip.NewWriter(&archive)
		file, err := zipped.Create("wp-content/uploads/2026/01/seed.png")
		must(err)
		_, err = file.Write(picture.Bytes())
		must(err)
		must(zipped.Close())
		upload := func(token string, parts map[string]string) *httptest.ResponseRecorder {
			t.Helper()
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			for _, name := range []string{"wxr", "mapping", "uploads", "publish", "path_templates"} {
				if value, ok := parts[name]; ok {
					field, err := form.CreateFormFile(name, name+".dat")
					must(err)
					_, err = field.Write([]byte(value))
					must(err)
				}
			}
			must(form.Close())
			req := httptest.NewRequest(http.MethodPost, origin.String()+"/api/v1/import/jobs", &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			req.Header.Set("Origin", origin.String())
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
			reply := httptest.NewRecorder()
			api.ServeHTTP(reply, req)
			return reply
		}
		for parts, code := range map[*map[string]string]int{
			{"wxr": wxr}:                  422,
			{"mapping": mapping}:          422,
			{"wxr": wxr, "mapping": "{}"}: 422,
			{"wxr": wxr, "mapping": mapping, "path_templates": "true"}: 422,
			{"wxr": wxr, "mapping": mapping, "publish": "maybe"}:       400,
		} {
			if reply := upload(operator, *parts); reply.Code != code {
				t.Fatalf("upload %v = %d, want %d: %s", *parts, reply.Code, code, reply.Body)
			}
		}
		if reply := upload(editor, map[string]string{"wxr": wxr, "mapping": mapping}); reply.Code != 403 {
			t.Fatalf("editor upload = %d", reply.Code)
		}
		created := upload(operator, map[string]string{"wxr": wxr, "mapping": mapping, "uploads": archive.String()})
		if created.Code != http.StatusAccepted {
			t.Fatalf("create job = %d %s", created.Code, created.Body)
		}
		var job storage.ImportJob
		decodeBody(created, &job)
		if job.State != storage.ImportQueued || !job.HasUploads || created.Header().Get("Location") != "/api/v1/import/jobs/"+job.JobID.String() {
			t.Fatalf("created job: %+v", job)
		}
		// Two operators saw the same stopped job. A stale discard must leave
		// the resumed worker both the export and the attachments.
		path := "/api/v1/import/jobs/" + job.JobID.String()
		request("POST", path+"/stop", operator, "", nil, 200)
		request("GET", path, operator, "", nil, 200)
		request("POST", path+"/resume", operator, "", nil, 200)
		request("POST", path+"/discard", operator, "", nil, 409)
		work, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); runner.Run(work) }()
		defer func() { stop(); <-done }()
		var detail struct {
			storage.ImportJob
			Report struct {
				Outcomes    map[string]int `json:"outcomes"`
				Attachments *struct {
					Outcomes map[string]int `json:"outcomes"`
				} `json:"attachments"`
			} `json:"report"`
		}
		deadline := time.Now().Add(90 * time.Second)
		for {
			decodeBody(request("GET", "/api/v1/import/jobs/"+job.JobID.String(), operator, "", nil, 200), &detail)
			if detail.State != storage.ImportQueued && detail.State != storage.ImportRunning {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the job did not finish: %+v", detail.ImportJob)
			}
			time.Sleep(200 * time.Millisecond)
		}
		if detail.State != storage.ImportCompleted || detail.Report.Outcomes["created"] != 1 || detail.Report.Attachments == nil ||
			detail.Report.Attachments.Outcomes["imported"] != 1 {
			t.Fatalf("finished job: %+v report %+v problem %q", detail.ImportJob, detail.Report, detail.Problem)
		}
		var list importJobsList
		decodeBody(request("GET", "/api/v1/import/jobs", operator, "", nil, 200), &list)
		if len(list.Items) != 1 || !list.Attachments || list.MaxUploadsBytes != importjob.MaxUploadsBytes {
			t.Fatalf("job list: %+v", list)
		}
		request("POST", "/api/v1/import/jobs/"+job.JobID.String()+"/resume", operator, "", nil, 409)
		request("POST", "/api/v1/import/jobs/"+job.JobID.String()+"/discard", operator, "", nil, 409)
		request("POST", "/api/v1/import/jobs/"+job.JobID.String()+"/rename", operator, "", nil, 404)
		request("GET", "/api/v1/import/jobs", editor, "", nil, 403)
		stop()
		<-done
		var older storage.ImportJob
		decodeBody(upload(operator, map[string]string{"wxr": wxr, "mapping": mapping}), &older)
		path = "/api/v1/import/jobs/" + older.JobID.String()
		request("POST", path+"/stop", operator, "", nil, 200)
		for range 20 {
			_, err := store.CreateImportJob(ctx, site, storage.ImportJob{JobID: uuid.New(), ActorID: older.ActorID, HostID: host, SourceName: "new.xml"})
			must(err)
		}
		var first, rest importJobsList
		decodeBody(request("GET", "/api/v1/import/jobs", operator, "", nil, 200), &first)
		if len(first.Items) != 20 || first.Next != first.Items[19].JobID {
			t.Fatal("missing history cursor")
		}
		decodeBody(request("GET", "/api/v1/import/jobs?after="+first.Next.String(), operator, "", nil, 200), &rest)
		if len(rest.Items) != 2 || rest.Items[0].JobID != older.JobID || rest.Items[0].State != storage.ImportStopped || rest.Next != uuid.Nil {
			t.Fatalf("older jobs: %+v", rest)
		}
		request("POST", path+"/discard", operator, "", nil, 200)
		request("POST", path+"/resume", operator, "", nil, 409)
		request("POST", path+"/discard", operator, "", nil, 200)

		bare, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public})
		must(err)
		editorialAIRequest(t, &bare, origin)("GET", "/api/v1/import/jobs", operator, "", nil, 503)
	})
}
