package app

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestDownloadStatisticsHTTPAndCLIContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("download statistics require a disposable database")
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
	t.Cleanup(func() { _ = store.Close() })
	site, foreign := uuid.New(), uuid.New()
	work, private := t.TempDir(), t.TempDir()
	write := func(name string, content []byte) string {
		t.Helper()
		path := filepath.Join(work, name)
		must(os.WriteFile(path, content, 0600))
		return path
	}
	credential := write("database.dsn", []byte(dsn))
	key := write("download.key", bytes.Repeat([]byte{19}, 32))
	payload := []byte("synthetic download statistics payload\n")
	input := write("protected-sample.txt", payload)
	cli := func(siteID uuid.UUID, args ...string) ([]byte, error) {
		t.Helper()
		prefix := []string{"pressprout", "--engine", string(engine), "--dsn-file", credential, "download", args[0], "--site-id", siteID.String()}
		var output bytes.Buffer
		err := Run(ctx, append(prefix, args[1:]...), &output)
		return output.Bytes(), err
	}
	run := func(siteID uuid.UUID, result any, args ...string) []byte {
		t.Helper()
		raw, err := cli(siteID, args...)
		must(err)
		must(json.Unmarshal(raw, result))
		return raw
	}
	register := func(siteID uuid.UUID, label string) (storage.PrivateFileVersion, uuid.UUID) {
		t.Helper()
		var file storage.PrivateFileVersion
		run(siteID, &file, "import", "--file", input, "--private-files-dir", private)
		var pack struct {
			ID uuid.UUID `json:"package_id"`
		}
		run(siteID, &pack, "package", "--version-id", file.ID.String(), "--label", label, "--quota", "3")
		return file, pack.ID
	}
	file, pack := register(site, "Main synthetic package")
	otherFile, otherPack := register(site, "Second synthetic package")
	_, foreignPack := register(foreign, "Foreign synthetic package")
	garden, err := store.MainGarden(ctx, site)
	must(err)
	host := garden.GardenID
	type capability struct {
		grant storage.DownloadGrant
		token string
	}
	grant := func(pack, version uuid.UUID, suffix string) capability {
		t.Helper()
		tokenFile := filepath.Join(work, suffix+".token")
		var data storage.DownloadGrant
		run(site, &data, "grant", "--package-id", pack.String(), "--version-id", version.String(),
			"--grant-key-file", key, "--token-file", tokenFile, "--idempotency-key", "private-seed-"+suffix)
		raw, err := os.ReadFile(tokenFile)
		must(err)
		return capability{data, string(bytes.TrimSpace(raw))}
	}
	target := grant(pack, file.ID, "main")
	other := grant(otherPack, otherFile.ID, "other")
	identity := access.New(store)
	password := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "statistics-admin", password, access.Admin, "", true)
	must(err)
	_, err = identity.CreateUser(ctx, site, "statistics-editor", password, access.Editor, "", false)
	must(err)
	_, err = identity.CreateUser(ctx, site, "statistics-scoped", password, access.Translator, "uk", false)
	must(err)
	const admin, public = "https://statistics-desk.example", "https://statistics-public.example"
	handler, err := siteHandler(ctx, site, host, store, siteConfig{
		admin: admin, public: public, preview: "https://statistics-preview.example", privateFiles: private, themesDir: t.TempDir(),
	})
	must(err)
	signIn := func(name string) string {
		t.Helper()
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	adminSession := signIn("statistics-admin")
	editorSession, scopedSession := signIn("statistics-editor"), signIn("statistics-scoped")
	call := func(method, origin, path, session string, headers map[string]string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, nil)
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session})
		}
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("%s on %s returned HTTP %d, want %d", method, origin, response.Code, want)
		}
		return response
	}
	fetch := func(method string, cap capability, headers map[string]string, want int) *httptest.ResponseRecorder {
		t.Helper()
		if headers == nil {
			headers = make(map[string]string)
		}
		if cap.token != "" {
			headers["Authorization"] = "Bearer " + cap.token
		}
		return call(method, public, downloads.PathPrefix+cap.grant.ID.String(), "", headers, want)
	}
	full := fetch("GET", target, nil, 200)
	head := fetch("HEAD", target, nil, 200)
	partial := fetch("GET", target, map[string]string{"Range": "bytes=2-5"}, 206)
	cached := fetch("GET", target, map[string]string{"If-None-Match": full.Header().Get("ETag")}, 304)
	failed := fetch("GET", target, map[string]string{"Range": "bytes=1000-"}, 416)
	if !bytes.Equal(full.Body.Bytes(), payload) || !bytes.Equal(partial.Body.Bytes(), payload[2:6]) ||
		head.Body.Len() != 0 || cached.Body.Len() != 0 {
		t.Fatal("fixture did not exercise the intended download responses")
	}
	fetch("GET", other, nil, 200)
	wrong := target
	wrong.token = base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{23}, 32))
	fetch("GET", wrong, map[string]string{"Range": "bytes=2-5"}, 404)
	var revoked map[string]string
	run(site, &revoked, "revoke", "--grant-id", target.grant.ID.String())
	fetch("HEAD", target, nil, 404)

	const packages = "/api/v1/downloads/packages"
	endpoint := packages + "/" + pack.String() + "/statistics"
	termsEndpoint := packages + "/" + pack.String() + "/terms"
	for _, path := range []string{packages, endpoint, termsEndpoint} {
		call("GET", admin, path, "", nil, 401)
		call("GET", admin, path, editorSession, nil, 403)
		call("GET", admin, path, scopedSession, nil, 403)
	}
	call("GET", admin, packages+"/"+foreignPack.String()+"/statistics", adminSession, nil, 404)
	call("GET", admin, packages+"/"+foreignPack.String()+"/terms", adminSession, nil, 404)
	for _, query := range []string{"?version=-1", "?version=0&version=1", "?other=1", "?version=01"} {
		call("GET", admin, termsEndpoint+query, adminSession, nil, 400)
	}
	call("GET", admin, endpoint+"?from=not-a-date", adminSession, nil, 400)
	call("GET", admin, packages+"?limit=0", adminSession, nil, 400)
	call("GET", admin, packages+"?after=not-a-uuid", adminSession, nil, 400)
	if _, err := cli(foreign, "statistics", "--package-id", pack.String()); err == nil {
		t.Fatal("CLI returned statistics from another site")
	}

	safe := func(raw []byte) {
		t.Helper()
		for _, hidden := range []string{target.token, target.grant.ID.String(), other.token, other.grant.ID.String(),
			file.ID.String(), file.FileID.String(), file.Checksum, file.Name, "private-seed-main", "token_digest", "request_digest", "grant_id", "version_id"} {
			if bytes.Contains(raw, []byte(hidden)) {
				t.Fatal("report leaked sensitive file or grant data")
			}
		}
	}
	type packageItem struct {
		ID     uuid.UUID `json:"package_id"`
		Label  string    `json:"label"`
		Quota  int64     `json:"grant_quota"`
		Issued int64     `json:"grants_issued"`
	}
	type packagePage struct {
		Items []packageItem `json:"items"`
		Next  string        `json:"next"`
	}
	list := func(query string) packagePage {
		t.Helper()
		raw := call("GET", admin, packages+query, adminSession, nil, 200).Body.Bytes()
		safe(raw)
		var page packagePage
		must(json.Unmarshal(raw, &page))
		return page
	}
	first := list("?limit=1")
	if len(first.Items) != 1 || first.Next != first.Items[0].ID.String() {
		t.Fatal("first package page omitted its continuation")
	}
	second := list("?limit=1&after=" + first.Next)
	if len(second.Items) != 1 || second.Next != "" || second.Items[0].ID == first.Items[0].ID {
		t.Fatal("second package page repeated or omitted a package")
	}
	for _, item := range []packageItem{first.Items[0], second.Items[0]} {
		if !slices.Contains([]uuid.UUID{pack, otherPack}, item.ID) || item.Label == "" || item.Quota != 3 || item.Issued != 1 {
			t.Fatal("package discovery did not preserve site scope or package metadata")
		}
	}
	type metrics struct {
		Grants     int64 `json:"grants_issued"`
		Get        int64 `json:"get_requests"`
		Head       int64 `json:"head_requests"`
		Range      int64 `json:"range_requests"`
		Full       int64 `json:"full_responses"`
		Partial    int64 `json:"partial_responses"`
		NotChanged int64 `json:"not_modified"`
		Failed     int64 `json:"failed_responses"`
		Unfinished int64 `json:"unfinished_requests"`
		Bytes      int64 `json:"bytes_written"`
	}
	type report struct {
		ID    uuid.UUID `json:"package_id"`
		From  time.Time `json:"from"`
		Until time.Time `json:"until"`
		metrics
	}
	read := func(path string) report {
		t.Helper()
		raw := call("GET", admin, path, adminSession, nil, 200).Body.Bytes()
		safe(raw)
		var result report
		must(json.Unmarshal(raw, &result))
		return result
	}
	expected := metrics{Grants: 1, Get: 4, Head: 1, Range: 2, Full: 1, Partial: 1, NotChanged: 1, Failed: 1,
		Bytes: int64(full.Body.Len() + partial.Body.Len() + failed.Body.Len())}
	otherEndpoint := packages + "/" + otherPack.String() + "/statistics"
	otherExpected := metrics{Grants: 1, Get: 1, Full: 1, Bytes: int64(len(payload))}
	format := func(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }
	query := func(from, until time.Time) string {
		return "?" + url.Values{"from": {format(from)}, "until": {format(until)}}.Encode()
	}
	db := openDownloadStatisticsAudit(t, engine, dsn)
	// Cover all of the audit timestamps actually written by the CLI and HTTP,
	// even if the wall clock stepped between those operations.
	from, until := downloadStatisticsAuditWindow(t, db, engine, site, pack, otherPack)
	mainReport := read(endpoint + query(from, until))
	if mainReport.ID != pack || mainReport.metrics != expected {
		t.Fatalf("unexpected complete download metrics: %+v", mainReport)
	}
	secondReport := read(otherEndpoint + query(from, until))
	if secondReport.ID != otherPack || secondReport.metrics != otherExpected {
		t.Fatalf("package totals included a different package: %+v", secondReport)
	}

	// Control only the timestamps of the disposable fixture for the default
	// window. Simulate the first grant being written ahead of the report clock
	// while the second grant and all completed requests remain eligible.
	now := time.Now().UTC().Truncate(time.Microsecond)
	inside, ahead := now.Add(-time.Hour), now.Add(time.Hour)
	when := inside.Add(-time.Microsecond)
	placeDownloadStatisticsAudit(t, db, engine, site, pack, otherPack, inside, ahead, when)
	expected.Grants = 0
	byDefault := read(endpoint)
	if byDefault.ID != pack || byDefault.metrics != expected || byDefault.Until.Sub(byDefault.From) != 7*24*time.Hour {
		diagnoseDownloadStatisticsAudit(t, engine, dsn, pack)
		t.Fatalf("unexpected default download metrics: %+v", byDefault)
	}
	secondDefault := read(otherEndpoint)
	if secondDefault.ID != otherPack || secondDefault.metrics != otherExpected {
		t.Fatalf("default package totals omitted the eligible grant or included another package: %+v", secondDefault)
	}
	atStart := read(endpoint + query(when, when.Add(time.Microsecond)))
	if atStart.metrics != (metrics{Get: 1, Range: 1, Partial: 1, Bytes: int64(partial.Body.Len())}) {
		t.Fatalf("start boundary was not inclusive: %+v", atStart)
	}
	atEnd := read(endpoint + query(when.Add(-time.Hour), when))
	if atEnd.Partial != 0 || atEnd.Range != 0 {
		t.Fatalf("end boundary was not exclusive: %+v", atEnd)
	}
	call("GET", admin, endpoint+query(when.Add(-32*24*time.Hour), when), adminSession, nil, 400)
	var cliWindow report
	raw := run(site, &cliWindow, "statistics", "--package-id", pack.String(), "--from", format(when), "--until", format(when.Add(time.Microsecond)))
	safe(raw)
	if cliWindow.ID != atStart.ID || !cliWindow.From.Equal(atStart.From) || !cliWindow.Until.Equal(atStart.Until) || cliWindow.metrics != atStart.metrics {
		t.Fatal("CLI and HTTP did not agree about the same exact window")
	}
}

