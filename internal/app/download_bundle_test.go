package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestDownloadBundleContract(t *testing.T) {
	engine, dsn, database := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("download bundle contract requires a disposable database")
	}
	checkBackupTestDSN(t, engine, dsn, database)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer store.Close()
	version, err := store.ServerVersion(ctx)
	check(err)
	t.Logf("connected to %s %s", engine, version)
	dsnFile := filepath.Join(t.TempDir(), "bundle.dsn")
	check(os.WriteFile(dsnFile, []byte(dsn), 0600))
	dir := t.TempDir()
	site := uuid.New()
	build := bundleCLI(ctx, engine, dsnFile, dir, site)
	const firstName, secondName = "overview.txt", "details.txt"
	const firstBody, secondBody = "Immersive exhibit overview.\n", "Press contact details.\n"
	importFile := func(site uuid.UUID, name, body string) storage.PrivateFileVersion {
		t.Helper()
		file, err := downloads.Import(ctx, dir, store, site, uuid.Nil, name, "", strings.NewReader(body))
		check(err)
		return file
	}
	first := importFile(site, firstName, firstBody)
	second := importFile(site, secondName, secondBody)
	collision := importFile(site, "OVERVIEW.TXT", "different body")
	foreign := importFile(uuid.New(), "external.txt", "another site's asset")
	file, err := build("press-kit.zip", second.ID, first.ID)
	check(err)
	original := readDownloadBundle(t, dir, file)
	assertDownloadBundle(t, original, []string{secondName, firstName}, []string{secondBody, firstBody})
	recreated, err := build("press-kit.zip", second.ID, first.ID)
	check(err)
	if file.Checksum != recreated.Checksum || !bytes.Equal(original, readDownloadBundle(t, dir, recreated)) {
		t.Fatal("the same CLI selection changed the ZIP")
	}
	grant, token, digest := issueBundleGrant(t, ctx, store, site, file)
	verifyBundleTransfer(t, ctx, store, site, dir, grant, token, original, http.StatusPreconditionRequired)
	_, err = store.AcceptDownloadTerms(ctx, site, grant.ID, digest, 1)
	check(err)
	verifyBundleTransfer(t, ctx, store, site, dir, grant, token, original, http.StatusPartialContent)

	filenames := func() []string {
		t.Helper()
		files, err := os.ReadDir(dir)
		check(err)
		var names []string
		for _, file := range files {
			names = append(names, file.Name())
		}
		return names
	}
	before := filenames()
	versionsBefore, err := store.PrivateFileVerificationPage(ctx, site, uuid.Nil)
	check(err)
	for _, attempt := range []struct {
		label string
		ids   []uuid.UUID
		want  error
	}{
		{"duplicate", []uuid.UUID{first.ID, first.ID}, storage.ErrInvalid},
		{"colliding", []uuid.UUID{first.ID, collision.ID}, storage.ErrInvalid},
		{"foreign", []uuid.UUID{first.ID, foreign.ID}, storage.ErrNotFound},
	} {
		if rejected, err := build(attempt.label+".zip", attempt.ids...); !errors.Is(err, attempt.want) || rejected.ID != uuid.Nil {
			t.Fatalf("%s selection returned version %v, error %v", attempt.label, rejected.ID, err)
		}
	}
	check(os.WriteFile(filepath.Join(dir, second.Checksum), bytes.Repeat([]byte{'x'}, len(secondBody)), 0600))
	if rejected, err := build("changed.zip", first.ID, second.ID); !errors.Is(err, downloads.ErrBlobCorrupt) || rejected.ID != uuid.Nil {
		t.Fatalf("same-size source change returned version %v, error %v", rejected.ID, err)
	}
	if !reflect.DeepEqual(before, filenames()) {
		t.Fatal("failed build left an archive or staged file")
	}
	versionsAfter, err := store.PrivateFileVerificationPage(ctx, site, uuid.Nil)
	check(err)
	if !reflect.DeepEqual(versionsBefore, versionsAfter) {
		t.Fatal("failed build registered a private version")
	}
}

func bundleCLI(ctx context.Context, engine storage.Engine, dsnFile, dir string, site uuid.UUID) func(string, ...uuid.UUID) (storage.PrivateFileVersion, error) {
	return func(name string, ids ...uuid.UUID) (storage.PrivateFileVersion, error) {
		args := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "download", "bundle",
			"--site-id", site.String(), "--private-files-dir", dir, "--name", name}
		for _, id := range ids {
			args = append(args, "--version-id", id.String())
		}
		var output bytes.Buffer
		var file storage.PrivateFileVersion
		if err := Run(ctx, args, &output); err != nil {
			return file, err
		}
		return file, json.Unmarshal(output.Bytes(), &file)
	}
}

func readDownloadBundle(t *testing.T, dir string, file storage.PrivateFileVersion) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, file.Checksum))
	if err != nil {
		t.Fatal(err)
	}
	if file.Name != "press-kit.zip" || file.ContentType != "application/zip" || int64(len(raw)) != file.Size {
		t.Fatalf("incorrect bundle metadata: %+v", file)
	}
	return raw
}

func assertDownloadBundle(t *testing.T, raw []byte, names, contents []string) {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if len(reader.File) != len(names) {
		t.Fatalf("ZIP has %d members, want %d", len(reader.File), len(names))
	}
	for i, entry := range reader.File {
		if entry.Name != names[i] || entry.Method != zip.Store || entry.FileInfo().IsDir() {
			t.Fatalf("unexpected ordered ZIP member %q, method %d", entry.Name, entry.Method)
		}
		f, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, readErr := io.ReadAll(f)
		closeErr := f.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			t.Fatal(err)
		}
		if string(content) != contents[i] {
			t.Fatalf("ZIP member %q has unexpected content", entry.Name)
		}
	}
}

func issueBundleGrant(t *testing.T, ctx context.Context, store *storage.Store, site uuid.UUID, file storage.PrivateFileVersion) (storage.DownloadGrant, string, string) {
	t.Helper()
	pkg, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{
		SiteID: site, Label: "Private press kit", Versions: []uuid.UUID{file.ID}, Terms: "Credit the newsroom."})
	if err != nil {
		t.Fatal(err)
	}
	token, request, digest, err := downloads.GrantCredentials([]byte(uuid.NewString()), site, pkg, "private-zip")
	if err != nil {
		t.Fatal(err)
	}
	grant, err := store.IssueDownloadGrant(ctx, site, pkg, file.ID, request, digest, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return grant, token, digest
}

func verifyBundleTransfer(t *testing.T, ctx context.Context, store *storage.Store, site uuid.UUID, dir string, grant storage.DownloadGrant, token string, expected []byte, status int) {
	t.Helper()
	const origin = "https://downloads.example"
	handler, err := downloads.NewHandler(site, origin, store, dir)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, origin+downloads.PathPrefix+grant.ID.String(), nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Range", "bytes=0-7")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("bundle transfer returned HTTP %d, want %d", response.Code, status)
	}
	if status == http.StatusPartialContent && (!bytes.Equal(response.Body.Bytes(), expected[:8]) ||
		response.Header().Get("Content-Type") != "application/zip" ||
		!strings.Contains(response.Header().Get("Content-Disposition"), "press-kit.zip")) {
		t.Fatal("bundle grant changed range bytes or response metadata")
	}
}
