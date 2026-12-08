package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestDownloadAccountQuotaHTTPAndCLIContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	dsn, database := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires an isolated download quota database")
	}
	checkBackupTestDSN(t, engine, dsn, database)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wantErr := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("received %v, want %v", err, expected)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	a, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer a.Close()
	b, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer b.Close()
	site, foreign := uuid.New(), uuid.New()
	type member struct {
		id      uuid.UUID
		session [32]byte
	}
	user := func(site uuid.UUID, name string) member {
		t.Helper()
		id, err := a.CreateSiteUser(ctx, site, name, "fixture-verifier", storage.UserGrant{Role: "editor"}, false)
		must(err)
		session := sha256.Sum256([]byte(name))
		must(a.CreateUserSession(ctx, site, id, 1, session, time.Now().UTC().Add(time.Hour)))
		return member{id, session}
	}
	alice, bob, carol, other := user(site, "alice"), user(site, "bob"), user(site, "carol"), user(foreign, "foreign")
	private, work := t.TempDir(), t.TempDir()
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(work, name)
		must(os.WriteFile(path, []byte(value), 0600))
		return path
	}
	key := strings.Repeat("w", 32)
	dsnFile, grantKey := write("test.dsn", dsn), write("grant.key", key)
	payload := "downloaded account fixture"
	file, err := downloads.Import(ctx, private, a, site, uuid.Nil, "fixture.txt", "", strings.NewReader(payload))
	must(err)
	cli := func(subcommand string, args ...string) ([]byte, error) {
		t.Helper()
		var output bytes.Buffer
		prefix := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "download", subcommand, "--site-id", site.String()}
		err := Run(ctx, append(prefix, args...), &output)
		return output.Bytes(), err
	}
	raw, err := cli("package", "--label", "Account package", "--version-id", file.ID.String(),
		"--account-download-limit", "2", "--download-limit", "1", "--terms-file", write("terms.txt", "Fixture acceptance notice."))
	must(err)
	var saved struct {
		ID uuid.UUID `json:"package_id"`
	}
	must(json.Unmarshal(raw, &saved))
	pkg := saved.ID
	unlimited, err := a.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Label: "Anonymous package", Versions: []uuid.UUID{file.ID}})
	must(err)
	type capability struct {
		grant         storage.DownloadGrant
		token, digest string
	}
	issue := func(pack, account uuid.UUID, name string) (capability, error) {
		t.Helper()
		bearer, request, digest, err := downloads.GrantCredentials([]byte(key), site, pack, name)
		must(err)
		var grant storage.DownloadGrant
		if account == uuid.Nil {
			grant, err = a.IssueDownloadGrant(ctx, site, pack, file.ID, request, digest, time.Hour)
		} else {
			grant, err = a.IssueAccountDownloadGrant(ctx, site, pack, file.ID, account, request, digest, time.Hour)
		}
		return capability{grant: grant, token: bearer, digest: digest}, err
	}
	_, err = issue(pkg, uuid.Nil, "no-account")
	wantErr(err, storage.ErrDownloadAccountPolicy)
	_, err = issue(unlimited, alice.id, "ignored-account")
	wantErr(err, storage.ErrDownloadAccountPolicy)
	_, err = issue(pkg, other.id, "other-site")
	wantErr(err, storage.ErrNotFound)
	first, err := issue(pkg, alice.id, "alice-first")
	must(err)
	_, err = issue(pkg, bob.id, "alice-first")
	wantErr(err, storage.ErrConflict)
	tokenFile := filepath.Join(work, "first.token")
	raw, err = cli("grant", "--package-id", pkg.String(), "--version-id", file.ID.String(), "--account-id", alice.id.String(),
		"--grant-key-file", grantKey, "--idempotency-key", "alice-first", "--token-file", tokenFile)
	must(err)
	var cliGrant storage.DownloadGrant
	must(json.Unmarshal(raw, &cliGrant))
	rawToken, err := os.ReadFile(tokenFile)
	must(err)
	if cliGrant.ID != first.grant.ID || cliGrant.AccountID != alice.id || strings.TrimSpace(string(rawToken)) != first.token {
		t.Fatal("CLI did not recover the same account-bound grant")
	}
	const origin = "https://account-download.example.test"
	left, err := downloads.NewHandler(site, origin, a, private)
	must(err)
	right, err := downloads.NewHandler(site, origin, b, private)
	must(err)
	serve := func(handler http.Handler, target capability, method, rangeHeader, ifNoneMatch string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, origin+downloads.PathPrefix+target.grant.ID.String(), nil)
		request.Header.Set("Authorization", "Bearer "+target.token)
		if rangeHeader != "" {
			request.Header.Set("Range", rangeHeader)
		}
		if ifNoneMatch != "" {
			request.Header.Set("If-None-Match", ifNoneMatch)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	check := func(handler http.Handler, target capability, method, rangeHeader, validator string, status int) *httptest.ResponseRecorder {
		t.Helper()
		res := serve(handler, target, method, rangeHeader, validator)
		if res.Code != status {
			t.Fatalf("HTTP %s got %d, want %d", method, res.Code, status)
		}
		if bytes.Contains(res.Body.Bytes(), []byte(alice.id.String())) || bytes.Contains(res.Body.Bytes(), []byte(bob.id.String())) ||
			strings.Contains(res.Header().Get("Location"), alice.id.String()) {
			t.Fatal("reader response disclosed the bound account")
		}
		return res
	}
	accept := func(target capability) {
		t.Helper()
		_, err := a.AcceptDownloadTerms(ctx, site, target.grant.ID, target.digest, 1)
		must(err)
	}
	if _, err := a.AuthorizeDownload(ctx, site, first.grant.ID, first.digest, "GET", false); !errors.Is(err, storage.ErrDownloadTermsRequired) {
		t.Fatalf("account grant skipped required terms: %v", err)
	}
	accept(first)
	validator := check(left, first, "HEAD", "", "", 200).Header().Get("ETag")
	check(right, first, "GET", "", validator, 304)
	check(left, first, "GET", "bytes=9999-", "", 416)
	res := check(right, first, "GET", "bytes=1-4", "", 206)
	if res.Body.String() != payload[1:5] {
		t.Fatal("range returned unexpected bytes")
	}
	check(left, first, "GET", "", "", 429)
	var candidates []capability
	for _, name := range []string{"stage-a", "stage-b", "stage-c", "stage-d"} {
		next, err := issue(pkg, alice.id, name)
		must(err)
		accept(next)
		candidates = append(candidates, next)
	}
	start, statuses := make(chan struct{}), make(chan int, 2*len(candidates))
	for _, token := range candidates {
		for _, handler := range []http.Handler{left, right} {
			go func() {
				<-start
				statuses <- serve(handler, token, "GET", "", "").Code
			}()
		}
	}
	close(start)
	counts := make(map[int]int)
	for range cap(statuses) {
		counts[<-statuses]++
	}
	if counts[200] != 1 || counts[429] != 7 {
		t.Fatalf("concurrent same-account grants did not share remaining credit: %v", counts)
	}
	check(left, candidates[0], "HEAD", "", "", 200)
	bobGrant, err := issue(pkg, bob.id, "bob-first")
	must(err)
	accept(bobGrant)
	check(right, bobGrant, "GET", "", "", 200)
	anon, err := issue(unlimited, uuid.Nil, "anonymous")
	must(err)
	check(left, anon, "GET", "", "", 200)
	check(right, anon, "GET", "", "", 200)

	assertExport := func(subject member, count int64) {
		t.Helper()
		export, err := b.AccountForExport(ctx, site, subject.session, time.Now().UTC())
		must(err)
		if export.UserID != subject.id || len(export.DownloadQuotas) != 1 ||
			export.DownloadQuotas[0] != (storage.AccountDownloadQuotaExport{PackageID: pkg, Limit: 2, Used: count}) {
			t.Fatal("account export disclosed a foreign balance or lost the authenticated subject's balance")
		}
		out, err := json.Marshal(export.DownloadQuotas)
		must(err)
		if bytes.Contains(out, []byte(first.token)) || bytes.Contains(out, []byte(first.grant.ID.String())) ||
			bytes.Contains(out, []byte(bobGrant.grant.ID.String())) {
			t.Fatal("account quota export exposed a bearer or grant identifier")
		}
	}
	assertExport(alice, 2)
	assertExport(bob, 1)
	_, err = b.AccountForExport(ctx, foreign, alice.session, time.Now().UTC())
	wantErr(err, storage.ErrNotFound)

	erasePackage, err := a.CreateDownloadPackage(ctx, storage.DownloadPackageInput{
		SiteID: site, Label: "Erasure race", Versions: []uuid.UUID{file.ID}, AccountDownloadLimit: 1,
	})
	must(err)
	toErase, err := issue(erasePackage, carol.id, "erase-one")
	must(err)
	alsoErase, err := issue(erasePackage, carol.id, "erase-two")
	must(err)
	eraseStart, eraseErr, codes := make(chan struct{}), make(chan error, 1), make(chan int, 2)
	for _, token := range []capability{toErase, alsoErase} {
		go func() {
			<-eraseStart
			codes <- serve(right, token, "GET", "bytes=0-1", "").Code
		}()
	}
	go func() {
		<-eraseStart
		_, err := a.EraseSiteAccount(ctx, site, carol.id)
		eraseErr <- err
	}()
	close(eraseStart)
	must(<-eraseErr)
	opened := 0
	for range 2 {
		switch code := <-codes; code {
		case 206:
			opened++
		case 404, 429:
		default:
			t.Fatalf("erasure conflict leaked a delivery failure: %d", code)
		}
	}
	if opened > 1 {
		t.Fatal("erasure race admitted more transfers than the shared policy allows")
	}
	check(left, toErase, "HEAD", "", "", 404)
	check(right, alsoErase, "GET", "", "", 404)
	_, err = b.DownloadGrantTerms(ctx, site, toErase.grant.ID, toErase.digest)
	wantErr(err, storage.ErrNotFound)
	_, err = b.AccountForExport(ctx, site, carol.session, time.Now().UTC())
	wantErr(err, storage.ErrNotFound)
	_, err = issue(erasePackage, carol.id, "erased")
	wantErr(err, storage.ErrNotFound)
	must(a.VerifyDownloadAccountQuotas(ctx))
	t.Log("account and bearer caps, native concurrency, authorized export and erasure passed")
}
