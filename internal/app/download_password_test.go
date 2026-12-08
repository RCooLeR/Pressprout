package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestDownloadPackagePasswordHTTPAndCLIContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	dsn, database := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires an isolated package password database")
	}
	checkBackupTestDSN(t, engine, dsn, database)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	first, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer first.Close()
	replica, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer replica.Close()
	site := uuid.New()
	account, err := first.CreateSiteUser(ctx, site, "package-reader", "fixture-verifier", storage.UserGrant{Role: "editor"}, false)
	must(err)
	dir, work := t.TempDir(), t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(work, name)
		must(os.WriteFile(path, []byte(content), 0600))
		return path
	}
	const payload, terms = "Protected bytes only after both credentials", "Protected terms disclosed after unlock."
	blob, err := downloads.Import(ctx, dir, first, site, uuid.Nil, "private-report.txt", "", strings.NewReader(payload))
	must(err)
	pack, err := first.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Versions: []uuid.UUID{blob.ID},
		Label: "Package password test", Terms: terms, DownloadLimit: 2, AccountDownloadLimit: 2})
	must(err)
	issue := func(key string) (uuid.UUID, string, string) {
		t.Helper()
		token, request, digest, err := downloads.GrantCredentials(bytes.Repeat([]byte{5}, 32), site, pack, key)
		must(err)
		grant, err := first.IssueAccountDownloadGrant(ctx, site, pack, blob.ID, account, request, digest, time.Hour)
		must(err)
		return grant.ID, token, digest
	}
	grant, token, digest := issue("recipient")
	second, secondToken, _ := issue("other")
	dsnFile := write("database.dsn", dsn)
	firstPassword, secondPassword := uuid.NewString(), uuid.NewString()
	oldKey, newKey := write("first.key", firstPassword), write("second.key", secondPassword)
	cli := func(command string, args ...string) (storage.DownloadPackagePasswordStatus, error) {
		t.Helper()
		var out bytes.Buffer
		err := Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile,
			"download", command, "--site-id", site.String(), "--package-id", pack.String()}, args...), &out)
		if err != nil {
			return storage.DownloadPackagePasswordStatus{}, err
		}
		var status storage.DownloadPackagePasswordStatus
		must(json.Unmarshal(out.Bytes(), &status))
		if bytes.Contains(out.Bytes(), []byte(firstPassword)) || bytes.Contains(out.Bytes(), []byte(secondPassword)) ||
			bytes.Contains(out.Bytes(), []byte("argon2")) {
			t.Fatal("operator command exposed credential data")
		}
		return status, nil
	}
	status, err := cli("password-status")
	must(err)
	if status.Version != 0 || status.Enabled {
		t.Fatal("existing package did not start without a password")
	}
	status, err = cli("password", "--expected-version", "0", "--password-file", oldKey)
	must(err)
	if status.Version != 1 || !status.Enabled {
		t.Fatal("password was not enabled at the next version")
	}
	const origin = "https://packages.example.test"
	left, err := downloads.NewHandler(site, origin, first, dir)
	must(err)
	right, err := downloads.NewHandler(site, origin, replica, dir)
	must(err)
	path := downloads.PathPrefix + grant.String()
	call := func(h http.Handler, method, path, bearer, requestOrigin, form, rangeHeader string, want int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(form))
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if requestOrigin != "" {
			r.Header.Set("Origin", requestOrigin)
		}
		if form != "" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if rangeHeader != "" {
			r.Header.Set("Range", rangeHeader)
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s returned %d, want %d", method, w.Code, want)
		}
		for _, secret := range []string{firstPassword, secondPassword, token, secondToken} {
			if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Header().Get("Location"), secret) {
				t.Fatal("reader response disclosed a credential")
			}
		}
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("response lost private no-store")
		}
		return w
	}
	call(left, "GET", path+"/unlock", "", "", "", "", 404)
	call(left, "GET", path+"?password=hidden", token, "", "", "", 404)
	call(left, "GET", path+"/terms", token, "", "", "", 428)
	for _, method := range []string{"HEAD", "GET"} {
		w := call(right, method, path, token, "", "", "bytes=0-1", 428)
		if w.Header().Get("Content-Range") != "" || w.Header().Get("Content-Disposition") != "" || w.Header().Get("ETag") != "" ||
			strings.Contains(w.Body.String(), payload) || strings.Contains(w.Body.String(), terms) || (method == "HEAD" && w.Body.Len() != 0) {
			t.Fatal("locked response disclosed file metadata, bytes or terms")
		}
	}
	tokenForm := url.Values{"token": {token}}.Encode()
	grantCookie := call(left, "POST", path+"/terms", "", origin, tokenForm, "", 303).Result().Cookies()[0]
	passwordForm := func(secret string) string { return url.Values{"password": {secret}}.Encode() }
	if w := call(right, "GET", path+"/terms", "", "", "", "", 428, grantCookie); !strings.Contains(w.Body.String(), `name="password"`) {
		t.Fatal("pasted bearer did not obtain the browser unlock form")
	}
	call(left, "POST", path+"/unlock", "", "https://elsewhere.example", passwordForm(firstPassword), "", 403, grantCookie)
	call(right, "POST", path+"/unlock", "", origin, passwordForm("bad-password"), "", 403, grantCookie)
	unlocked := call(left, "POST", path+"/unlock", "", origin, passwordForm(firstPassword), "", 303, grantCookie)
	proof := unlocked.Result().Cookies()[0]
	if !proof.HttpOnly || !proof.Secure || proof.SameSite != http.SameSiteStrictMode || proof.Path != path ||
		unlocked.Header().Get("Location") != path+"/terms" {
		t.Fatal("unlock proof was not scoped to the private grant")
	}
	// Even if a client renames the cookie, the proof cannot cross the grant.
	forged := *proof
	forged.Name = "__Secure-pressprout-download-proof-" + second.String()
	call(right, "GET", downloads.PathPrefix+second.String(), secondToken, "", "", "", 428, &forged)
	call(right, "GET", path, "", "", "", "", 404, proof)
	if w := call(right, "GET", path+"/terms", "", "", "", "", 200, grantCookie, proof); !strings.Contains(w.Body.String(), terms) {
		t.Fatal("unlock skipped ordinary terms")
	}
	call(right, "POST", path+"/terms", "", origin, "version=1&accepted=true", "", 303, grantCookie, proof)
	call(right, "HEAD", path, "", "", "", "", 200, grantCookie, proof)
	if w := call(right, "GET", path, "", "", "", "bytes=1-4", 206, grantCookie, proof); w.Body.String() != payload[1:5] {
		t.Fatal("authorized range returned incorrect bytes")
	}
	proposal := storage.DownloadPasswordProof{Origin: origin, Cookie: proof.Value}
	asset, err := replica.AuthorizeDownloadWithPassword(ctx, site, grant, digest, "GET", true, proposal)
	must(err)
	status, err = cli("password", "--expected-version", "1", "--password-file", newKey)
	must(err)
	if status.Version != 2 {
		t.Fatal("password rotation did not advance the version")
	}
	if err := replica.AdmitDownloadTransferWithPassword(ctx, site, grant, asset.AuditID, digest, 206, proposal); !errors.Is(err, storage.ErrDownloadPasswordRequired) {
		t.Fatalf("rotation failed to revoke a pending transfer proof: %v", err)
	}
	call(right, "HEAD", path, "", "", "", "", 428, grantCookie, proof)
	call(left, "POST", path+"/unlock", "", origin, passwordForm(firstPassword), "", 403, grantCookie)
	fresh := call(left, "POST", path+"/unlock", "", origin, passwordForm(secondPassword), "", 303, grantCookie).Result().Cookies()[0]
	call(right, "HEAD", path, "", "", "", "", 200, grantCookie, fresh)
	if _, err := cli("password", "--expected-version", "1", "--clear"); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("stale command did not report a conflict: %v", err)
	}
	status, err = cli("password", "--expected-version", "2", "--clear")
	must(err)
	if status.Version != 3 || status.Enabled {
		t.Fatal("password removal did not retain the version tombstone")
	}
	call(right, "GET", path+"/unlock", token, "", "", "", 404)
	call(right, "GET", path, token, "", "", "", 200)
	call(left, "GET", path, token, "", "", "", 429)
	must(first.VerifyDownloadPackagePasswords(ctx))
	t.Log("bearer, private password form, proof scope, replication, terms, rotation and quotas passed")
}
