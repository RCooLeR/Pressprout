package downloads

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPrivateBlobStaging(t *testing.T) {
	path := t.TempDir()
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const content = "<html><body>not a script to run</body></html>"
	if _, err = stageBlob(t.Context(), root, strings.Repeat("0", 64), strings.NewReader(content)); err == nil {
		t.Fatal("mismatched asserted checksum was accepted")
	}
	file, err := stageBlob(t.Context(), root, "", strings.NewReader(content))
	if err != nil || file.ContentType != "text/html; charset=utf-8" || file.Size != int64(len(content)) {
		t.Fatalf("staging returned %+v, %v", file, err)
	}
	again, err := stageBlob(t.Context(), root, file.Checksum, strings.NewReader(content))
	if err != nil || again != file {
		t.Fatalf("identical blob did not reuse its digest: %+v, %v", again, err)
	}
	if _, err = openBlob(root, "../private", file.Size); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("invalid storage key reached filesystem: %v", err)
	}
	dir, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil || len(names) != 1 || names[0] != file.Checksum {
		t.Fatalf("private root may contain an unclean staging file: %v, %v", names, err)
	}
	stale := filepath.Join(path, ".upload-"+uuid.NewString())
	if err = os.WriteFile(stale, []byte("interrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err = os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if count, err := PruneStaged(t.Context(), path, 24*time.Hour); err != nil || count != 1 {
		t.Fatalf("staging cleanup removed %d files, %v", count, err)
	}
	if _, err = root.Stat(file.Checksum); err != nil {
		t.Fatalf("staging cleanup removed a committed blob: %v", err)
	}
}