func openDownloadStatisticsAudit(t *testing.T, engine storage.Engine, dsn string) *sql.DB {
	t.Helper()
	driver := "pgx"
	if engine != storage.PostgreSQL {
		driver = "mysql"
		config, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatal("could not parse disposable DSN")
		}
		config.ParseTime = true
		config.Loc = time.UTC
		dsn = config.FormatDSN()
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal("could not open disposable audit connection")
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func downloadStatisticsAuditWindow(t *testing.T, db *sql.DB, engine storage.Engine, site, pack, otherPack uuid.UUID) (time.Time, time.Time) {
	t.Helper()
	query := "SELECT MIN(occurred_at),MAX(occurred_at) FROM download_audit WHERE site_id=$1 AND package_id IN ($2,$3)"
	args := []any{site.String(), pack.String(), otherPack.String()}
	if engine != storage.PostgreSQL {
		query = "SELECT MIN(occurred_at),MAX(occurred_at) FROM download_audit WHERE site_id=? AND package_id IN (?,?)"
		args = []any{site[:], pack[:], otherPack[:]}
	}
	var earliest, latest time.Time
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&earliest, &latest); err != nil {
		t.Fatal(err)
	}
	return earliest.UTC(), latest.UTC().Add(time.Microsecond)
}

func placeDownloadStatisticsAudit(t *testing.T, db *sql.DB, engine storage.Engine, site, pack, otherPack uuid.UUID,
	inside, ahead, partial time.Time) {
	t.Helper()
	all := "UPDATE download_audit SET occurred_at=$1 WHERE site_id=$2 AND package_id IN ($3,$4)"
	main := "UPDATE download_audit SET occurred_at=$1 WHERE site_id=$2 AND package_id=$3 AND "
	var siteKey, mainKey, otherKey any = site.String(), pack.String(), otherPack.String()
	if engine != storage.PostgreSQL {
		all = "UPDATE download_audit SET occurred_at=? WHERE site_id=? AND package_id IN (?,?)"
		main = "UPDATE download_audit SET occurred_at=? WHERE site_id=? AND package_id=? AND "
		siteKey, mainKey, otherKey = site[:], pack[:], otherPack[:]
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(all, inside, siteKey, mainKey, otherKey)
	exec(main+"event_name='grant_issued'", ahead, siteKey, mainKey)
	exec(main+"status_code=206", partial, siteKey, mainKey)
}

func diagnoseDownloadStatisticsAudit(t *testing.T, engine storage.Engine, dsn string, pack uuid.UUID) {
	t.Helper()
	db := openDownloadStatisticsAudit(t, engine, dsn)
	var databaseNow time.Time
	if err := db.QueryRowContext(t.Context(), "SELECT CURRENT_TIMESTAMP(6)").Scan(&databaseNow); err != nil {
		t.Logf("read audit database clock: %v", err)
	} else {
		t.Logf("audit database time %s, application time %s", databaseNow.UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano))
	}
	query, argument := "SELECT event_name,status_code,occurred_at FROM download_audit WHERE package_id=$1 ORDER BY occurred_at", any(pack.String())
	if engine != storage.PostgreSQL {
		query, argument = "SELECT event_name,status_code,occurred_at FROM download_audit WHERE package_id=? ORDER BY occurred_at", pack[:]
	}
	rows, err := db.QueryContext(t.Context(), query, argument)
	if err != nil {
		t.Logf("read fixture audit rows: %v", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var event string
		var status sql.NullInt64
		var occurred time.Time
		if err := rows.Scan(&event, &status, &occurred); err != nil {
			t.Logf("read fixture audit row: %v", err)
			return
		}
		t.Logf("audit event %s status %v at %s", event, status, occurred.UTC().Format(time.RFC3339Nano))
	}
	if err := rows.Err(); err != nil {
		t.Logf("read fixture audit rows: %v", err)
	}
}
