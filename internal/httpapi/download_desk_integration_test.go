package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestDownloadDeskHTTPContract covers the Downloads desk endpoints: operator-only access,
// list filters and counts, create, detail, version binding, grants, password, daily
// statistics, the log with its CSV export, and that no token, digest or account leaks.
func TestDownloadDeskHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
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
	_, operator := login("downloads-admin", access.Admin, "")
	_, editor := login("downloads-editor", access.Editor, "")
	_, scoped := login("downloads-translator", access.Translator, "uk")
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	register := func(name string) storage.PrivateFileVersion {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Checksum: digest(name), Size: 2048, ContentType: "application/pdf", Name: name})
		must(err)
		return version
	}
	guide, guideV2 := register("field-guide.pdf"), register("field-guide-v2.pdf")
	main, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Label: "Main field guide", Versions: []uuid.UUID{guide.ID}, Quota: 5, DownloadLimit: 2})
	must(err)
	token := digest("token")
	grant, err := store.IssueDownloadGrant(ctx, site, main, guide.ID, digest("request"), token, time.Hour)
	must(err)
	asset, err := store.AuthorizeDownload(ctx, site, grant.ID, token, "GET", false)
	must(err)
	must(store.AdmitDownloadTransfer(ctx, site, grant.ID, asset.AuditID, token, 200))
	must(store.RecordDownloadResult(ctx, site, asset.AuditID, 200, 2048))
	secrets := []string{token, digest("request"), "token_digest", "request_digest", "account_id", "verifier", "signing_key"}
	safe := func(raw []byte) {
		t.Helper()
		for _, secret := range secrets {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("a Downloads response leaked %q", secret)
			}
		}
	}
	read := func(reply *httptest.ResponseRecorder, value any) {
		t.Helper()
		safe(reply.Body.Bytes())
		must(json.Unmarshal(reply.Body.Bytes(), value))
	}
	pack := "/api/v1/downloads/packages/" + main.String()

	// Only an unrestricted operator reaches any of them.
	for _, endpoint := range []struct{ method, path string }{
		{"GET", "/api/v1/downloads/packages"}, {"POST", "/api/v1/downloads/packages"}, {"GET", "/api/v1/downloads/packages/counts"},
		{"GET", pack}, {"POST", pack + "/files"}, {"POST", pack + "/revoke"}, {"GET", pack + "/grants"}, {"GET", pack + "/password"},
		{"PUT", pack + "/password"}, {"GET", pack + "/statistics/daily"}, {"POST", "/api/v1/downloads/grants/" + grant.ID.String() + "/revoke"},
		{"GET", "/api/v1/downloads/log"}, {"GET", "/api/v1/downloads/log.csv"},
	} {
		request(endpoint.method, endpoint.path, "", "", nil, 401)
		request(endpoint.method, endpoint.path, editor, "", nil, 403)
		request(endpoint.method, endpoint.path, scoped, "", nil, 403)
	}

	// Create: versions, terms, limits and a future expiry; past expiries, unknown versions and members are refused.
	expires := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	var created struct {
		ID uuid.UUID `json:"package_id"`
	}
	reply := request("POST", "/api/v1/downloads/packages", operator, "", map[string]any{"label": "=Formula label", "version_ids": []uuid.UUID{guideV2.ID},
		"terms": "Keep it to yourself.", "quota": 3, "download_limit": 1, "expires_at": expires}, 201)
	read(reply, &created)
	if reply.Header().Get("Location") != "/api/v1/downloads/packages/"+created.ID.String() {
		t.Fatal("create did not point at the new package")
	}
	request("POST", "/api/v1/downloads/packages", operator, "", map[string]any{"label": "Past", "version_ids": []uuid.UUID{guide.ID}, "expires_at": time.Now().Add(-time.Hour)}, 422)
	request("POST", "/api/v1/downloads/packages", operator, "", map[string]any{"label": "Unknown", "version_ids": []uuid.UUID{uuid.New()}}, 404)
	request("POST", "/api/v1/downloads/packages", operator, "", map[string]any{"label": "Extra", "version_ids": []uuid.UUID{guide.ID}, "grant_quota": 1}, 400)

	// List: filters, newest first, totals and the creation time of time-ordered IDs.
	var page storage.DownloadPackagePage
	read(request("GET", "/api/v1/downloads/packages?order=newest&status=active", operator, "", nil, 200), &page)
	if len(page.Items) != 2 || page.Items[0].PackageID != created.ID || page.Items[1].PackageID != main ||
		page.Items[1].Transfers != 1 || page.Items[1].VersionCount != 1 || page.Items[1].CreatedAt == nil || !page.Items[0].TermsRequired {
		t.Fatalf("active newest page %+v", page)
	}
	read(request("GET", "/api/v1/downloads/packages?s=formula", operator, "", nil, 200), &page)
	if len(page.Items) != 1 || page.Items[0].PackageID != created.ID {
		t.Fatalf("search page %+v", page)
	}
	for _, query := range []string{"?status=draft", "?order=up", "?s=", "?status=active&status=revoked", "?sort=label"} {
		request("GET", "/api/v1/downloads/packages"+query, operator, "", nil, 400)
	}
	var counts storage.DownloadPackageCounts
	read(request("GET", "/api/v1/downloads/packages/counts", operator, "", nil, 200), &counts)
	if counts != (storage.DownloadPackageCounts{All: 2, Active: 2}) {
		t.Fatalf("counts %+v", counts)
	}

	// Detail and binding another version.
	var detail storage.DownloadPackageDetail
	read(request("GET", pack, operator, "", nil, 200), &detail)
	if len(detail.Versions) != 1 || detail.Versions[0].Name != "field-guide.pdf" || detail.Versions[0].Checksum != guide.Checksum || detail.Versions[0].Transfers != 1 {
		t.Fatalf("detail %+v", detail)
	}
	read(request("POST", pack+"/files", operator, "", map[string]uuid.UUID{"version_id": guideV2.ID}, 200), &detail)
	if len(detail.Versions) != 2 || detail.VersionCount != 2 {
		t.Fatalf("detail after binding %+v", detail)
	}
	request("POST", pack+"/files", operator, "", map[string]uuid.UUID{"version_id": guideV2.ID}, 200)
	request("POST", pack+"/files", operator, "", map[string]uuid.UUID{"version_id": uuid.New()}, 404)
	request("POST", pack+"/files", operator, "", map[string]string{"version_id": ""}, 400)
	request("GET", "/api/v1/downloads/packages/"+uuid.NewString(), operator, "", nil, 404)

	// Grants: the issued grant with its usage, revocable once.
	var grants storage.DownloadGrantPage
	read(request("GET", pack+"/grants?limit=1", operator, "", nil, 200), &grants)
	if len(grants.Items) != 1 || grants.Items[0].GrantID != grant.ID || grants.Items[0].DownloadsUsed != 1 || grants.Items[0].DownloadLimit != 2 || grants.Items[0].AccountBound {
		t.Fatalf("grants %+v", grants)
	}
	request("GET", pack+"/grants?before=not-a-uuid", operator, "", nil, 400)
	request("GET", pack+"/grants?limit=101", operator, "", nil, 400)
	request("POST", "/api/v1/downloads/grants/"+grant.ID.String()+"/revoke", operator, "", nil, 204)
	request("POST", "/api/v1/downloads/grants/"+grant.ID.String()+"/revoke", operator, "", nil, 204)
	request("POST", "/api/v1/downloads/grants/"+uuid.NewString()+"/revoke", operator, "", nil, 404)
	if _, err := store.AuthorizeDownload(ctx, site, grant.ID, token, "GET", false); err == nil {
		t.Fatal("a revoked grant still authorized a download")
	}

	// Password: If-Match required, at least 15 characters, stale versions get the current state.
	var password storage.DownloadPackagePasswordStatus
	reply = request("GET", pack+"/password", operator, "", nil, 200)
	read(reply, &password)
	if reply.Header().Get("ETag") != versionTag(0) || password.Enabled {
		t.Fatalf("initial password %+v", password)
	}
	request("PUT", pack+"/password", operator, "", map[string]string{"password": "a long reader password"}, 428)
	request("PUT", pack+"/password", operator, versionTag(0), map[string]string{"password": "short"}, 422)
	request("PUT", pack+"/password", operator, versionTag(0), map[string]any{"password": "a long reader password", "clear": true}, 400)
	read(request("PUT", pack+"/password", operator, versionTag(0), map[string]string{"password": "a long reader password"}, 200), &password)
	if !password.Enabled || password.Version != 1 {
		t.Fatalf("saved password %+v", password)
	}
	stale := request("PUT", pack+"/password", operator, versionTag(0), map[string]bool{"clear": true}, 412)
	read(stale, &password)
	if stale.Header().Get("ETag") != versionTag(1) || !password.Enabled {
		t.Fatalf("stale password reply %+v", password)
	}
	read(request("PUT", pack+"/password", operator, versionTag(1), map[string]bool{"clear": true}, 200), &password)
	if password.Enabled || password.Version != 2 {
		t.Fatalf("cleared password %+v", password)
	}

	// Daily statistics: seven whole UTC days by default, today holding the transfer.
	var daily storage.DownloadDailyStatistics
	read(request("GET", pack+"/statistics/daily", operator, "", nil, 200), &daily)
	today := time.Now().UTC().Format(time.DateOnly)
	if len(daily.Days) != 7 || daily.Days[6].Day != today || daily.Days[6].Transfers != 1 || daily.Days[6].Bytes != 2048 {
		t.Fatalf("daily %+v", daily)
	}
	request("GET", pack+"/statistics/daily?from=2026-01-01T00:00:00Z", operator, "", nil, 400)

	// Revoking closes the package for new versions and appears in the log.
	request("POST", "/api/v1/downloads/packages/"+created.ID.String()+"/revoke", operator, "", nil, 204)
	request("POST", "/api/v1/downloads/packages/"+created.ID.String()+"/files", operator, "", map[string]uuid.UUID{"version_id": guide.ID}, 409)

	// Log: filters and cursor pages; the export writes the same entries as CSV.
	var log storage.DownloadLogPage
	read(request("GET", "/api/v1/downloads/log", operator, "", nil, 200), &log)
	events := map[string]int{}
	for _, entry := range log.Items {
		events[entry.Event]++
	}
	if events["grant_issued"] != 1 || events["get"] != 1 || events["grant_revoked"] != 1 || events["package_revoked"] != 1 || len(log.Items) != 4 {
		t.Fatalf("log events %v", events)
	}
	read(request("GET", "/api/v1/downloads/log?limit=1&event=get&package="+main.String(), operator, "", nil, 200), &log)
	if len(log.Items) != 1 || log.Next != "" || log.Items[0].StatusCode == nil || *log.Items[0].StatusCode != 200 || log.Items[0].FileName != "field-guide.pdf" {
		t.Fatalf("filtered log %+v", log)
	}
	read(request("GET", "/api/v1/downloads/log?limit=1", operator, "", nil, 200), &log)
	cursor := log.Next
	read(request("GET", "/api/v1/downloads/log?limit=1&before="+url.QueryEscape(cursor), operator, "", nil, 200), &log)
	if cursor == "" || len(log.Items) != 1 {
		t.Fatalf("second log page %+v", log)
	}
	for _, query := range []string{"?before=nope", "?event=delete", "?package=x", "?from=2026-01-01T00:00:00Z&until=2026-03-01T00:00:00Z", "?limit=0", "?other=1"} {
		request("GET", "/api/v1/downloads/log"+query, operator, "", nil, 400)
	}
	export := request("GET", "/api/v1/downloads/log.csv", operator, "", nil, 200)
	safe(export.Body.Bytes())
	if !strings.HasPrefix(export.Header().Get("Content-Type"), "text/csv") || !strings.Contains(export.Header().Get("Content-Disposition"), "pressprout-download-log.csv") {
		t.Fatal("export headers")
	}
	rows, err := csv.NewReader(bytes.NewReader(export.Body.Bytes())).ReadAll()
	must(err)
	if len(rows) != 5 || strings.Join(rows[0], ",") != "occurred_at,package_id,label,event,range_requested,status_code,bytes_written,grant_id,version_id,file_name" {
		t.Fatalf("export rows %q", rows)
	}
	var formula bool
	for _, row := range rows[1:] {
		formula = formula || row[2] == "'=Formula label"
		if row[2] == "=Formula label" {
			t.Fatal("a label starting like a formula was exported as one")
		}
	}
	if !formula {
		t.Fatalf("export lost the revoked package %q", rows)
	}
	request("GET", "/api/v1/downloads/log.csv?limit=1", operator, "", nil, 400)
}