func TestWordPressAttachmentRetry(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx := t.Context()
	file, err := stageBlob(ctx, root, "", strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	file.Name = "report.txt"
	retry := func(name, body string) error {
		return verifyWordPressAttachment(ctx, root, file, name, strings.NewReader(body))
	}
	if err = retry(file.Name, "payload"); err != nil {
		t.Fatal(err)
	}
	for _, changed := range []struct{ name, body string }{
		{"renamed.txt", "payload"},
		{file.Name, "changed"},
		{file.Name, "longer payload"},
		{file.Name, ""},
	} {
		if err = retry(changed.name, changed.body); !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("changed attachment %+v: %v", changed, err)
		}
	}
	dir, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil || len(names) != 1 || names[0] != file.Checksum {
		t.Fatalf("retry wrote unexpected files: %v, %v", names, err)
	}
	if err = root.WriteFile(file.Checksum, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = retry(file.Name, "payload"); !errors.Is(err, ErrBlobCorrupt) {
		t.Fatalf("retry accepted corrupt blob: %v", err)
	}
	if err = root.Remove(file.Checksum); err != nil {
		t.Fatal(err)
	}
	if err = retry(file.Name, "payload"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retry accepted missing blob: %v", err)
	}
}

func TestAndroidPackageDownloadType(t *testing.T) {
	const apk = "application/vnd.android.package-archive"
	dir := t.TempDir()
	data := []byte("PK\x03\x04package")
	file := storeTestBlob(t, dir, detectContentType(data), data)
	e := &testEntitlements{site: uuid.New(), grant: uuid.New()}
	handler, err := newHandler(e.site, "https://public.example", e, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, detected, method, byteRange, wantType string
		status                                      int
		body                                        []byte
	}{
		{"phone.apk", file.ContentType, "GET", "", apk, 200, data},
		{"watch.APK", file.ContentType, "HEAD", "", apk, 200, nil},
		{"phone.apk", file.ContentType, "GET", "bytes=0-3", apk, 206, data[:4]},
		{"phone.apk.zip", file.ContentType, "GET", "", "application/zip", 200, data},
		{"phone.apk", "application/octet-stream", "GET", "", "application/octet-stream", 200, data},
	} {
		e.asset = storage.DownloadAsset{PrivateFileVersion: file}
		e.asset.Name, e.asset.ContentType = tc.name, tc.detected
		r := httptest.NewRequest(tc.method, "https://public.example"+PublicPath(e.grant), nil)
		if tc.byteRange != "" {
			r.Header.Set("Range", tc.byteRange)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status || !bytes.Equal(w.Body.Bytes(), tc.body) ||
			w.Header().Get("Content-Type") != tc.wantType || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
			w.Header().Get("Content-Disposition") != "attachment; filename="+tc.name {
			t.Errorf("%s %s %s (%s): got %d, %v, %q", tc.method, tc.name, tc.byteRange, tc.detected, w.Code, w.Header(), w.Body.Bytes())
		}
	}
}

type testEntitlements struct {
	site, grant uuid.UUID
	digest      string
	asset       storage.DownloadAsset
	terms       storage.DownloadGrantTerms
	authErr     error
	revoked     atomic.Bool
	reads       atomic.Int64
	audits      atomic.Int64
}

func (e *testEntitlements) CheckPublicDownload(_ context.Context, site, pack, version uuid.UUID) error {
	if e.revoked.Load() || site != e.site || pack != e.grant || version != e.asset.ID {
		return storage.ErrNotFound
	}
	return nil
}

func (e *testEntitlements) AuthorizePublicDownload(ctx context.Context, site, pack uuid.UUID, _ string, _ bool) (storage.DownloadAsset, error) {
	if err := e.CheckPublicDownload(ctx, site, pack, e.asset.ID); err != nil {
		return storage.DownloadAsset{}, err
	}
	asset := e.asset
	asset.AuditID = uuid.New()
	return asset, nil
}

func (e *testEntitlements) AuthorizeDownloadWithPassword(_ context.Context, site, grant uuid.UUID, digest, _ string, _ bool, _ storage.DownloadPasswordProof) (storage.DownloadAsset, error) {
	e.reads.Add(1)
	if e.revoked.Load() || site != e.site || grant != e.grant || digest != e.digest {
		return storage.DownloadAsset{}, storage.ErrNotFound
	}
	if e.authErr != nil {
		return storage.DownloadAsset{}, e.authErr
	}
	if e.terms.Text != "" && !e.terms.Accepted {
		return storage.DownloadAsset{}, storage.ErrDownloadTermsRequired
	}
	asset := e.asset
	asset.AuditID = uuid.New()
	return asset, nil
}

func (e *testEntitlements) DownloadGrantTermsWithPassword(_ context.Context, site, grant uuid.UUID, digest string, _ storage.DownloadPasswordProof) (storage.DownloadGrantTerms, error) {
	if e.revoked.Load() || site != e.site || grant != e.grant || digest != e.digest {
		return storage.DownloadGrantTerms{}, storage.ErrNotFound
	}
	return e.terms, nil
}

func (e *testEntitlements) AdmitDownloadTransferWithPassword(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string, int, storage.DownloadPasswordProof) error {
	return storage.ErrDownloadTransferQuota
}

func (e *testEntitlements) AcceptDownloadTermsWithPassword(ctx context.Context, site, grant uuid.UUID, digest string, version int64, proof storage.DownloadPasswordProof) (storage.DownloadGrantTerms, error) {
	terms, err := e.DownloadGrantTermsWithPassword(ctx, site, grant, digest, proof)
	if err != nil {
		return storage.DownloadGrantTerms{}, err
	}
	if terms.Version != version {
		return terms, storage.ErrConflict
	}
	e.terms.Accepted = true
	return e.terms, nil
}

func (e *testEntitlements) DownloadGrantPassword(ctx context.Context, site, grant uuid.UUID, digest string) (storage.DownloadGrantPassword, error) {
	terms, err := e.DownloadGrantTermsWithPassword(ctx, site, grant, digest, storage.DownloadPasswordProof{})
	return storage.DownloadGrantPassword{ExpiresAt: terms.ExpiresAt}, err
}

func (e *testEntitlements) ReserveSignIn(context.Context, uuid.UUID, time.Time, time.Duration, ...storage.SignInBucket) (time.Duration, error) {
	return 0, nil
}

func (e *testEntitlements) RecordDownloadResult(_ context.Context, site, id uuid.UUID, status int, _ int64) error {
	if site == e.site && id != uuid.Nil && status != 0 {
		e.audits.Add(1)
	}
	return nil
}

func TestProtectedDownloadResponse(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const body = "abcdefghij"
	file, err := stageBlob(t.Context(), root, "", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	file.Name = "private.txt"
	site, packet, grant := uuid.New(), uuid.New(), uuid.New()
	key := bytes.Repeat([]byte{1}, 32)
	token, request, digest, err := GrantCredentials(key, site, packet, "one")
	if err != nil || token == "" || request == "" || digest != bearerDigest([]string{"Bearer " + token}) {
		t.Fatal("grant credentials are incomplete")
	}
	e := &testEntitlements{site: site, grant: grant, digest: digest, asset: storage.DownloadAsset{PrivateFileVersion: file}}
	handler, err := newHandler(site, "https://public.example", e, dir)
	if err != nil {
		t.Fatal(err)
	}
	requestFile := func(method, authority, bearer, byteRange, validator string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, PathPrefix+grant.String(), nil)
		req.Host = authority
		req.Header.Set("Authorization", bearer)
		req.Header.Set("Range", byteRange)
		req.Header.Set("If-Range", validator)
		handler.ServeHTTP(recorder, req)
		return recorder
	}
	for _, auth := range []struct{ host, bearer string }{{"public.example", ""}, {"other.example", "Bearer " + token}} {
		got := requestFile(http.MethodHead, auth.host, auth.bearer, "bytes=2-4", "")
		if got.Code != 404 || got.Body.Len() != 0 || got.Header().Get("ETag") != "" || got.Header().Get("Content-Disposition") != "" ||
			got.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("unauthorized HEAD exposed metadata: %d %v", got.Code, got.Header())
		}
	}
	if e.reads.Load() != 0 {
		t.Fatal("request with no authority reached the entitlement lookup")
	}
	auth := "Bearer " + token
	head := requestFile(http.MethodHead, "public.example", auth, "", "")
	etag := head.Header().Get("ETag")
	if head.Code != 200 || etag != `"`+file.Checksum+`"` || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "10" ||
		head.Header().Get("Content-Disposition") != "attachment; filename=private.txt" {
		t.Fatalf("HEAD returned %d, %v", head.Code, head.Header())
	}
	var waits sync.WaitGroup
	for range 2 {
		waits.Go(func() {
			got := requestFile(http.MethodGet, "public.example", auth, "bytes=2-4", etag)
			if got.Code != 206 || got.Body.String() != "cde" || got.Header().Get("Content-Range") != "bytes 2-4/10" ||
				got.Header().Get("Cache-Control") != "private, no-store" {
				t.Errorf("range returned %d, %q, %v", got.Code, got.Body.String(), got.Header())
			}
		})
	}
	waits.Wait()
	full := requestFile(http.MethodGet, "public.example", auth, "bytes=2-4", `"stale"`)
	if full.Code != 200 || full.Body.String() != body {
		t.Fatalf("stale If-Range returned %d, %q", full.Code, full.Body.String())
	}
	invalid := requestFile(http.MethodHead, "public.example", auth, "bytes=20-30", "")
	if invalid.Code != 416 || invalid.Body.Len() != 0 || invalid.Header().Get("Cache-Control") != "private, no-store" ||
		e.audits.Load() != 5 {
		t.Fatalf("invalid HEAD range returned %d, headers %v, audited %d requests", invalid.Code, invalid.Header(), e.audits.Load())
	}
	e.revoked.Store(true)
	revoked := requestFile(http.MethodGet, "public.example", auth, "bytes=2-4", etag)
	if revoked.Code != 404 || revoked.Header().Get("ETag") != "" || e.audits.Load() != 5 {
		t.Fatalf("revoked range was not denied: %d %v", revoked.Code, revoked.Header())
	}
}
