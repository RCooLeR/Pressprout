package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

const restoredPrivateText = "Private immutable restore fixture"

type restorePrivateFixture struct {
	Site, Package, Grant uuid.UUID
	Checksum             string
	Image                restoredImageVariant
}

func restoreDB(t *testing.T, restored bool) (context.Context, *storage.Store, string) {
	t.Helper()
	root := os.Getenv("PRESSPROUT_TEST_PRIVATE_FILES")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || root == "" ||
		os.Getenv("PRESSPROUT_TEST_DSN") == "" || (os.Getenv("PRESSPROUT_TEST_RESTORED") == "1") != restored {
		t.Skip("private restore contract requires a disposable database and separate file backup")
	}
	database := os.Getenv("PRESSPROUT_TEST_DATABASE")
	if (restored && database != "pressprout_restore") || (!restored && !strings.HasPrefix(database, "ps_")) {
		t.Fatal("private restore contract database does not match fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	store, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err = store.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx, store, root
}

func restoreGrant(site, packageID uuid.UUID) (string, string, string, error) {
	return downloads.GrantCredentials(bytes.Repeat([]byte{0x42}, 32), site, packageID, "private-restore-fixture")
}

func TestSeedPrivateRestore(t *testing.T) { seedPrivateRestore(t) }

func seedPrivateRestore(t *testing.T) {
	ctx, store, root := restoreDB(t, false)
	registry, err := modules.Compile()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateModuleRegistry(ctx, registry); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	filesDir := filepath.Join(root, "blobs")
	if err := os.Mkdir(filesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	site := uuid.New()
	file, err := downloads.Import(ctx, filesDir, store, site, uuid.Nil, "fixture.txt", "", strings.NewReader(restoredPrivateText))
	if err != nil {
		t.Fatal(err)
	}
	packageID, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Label: "restore fixture",
		Versions: []uuid.UUID{file.ID}, Quota: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, key, digest, err := restoreGrant(site, packageID)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := store.IssueDownloadGrant(ctx, site, packageID, file.ID, key, digest, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	seedRestoredThemes(t, ctx, store, site, filepath.Join(root, "themes"))
	imageFixture := seedRestoredImageVariant(t, ctx, store, site, filesDir)
	fixture, err := json.Marshal(restorePrivateFixture{Site: site, Package: packageID, Grant: grant.ID, Checksum: file.Checksum, Image: imageFixture})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "fixture.json"), fixture, 0o600); err != nil {
		t.Fatal(err)
	}
}

func seedRestoredThemes(t *testing.T, ctx context.Context, store *storage.Store, site uuid.UUID, path string) {
	t.Helper()
	repo, err := themes.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var pinned storage.ThemeReference
	for i, version := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		ref := installRestoreTheme(t, repo, version)
		if _, err = store.SetTheme(ctx, site, int64(i), &ref); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			pinned = ref
		}
	}
	user, err := store.CreateSiteUser(ctx, site, "restore-fixture", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	session := sha256.Sum256([]byte("disposable restore fixture session"))
	if err = store.CreateUserSession(ctx, site, user, 1, session, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	typ := uuid.New()
	if err = store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ,
		Namespace: "restore", Key: "fixture", Label: "Restore fixture"}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ,
		OwnerID: user, EditorID: user, Locale: "en", Title: "Preview fixture", Slug: "restore", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	err = store.CreatePreview(ctx, storage.PreviewGrant{ID: uuid.New(), SiteID: site, ContentID: draft.ContentID,
		SessionDigest: session, TokenDigest: sha256.Sum256([]byte("disposable restore fixture preview")),
		Revision: draft.Revision, ThemeGeneration: 1, Theme: &pinned, ExpiresAt: now.Add(time.Hour)}, now)
	if err != nil {
		t.Fatal(err)
	}
}

func installRestoreTheme(t *testing.T, repo *themes.Repository, version string) storage.ThemeReference {
	t.Helper()
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "theme.json"), []byte(`{"id":"restore.fixture","version":"`+version+`","theme_api":"1.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(source, "templates"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "templates", "single.html"), []byte("<p>Restored theme fixture</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := repo.Install(source)
	if err != nil {
		t.Fatal(err)
	}
	return storage.ThemeReference{ID: release.ID, Version: release.Version, Digest: release.Digest}
}

func TestVerifyPrivateRestored(t *testing.T) {
	ctx, store, root := restoreDB(t, true)
	raw, err := os.ReadFile(filepath.Join(root, "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture restorePrivateFixture
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	filesDir, themesDir := filepath.Join(root, "blobs"), filepath.Join(root, "themes")
	dsnFile := filepath.Join(t.TempDir(), "dsn")
	if err = os.WriteFile(dsnFile, []byte(os.Getenv("PRESSPROUT_TEST_DSN")), 0o600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err = Run(ctx, []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsnFile,
		"verify", "--site-id", fixture.Site.String(), "--private-files-dir", filesDir, "--themes-dir", themesDir}, &output); err != nil {
		t.Fatal(err)
	}
	var report verificationReport
	if err = json.Unmarshal(output.Bytes(), &report); err != nil || report.Files != (verificationCounts{Verified: 2}) || report.Featured != (verificationCounts{Verified: 1}) ||
		report.Themes != (verificationCounts{Verified: 3}) {
		t.Fatalf("restored artifact verification returned %+v, %v", report, err)
	}
	verifyRestoredImageVariant(t, ctx, store, fixture.Site, filesDir, fixture.Image)
	token, _, _, err := restoreGrant(fixture.Site, fixture.Package)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := downloads.NewHandler(fixture.Site, "https://restore.example", store, filesDir)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "https://restore.example"+downloads.PathPrefix+fixture.Grant.String(), nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Range", "bytes=0-6")
	request.Header.Set("If-Range", `"`+fixture.Checksum+`"`)
	received := httptest.NewRecorder()
	handler.ServeHTTP(received, request)
	if received.Code != http.StatusPartialContent || received.Body.String() != "Private" ||
		received.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("restored grant did not resume the private version: %d %q", received.Code, received.Body.String())
	}
}

func TestVerifyArtifactClassifications(t *testing.T) {
	dir := t.TempDir()
	data := []byte("valid")
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	version := storage.PrivateFileVersion{Checksum: digest, Size: int64(len(data))}
	path := filepath.Join(dir, digest)
	var counts verificationCounts
	counts.record(downloads.VerifyBlob(t.Context(), dir, version))
	for _, contents := range [][]byte{data, []byte("wrong")} {
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
		counts.record(downloads.VerifyBlob(t.Context(), dir, version))
	}
	if counts != (verificationCounts{Missing: 1, Verified: 1, Corrupt: 1}) {
		t.Fatalf("unexpected classifications: %+v", counts)
	}
}

func TestVerifyThemeReleaseClassifications(t *testing.T) {
	dir := t.TempDir()
	repo, err := themes.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ref := installRestoreTheme(t, repo, "1.0.0")
	if err = checkThemeRelease(repo, ref); err != nil {
		t.Fatal(err)
	}
	wrong := ref
	wrong.Version = "2.0.0"
	if err = checkThemeRelease(repo, wrong); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing release returned %v", err)
	}
	wrong = ref
	wrong.Digest = strings.Repeat("0", 64)
	if err = checkThemeRelease(repo, wrong); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("incorrect pinned reference returned %v", err)
	}
	restored := filepath.Join(dir, ref.ID, ref.Version, "package", "templates", "single.html")
	if err = os.WriteFile(restored, []byte("<p>Different restored contents</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = checkThemeRelease(repo, ref); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("corrupt theme release returned %v", err)
	}
}
