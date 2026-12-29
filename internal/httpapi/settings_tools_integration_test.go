package httpapi

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestSettingsToolsHTTPContract covers the desk's Discussion settings,
// Redirects, Backups and WordPress import endpoints.
func TestSettingsToolsHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, kind := uuid.New(), uuid.New()
	host := site // the main garden of a site that was not installed
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "desk", Key: "post", Label: "Posts"}))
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
	actor, operator := login("tools-admin", access.Admin, "")
	editorID, editor := login("tools-editor", access.Editor, "en")
	backups := t.TempDir()
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin, BackupDir: backups})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	decodeBody := func(reply *httptest.ResponseRecorder, value any) {
		t.Helper()
		must(json.Unmarshal(reply.Body.Bytes(), value))
	}

	t.Run("operational settings recheck the authenticated session", func(t *testing.T) {
		const path = "/api/v1/settings/operations"
		const role = "custom:operations"
		_, err := store.SetSiteRole(ctx, site, role, "Operations", []string{"settings"}, 0)
		must(err)
		applied := 0
		api.onOperationalSettingsChanged = func(storage.OperationalSettings) { applied++ }
		defer func() { api.onOperationalSettingsChanged = nil }()
		for version, name := range []string{"revoked-session", "revoked-grant"} {
			_, token := login(name, role, "")
			principal, err := identity.Authenticate(ctx, site, token)
			must(err)
			body := map[string]any{"expected_version": version, "trace_retention_minutes": 15, "maintenance_mode": true}
			raw, err := json.Marshal(body)
			must(err)
			r := httptest.NewRequest("PUT", origin.String()+path, bytes.NewReader(raw))
			r.AddCookie(&http.Cookie{Name: api.cookie, Value: token})
			r.Header.Set("Content-Type", "application/json")
			// The middleware has authenticated this request, but its body has not been read yet.
			if version == 0 {
				digest, err := sessionDigest(token)
				must(err)
				must(store.RevokeUserSession(ctx, site, digest))
			} else {
				must(store.ChangeSiteUserGrant(ctx, site, name, storage.UserGrant{Role: string(access.Editor)}))
			}
			w := httptest.NewRecorder()
			api.saveOperationalSettings(w, r, principal)
			saved, err := store.ReadOperationalSettings(ctx, site)
			must(err)
			if w.Code != http.StatusUnauthorized || saved.Version != int64(version) || saved.MaintenanceMode || applied != version {
				t.Fatalf("revoked write returned %d, version %d, applied %d times", w.Code, saved.Version, applied)
			}
			body["maintenance_mode"] = false
			request("PUT", path, operator, "", body, 200)
			request("PUT", path, operator, "", body, 409)
			if applied != version+1 {
				t.Fatal("only committed changes should be applied")
			}
		}
	})

	t.Run("limits settings", func(t *testing.T) {
		const path = "/api/v1/settings/limits"
		request("GET", path, "", "", nil, 401)
		request("GET", path, editor, "", nil, 403)
		var view struct {
			Settings storage.LimitsSettings        `json:"settings"`
			Defaults storage.LimitsSettings        `json:"defaults"`
			Bounds   map[string]storage.LimitRange `json:"bounds"`
		}
		decodeBody(request("GET", path, operator, "", nil, 200), &view)
		if view.Settings.Version != 0 || view.Settings.MaxUploadMiB != storage.DefaultLimitsSettings().MaxUploadMiB || len(view.Bounds) < 50 {
			t.Fatalf("unexpected initial limits view: version=%d upload=%d bounds=%d", view.Settings.Version, view.Settings.MaxUploadMiB, len(view.Bounds))
		}

		// Non-operator forbidden on PUT; missing/negative version or out-of-range/cross-field rejected with 422.
		updated := view.Defaults
		updated.MaxUploadMiB = 256
		updated.MCPMaxConcurrentCalls = 6
		bodyFor := func(ver any, cfg storage.LimitsSettings) map[string]any {
			raw, err := json.Marshal(cfg)
			must(err)
			var m map[string]any
			must(json.Unmarshal(raw, &m))
			delete(m, "version")
			if ver != nil {
				m["expected_version"] = ver
			}
			return m
		}
		request("PUT", path, editor, "", bodyFor(0, updated), 403)
		request("PUT", path, operator, "", bodyFor(nil, updated), 422)
		request("PUT", path, operator, "", bodyFor(-1, updated), 422)
		badRange := updated
		badRange.MaxUploadMiB = 0
		request("PUT", path, operator, "", bodyFor(0, badRange), 422)
		badCross := updated
		badCross.AgentInboxPerConnection = 200
		badCross.AgentInboxPerSite = 100
		request("PUT", path, operator, "", bodyFor(0, badCross), 422)

		var applied *storage.LimitsSettings
		api.onLimitsSettingsChanged = func(s storage.LimitsSettings) {
			cp := s
			applied = &cp
		}
		defer func() { api.onLimitsSettingsChanged = nil }()

		decodeBody(request("PUT", path, operator, "", bodyFor(0, updated), 200), &view)
		if view.Settings.Version != 1 || view.Settings.MaxUploadMiB != 256 || view.Settings.MCPMaxConcurrentCalls != 6 {
			t.Fatalf("unexpected saved limits: %+v", view.Settings)
		}
		if applied == nil || applied.Version != 1 || applied.MaxUploadMiB != 256 {
			t.Fatalf("onLimitsSettingsChanged not invoked with saved limits: %+v", applied)
		}
		// Stale expected_version conflicts with 409.
		request("PUT", path, operator, "", bodyFor(0, updated), 409)

		// Session endpoint exposes updated live limits to Desk.
		var session struct {
			Limits storage.LimitsSettings `json:"limits"`
		}
		decodeBody(request("GET", "/api/v1/session", editor, "", nil, 200), &session)
		if session.Limits.MaxUploadMiB != 256 || session.Limits.MCPMaxConcurrentCalls != 6 {
			t.Fatalf("session limits did not reflect saved settings: %+v", session.Limits)
		}
	})

	t.Run("discussion settings", func(t *testing.T) {
		const path = "/api/v1/site/discussion"
		request("GET", path, "", "", nil, 401)
		request("GET", path, editor, "", nil, 403)
		var policy storage.DiscussionRatePolicy
		initial := request("GET", path, operator, "", nil, 200)
		decodeBody(initial, &policy)
		if initial.Header().Get("ETag") != versionTag(0) || policy.Version != 0 || policy.ClientLimit != 5 || policy.SiteLimit != 120 {
			t.Fatalf("unexpected default policy %+v", policy)
		}
		request("PUT", path, editor, versionTag(0), map[string]int{"client_limit": 8, "site_limit": 180}, 403)
		request("PUT", path, operator, "", map[string]int{"client_limit": 8, "site_limit": 180}, 428)
		request("PUT", path, operator, versionTag(0), map[string]any{"client_limit": 8, "site_limit": 180, "window": 10}, 400)
		for _, limits := range []map[string]int{{"client_limit": 0, "site_limit": 10}, {"client_limit": 256, "site_limit": 300},
			{"client_limit": 10, "site_limit": 9}, {"client_limit": 10, "site_limit": 100001}} {
			request("PUT", path, operator, versionTag(0), limits, 422)
		}
		saved := request("PUT", path, operator, versionTag(0), map[string]int{"client_limit": 8, "site_limit": 180}, 200)
		decodeBody(saved, &policy)
		if saved.Header().Get("ETag") != versionTag(1) || policy != (storage.DiscussionRatePolicy{ClientLimit: 8, SiteLimit: 180, Version: 1}) {
			t.Fatalf("unexpected saved policy %+v", policy)
		}
		stale := request("PUT", path, operator, versionTag(0), map[string]int{"client_limit": 9, "site_limit": 180}, 409)
		if stale.Header().Get("ETag") != versionTag(1) {
			t.Fatal("a stale save must report the current version")
		}
	})

	t.Run("redirects", func(t *testing.T) {
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Slug: "guide", Title: "Seed guide", Body: json.RawMessage(`[]`)})
		must(err)
		change := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: host, Revision: draft.Revision, Path: "/en/guide", Visibility: "public"})
		must(err)
		change.ExpectedVersion++
		for _, path := range []string{"/old-guide", "/en/2019/guide", "/en/seeds"} {
			change.ExpectedVersion, err = store.SetArticleRedirect(ctx, change, host, path, 301)
			must(err)
		}
		request("GET", "/api/v1/redirects", editor, "", nil, 403)
		for _, query := range []string{"?limit=0", "?limit=101", "?after=old-guide", "?q=a&q=b", "?view=all", "?q=" + strings.Repeat("a", 257)} {
			request("GET", "/api/v1/redirects"+query, operator, "", nil, 400)
		}
		list := func(query string) (page storage.SiteRedirectPage) {
			t.Helper()
			decodeBody(request("GET", "/api/v1/redirects"+query, operator, "", nil, 200), &page)
			return page
		}
		page := list("?limit=2")
		if len(page.Items) != 2 || page.Items[0].Path != "/en/2019/guide" || page.Next != "/en/seeds" ||
			page.Items[0].Title != "Seed guide" || page.Items[0].TargetPath != "/en/guide" || page.Items[0].Version != change.ExpectedVersion {
			t.Fatalf("unexpected first page %+v", page)
		}
		page = list("?after=" + url.QueryEscape(page.Next))
		if len(page.Items) != 1 || page.Items[0].Path != "/old-guide" || page.Next != "" {
			t.Fatalf("unexpected last page %+v", page)
		}
		page = list("?q=2019")
		if len(page.Items) != 1 || page.Items[0].Path != "/en/2019/guide" {
			t.Fatalf("unexpected search %+v", page)
		}

		const patterns = "/api/v1/redirects/patterns"
		request("GET", patterns, editor, "", nil, 403)
		var listing struct {
			Enabled bool                      `json:"enabled"`
			Items   []storage.PatternRedirect `json:"items"`
		}
		decodeBody(request("GET", patterns, operator, "", nil, 200), &listing)
		if listing.Enabled || len(listing.Items) != 0 {
			t.Fatalf("unexpected empty pattern listing %+v", listing)
		}
		rule := map[string]any{"source": "/en/old/*", "target": "/en/new/*", "status": 301, "expected_version": 0}
		request("PUT", patterns, editor, "", rule, 403)
		// A pattern stays within one language of the host: /uk/ belongs to Ukrainian once it is a site language.
		if _, err := store.SetReadingSettings(ctx, site, host, 0, storage.ReadingSettings{DefaultLocale: "en",
			Locales: []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}}}); err != nil {
			t.Fatal(err)
		}
		request("PUT", patterns, operator, "", map[string]any{"source": "/en/old/*", "target": "/uk/new/*", "status": 301, "expected_version": 0}, 422)
		request("PUT", patterns, operator, "", map[string]any{"source": "/en/old/*", "target": "/en/new/*", "status": 303, "expected_version": 0}, 422)
		var saved storage.PatternRedirect
		decodeBody(request("PUT", patterns, operator, "", rule, 200), &saved)
		if saved != (storage.PatternRedirect{Source: "/en/old/*", Target: "/en/new/*", Status: 301, Version: 1}) {
			t.Fatalf("unexpected rule %+v", saved)
		}
		request("PUT", patterns, operator, "", rule, 409)
		decodeBody(request("GET", patterns, operator, "", nil, 200), &listing)
		if len(listing.Items) != 1 || listing.Items[0] != saved {
			t.Fatalf("unexpected pattern listing %+v", listing)
		}
		request("DELETE", patterns, operator, "", map[string]any{"source": "/en/old/*", "expected_version": 0}, 422)
		request("DELETE", patterns, operator, "", map[string]any{"source": "/en/old/*", "expected_version": 5}, 409)
		request("DELETE", patterns, operator, "", map[string]any{"source": "/en/old/*", "expected_version": 1}, 204)
	})

	t.Run("audit export and job history", func(t *testing.T) {
		request("GET", "/api/v1/audit.csv", editor, "", nil, 403)
		export := request("GET", "/api/v1/audit.csv?action=content.published", operator, "", nil, 200)
		rows, err := csv.NewReader(export.Body).ReadAll()
		must(err)
		if len(rows) != 2 || rows[1][1] != "content.published" || export.Header().Get("Content-Length") == "" {
			t.Fatalf("unexpected filtered CSV rows %d", len(rows))
		}
		for range 2 {
			_, _, err := store.EnqueueJob(ctx, storage.BackgroundJobInput{SiteID: site, Queue: "default", JobType: "acme.sync", MaxAttempts: 1})
			must(err)
		}
		const audit = "/api/v1/audit?action=content.redirect_set&limit=2"
		var recent, last storage.HistoryPage[storage.AuditFeedEntry]
		decodeBody(request("GET", audit, operator, "", nil, 200), &recent)
		decodeBody(request("GET", audit+"&before="+url.QueryEscape(recent.Next), operator, "", nil, 200), &last)
		if len(recent.Items) != 2 || recent.Next == "" || len(last.Items) != 1 || last.Next != "" || last.Items[0].Action != "content.redirect_set" || last.Items[0].AuditID == recent.Items[1].AuditID {
			t.Fatal("unexpected filtered audit pages")
		}
		path := "/api/v1/queue/jobs?job_type=acme.sync&limit=1"
		var first, second storage.HistoryPage[storage.BackgroundJob]
		decodeBody(request("GET", path, operator, "", nil, 200), &first)
		decodeBody(request("GET", path+"&before="+url.QueryEscape(first.Next), operator, "", nil, 200), &second)
		if len(first.Items) != 1 || first.Next == "" || len(second.Items) != 1 || second.Next != "" || first.Items[0].JobID == second.Items[0].JobID {
			t.Fatal("queue pagination lost an entry")
		}
	})

	t.Run("redirect and permanent deletion reports", func(t *testing.T) {
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Slug: "audit", Title: "Audit", Body: json.RawMessage("[]")})
		must(err)
		change := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: host, Revision: draft.Revision, Path: "/en/audit", Visibility: "public"})
		must(err)
		change.ExpectedVersion++
		for _, alias := range []string{"/one", "/two"} {
			change.ExpectedVersion, err = store.SetArticleRedirect(ctx, change, host, alias, 301)
			must(err)
		}
		change.ActorID = editorID
		change.ExpectedVersion, err = store.SetArticleRedirect(ctx, change, host, "/one", 308)
		must(err)
		change.ActorID = actor
		change.ExpectedVersion, err = store.SetArticleRedirect(ctx, change, host, "/two", 0)
		must(err)
		reports := func(action string) ([]storage.AuditFeedEntry, [][]string) {
			t.Helper()
			var page storage.HistoryPage[storage.AuditFeedEntry]
			decodeBody(request("GET", "/api/v1/audit?action="+action, operator, "", nil, 200), &page)
			rows, err := csv.NewReader(request("GET", "/api/v1/audit.csv?action="+action, operator, "", nil, 200).Body).ReadAll()
			must(err)
			if len(rows) != len(page.Items)+1 {
				t.Fatal("audit report count mismatch")
			}
			for i, e := range page.Items {
				row := rows[i+1]
				if (action != "all" && e.Action != action) || row[1] != e.Action || row[7] != e.AuditID.String() || row[3] != e.ActorID.String() || row[0] != e.CreatedAt.UTC().Format(time.RFC3339Nano) {
					t.Fatalf("audit report mismatch %+v %v", e, row)
				}
			}
			return page.Items, rows[1:]
		}
		for _, want := range []struct {
			action, path string
			editor       uuid.UUID
			status       int
		}{
			{"content.redirect_set", "/one", editorID, 308}, {"content.redirect_removed", "/two", actor, 0},
		} {
			events, rows := reports(want.action)
			found := 0
			for i, e := range events {
				if e.ContentID != draft.ContentID || e.ActorID != want.editor {
					continue
				}
				found++
				d := e.Redirect
				row := rows[i]
				if d == nil || d.HostID != host || d.Path != want.path || d.OldStatus != 301 || d.NewStatus != want.status || e.Revision != draft.Revision ||
					row[8] != host.String() || row[9] != want.path || row[10] != "301" || row[11] != strconv.Itoa(want.status) {
					t.Fatalf("redirect details %+v %v", d, row)
				}
			}
			if found != 1 {
				t.Fatalf("matched %d %s events", found, want.action)
			}
		}
		status, err := store.Trash(ctx, change)
		must(err)
		purge, err := store.PurgeTrashedContent(ctx, storage.PurgeContentInput{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version})
		must(err)
		for _, action := range []string{"all", "content.purged"} {
			events, rows := reports(action)
			found := 0
			for i, e := range events {
				if e.ContentID != draft.ContentID {
					continue
				}
				found++
				if e.Action != "content.purged" || e.ActorID != actor || !e.CreatedAt.Equal(purge.PurgedAt) || e.PurgedRevisions == nil || *e.PurgedRevisions != purge.Revisions ||
					e.PurgedAuditEntries == nil || *e.PurgedAuditEntries != purge.AuditEntries || rows[i][12] != strconv.FormatInt(purge.Revisions, 10) || rows[i][13] != strconv.FormatInt(purge.AuditEntries, 10) {
					t.Fatalf("purge report mismatch %+v %v", e, rows[i])
				}
			}
			if found != 1 {
				t.Fatalf("found %d events after deletion", found)
			}
		}
	})

	t.Run("bulk queue filters", func(t *testing.T) {
		request("PUT", "/api/v1/queue/controls/bulk", operator, "", map[string]bool{"paused": true}, 200)
		for _, stream := range []bool{false, true} {
			post := func(action, body string, status int) map[string]int {
				t.Helper()
				req := httptest.NewRequest("POST", origin.String()+"/api/v1/queue/jobs/"+action, strings.NewReader(body))
				if stream {
					req.ContentLength = -1
				}
				req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: operator})
				req.Header.Set("Origin", origin.String())
				if body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				res := httptest.NewRecorder()
				api.ServeHTTP(res, req)
				if res.Code != status {
					t.Fatalf("stream=%v %s = %d: %s", stream, action, res.Code, res.Body)
				}
				var counts map[string]int
				if status == 200 {
					decodeBody(res, &counts)
				}
				return counts
			}
			enqueue := func(queue string) uuid.UUID {
				job, _, err := store.EnqueueJob(ctx, storage.BackgroundJobInput{SiteID: site, Queue: queue, JobType: "acme.retry"})
				must(err)
				return job.JobID
			}
			literal, webhook, retired := enqueue("all"), enqueue("webhooks"), enqueue("webhooks")
			for _, id := range []uuid.UUID{literal, webhook, retired} {
				updateExternalEditorialFixture(t, "UPDATE background_jobs SET state='exhausted' WHERE job_id=", id)
			}
			var exact storage.HistoryPage[storage.BackgroundJob]
			decodeBody(request("GET", "/api/v1/queue/jobs?queue=all&exact_queue=true&state=exhausted", operator, "", nil, 200), &exact)
			if len(exact.Items) != 1 || exact.Items[0].JobID != literal {
				t.Fatalf("literal queue returned %+v", exact)
			}
			post("retry-failed", `{"exact_queue":true}`, 422)
			if post("retry-failed", `{"queue":"all","exact_queue":true}`, 200)["retried"] != 1 {
				t.Fatal("literal all retry crossed queues")
			}
			request("POST", "/api/v1/queue/jobs/"+retired.String()+"/cancel", operator, "", nil, 200)
			if post("retry-failed", `{"queue":"all"}`, 200)["retried"] != 1 {
				t.Fatal("wildcard retry must skip canceled jobs")
			}
			for id, state := range map[uuid.UUID]string{literal: "ready", webhook: "ready", retired: "canceled"} {
				detail, err := store.GetBackgroundJobDetail(ctx, site, id)
				must(err)
				if detail.Job.State != state {
					t.Fatalf("expected %s, got %s", state, detail.Job.State)
				}
			}
			blocked := enqueue("blocked")
			updateExternalEditorialFixture(t, "UPDATE background_jobs SET state='failed',last_error_code='module_activation_changed' WHERE job_id=", blocked)
			if result := post("retry-failed", `{"queue":"blocked"}`, 200); result["retried"] != 0 || result["skipped"] != 1 {
				t.Fatalf("blocked retry: %v", result)
			}
			request("POST", "/api/v1/queue/jobs/"+blocked.String()+"/cancel", operator, "", nil, 200)
			bulk := enqueue("bulk")
			updateExternalEditorialFixture(t, "UPDATE background_jobs SET state='exhausted' WHERE job_id=", bulk)
			updateExternalEditorialFixture(t, "UPDATE background_jobs SET state='failed' WHERE job_id=", enqueue("default"))
			updateExternalEditorialFixture(t, "UPDATE background_jobs SET state='completed',finished_at='2020-01-01 00:00:00' WHERE job_id=", enqueue("default"))

			post("retry-failed", "{", 400)
			post("purge", "{", 400)
			if post("retry-failed", `{"queue":"bulk"}`, 200)["retried"] != 1 || post("purge", `{"older_than_hours":24}`, 200)["deleted"] != 1 {
				t.Fatalf("stream=%v unexpected bulk scope", stream)
			}
			detail, err := store.GetBackgroundJobDetail(ctx, site, bulk)
			must(err)
			retried := post("retry-failed", "", 200)["retried"]
			deleted := post("purge", "", 200)["deleted"]
			// Both retired and blocked were canceled in this iteration.
			if detail.Job.State != "ready" || retried != 1 || deleted != 2 {
				t.Fatalf("stream=%v remaining jobs state=%s retried=%d deleted=%d", stream, detail.Job.State, retried, deleted)
			}
		}
	})

	t.Run("backups", func(t *testing.T) {
		request("GET", "/api/v1/backups", editor, "", nil, 403)
		request("GET", "/api/v1/backups?all=1", operator, "", nil, 400)
		write := func(name, body string) {
			t.Helper()
			must(os.MkdirAll(filepath.Join(backups, filepath.Dir(name)), 0o700))
			must(os.WriteFile(filepath.Join(backups, name), []byte(body), 0o600))
		}
		write("library-1/manifest.json", `{"version":1,"site_id":"`+site.String()+`","engine":"postgres","created_at":"2026-11-28T02:00:00Z",`+
			`"modules":[],"inventory":{"path":"files.ndjson","size":42,"sha256":"`+strings.Repeat("c", 64)+`"}}`)
		write("library-2/database.dump", "partial")
		var status backupStatus
		decodeBody(request("GET", "/api/v1/backups", operator, "", nil, 200), &status)
		if !status.Configured || !status.Available || status.Directory != backups || len(status.Items) != 2 {
			t.Fatalf("unexpected backup status %+v", status)
		}
		// Newest first: the unfinished bundle's folder time is newer than the manifest's.
		complete := status.Items[1]
		if complete.Name != "library-1" || complete.State != "complete" || !complete.ThisSite || complete.Engine != "postgres" ||
			complete.InventoryBytes != 42 || complete.CreatedAt == nil || status.Items[0].State != "incomplete" {
			t.Fatalf("unexpected backup entries %+v", status.Items)
		}
		for range backupListLimit {
			write(uuid.NewString()+"/database.dump", "partial")
		}
		var first, second backupStatus
		decodeBody(request("GET", "/api/v1/backups", operator, "", nil, 200), &first)
		decodeBody(request("GET", "/api/v1/backups?before="+url.QueryEscape(first.Next), operator, "", nil, 200), &second)
		if len(first.Items) != backupListLimit || first.Next == "" || first.LatestCompleteAt == nil || !first.LatestCompleteAt.Equal(*complete.CreatedAt) ||
			len(second.Items) != 2 || second.Next != "" || second.Items[1].Name != "library-1" {
			t.Fatalf("backup pages lost older bundles: %d + %d", len(first.Items), len(second.Items))
		}
		unconfigured, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
		must(err)
		decodeBody(editorialAIRequest(t, &unconfigured, origin)("GET", "/api/v1/backups", operator, "", nil, 200), &status)
		if status.Configured || status.Available || len(status.Items) != 0 {
			t.Fatalf("an unconfigured folder must report no backups: %+v", status)
		}
	})

	t.Run("wordpress import", func(t *testing.T) {
		const wxr = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:excerpt="http://wordpress.org/export/1.2/excerpt/" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:wp="http://wordpress.org/export/1.2/">
<channel><title>Fixture</title><wp:wxr_version>1.2</wp:wxr_version>
<item><title>Imported note</title><dc:creator>fixture</dc:creator><wp:post_id>7</wp:post_id><wp:post_date_gmt>2026-01-02 10:00:00</wp:post_date_gmt><wp:post_name>imported-note</wp:post_name><wp:post_type>post</wp:post_type><wp:status>draft</wp:status><content:encoded><![CDATA[<p>Hello from WordPress.</p>]]></content:encoded></item>
</channel></rss>`
		mapping := `{"source_key":"desk-import","types":{"post":{"type_id":"` + kind.String() + `","locale":"en"}}}`
		upload := func(path, token, originHeader string, parts map[string]string) *httptest.ResponseRecorder {
			t.Helper()
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			for _, name := range []string{"wxr", "acf", "mapping", "publish", "extra"} {
				if value, ok := parts[name]; ok {
					field, err := form.CreateFormFile(name, name+".dat")
					must(err)
					_, err = field.Write([]byte(value))
					must(err)
				}
			}
			must(form.Close())
			req := httptest.NewRequest(http.MethodPost, origin.String()+path, &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			req.Header.Set("Origin", originHeader)
			if token != "" {
				req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
			}
			reply := httptest.NewRecorder()
			api.ServeHTTP(reply, req)
			return reply
		}
		const inventory = "/api/v1/import/wordpress/inventory"
		const apply = "/api/v1/import/wordpress/apply"
		for _, tc := range []struct {
			path, token, origin string
			parts               map[string]string
			code                int
		}{
			{inventory, operator, "https://foreign.example", map[string]string{"wxr": wxr}, 403},
			{inventory, "", origin.String(), map[string]string{"wxr": wxr}, 401},
			{inventory, editor, origin.String(), map[string]string{"wxr": wxr}, 403},
			{inventory, operator, origin.String(), map[string]string{}, 422},
			{inventory, operator, origin.String(), map[string]string{"wxr": wxr, "extra": "x"}, 400},
			{inventory, operator, origin.String(), map[string]string{"wxr": wxr, "publish": "true"}, 400},
			{inventory, operator, origin.String(), map[string]string{"wxr": wxr, "mapping": `{"source_key":""}`}, 422},
			{inventory, operator, origin.String(), map[string]string{"wxr": "<rss>"}, 422},
			{apply, operator, origin.String(), map[string]string{"wxr": wxr}, 422},
			{apply, operator, origin.String(), map[string]string{"wxr": wxr, "mapping": mapping, "publish": "yes"}, 400},
		} {
			if reply := upload(tc.path, tc.token, tc.origin, tc.parts); reply.Code != tc.code {
				t.Fatalf("%s with %v = %d, want %d: %s", tc.path, tc.parts, reply.Code, tc.code, reply.Body)
			}
		}
		checked := upload(inventory, operator, origin.String(), map[string]string{"wxr": wxr, "mapping": mapping})
		var result struct {
			Inventory struct {
				Items int            `json:"items"`
				Types map[string]int `json:"types"`
			} `json:"inventory"`
			Problem string `json:"problem"`
		}
		decodeBody(checked, &result)
		if checked.Code != 200 || result.Inventory.Items != 1 || result.Inventory.Types["post"] != 1 || result.Problem != "" {
			t.Fatalf("unexpected inventory %d %s", checked.Code, checked.Body)
		}
		run := func() map[string]any {
			t.Helper()
			reply := upload(apply, operator, origin.String(), map[string]string{"wxr": wxr, "mapping": mapping, "publish": "false"})
			if reply.Code != 200 || !strings.HasPrefix(reply.Header().Get("Content-Type"), "application/x-ndjson") {
				t.Fatalf("apply = %d %s", reply.Code, reply.Body)
			}
			var last map[string]any
			lines := bufio.NewScanner(bytes.NewReader(reply.Body.Bytes()))
			lines.Buffer(make([]byte, 1<<20), 1<<24)
			count := 0
			for lines.Scan() {
				count++
				must(json.Unmarshal(lines.Bytes(), &last))
			}
			if count < 2 || last["type"] != "report" {
				t.Fatalf("unexpected import stream %s", reply.Body)
			}
			return last
		}
		first := run()
		outcomes := first["report"].(map[string]any)["outcomes"].(map[string]any)
		if outcomes["created"] != float64(1) || first["items"] != float64(1) || first["unreconciled"] != nil {
			t.Fatalf("unexpected first import %v", first)
		}
		replay := run()
		if replay["report"].(map[string]any)["outcomes"].(map[string]any)["unchanged"] != float64(1) {
			t.Fatalf("a replay must resume without duplicates: %v", replay)
		}
	})
}

func TestAuditCSVSubsecondTimes(t *testing.T) {
	for _, ns := range []int{123456000, 123457000} {
		entry := storage.AuditFeedEntry{CreatedAt: time.Unix(123, int64(ns)).UTC()}
		data, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		var feed struct {
			CreatedAt string `json:"created_at"`
		}
		if err := json.Unmarshal(data, &feed); err != nil {
			t.Fatal(err)
		}
		if got := auditCSVRow(entry)[0]; got != feed.CreatedAt {
			t.Fatalf("CSV %q, feed %q", got, feed.CreatedAt)
		}
	}
}
