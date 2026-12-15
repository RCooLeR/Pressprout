package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestBundleStagesPrivateBlobsAndThemeDependencies(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "blobs")
	releases := filepath.Join(dir, "releases")
	destination := filepath.Join(dir, "export")
	stage := filepath.Join(dir, "stage")
	blob := "synthetic private bytes"
	checksum := bundleTestHash(blob)
	bundleTestWrite(t, filepath.Join(private, checksum), blob)
	bundleTestWrite(t, filepath.Join(private, ".upload-pending"), "ignored upload")
	bundleTestWrite(t, filepath.Join(private, "unmanaged"), "ignored file")
	repository, err := themes.Open(releases)
	if err != nil {
		t.Fatal(err)
	}
	parentSource := filepath.Join(dir, "parent-package")
	bundleTestWrite(t, filepath.Join(parentSource, "theme.json"),
		`{"id":"backup.parent","version":"1.0.0","theme_api":"1.0.0","assets":{"style.css":"assets/styles/site.css"}}`)
	bundleTestWrite(t, filepath.Join(parentSource, "assets", "styles", "site.css"), "body { color: black }")
	parent, err := repository.Install(parentSource)
	if err != nil {
		t.Fatal(err)
	}
	childSource := filepath.Join(dir, "child-package")
	bundleTestWrite(t, filepath.Join(childSource, "theme.json"),
		`{"id":"backup.child","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"backup.parent","version":"1.0.0"}}`)
	child, err := repository.Install(childSource)
	if err != nil {
		t.Fatal(err)
	}
	bundleTestWrite(t, filepath.Join(releases, parent.ID, ".install-ignored", "secret"), "ignored install temp")
	bundleTestWrite(t, filepath.Join(releases, parent.ID, parent.Version, "unmanaged"), "ignored release-side file")
	modules := []Module{{ID: "sample.extension", Version: "1.2.3", SHA256: bundleTestHash("module manifest")}}
	site := uuid.New()
	ctx := t.Context()
	const dumpBytes = "synthetic database dump"
	err = Create(ctx, destination, private, releases, site, storage.PostgreSQL, modules, func(w io.Writer) error {
		bundleTestAbsent(t, filepath.Join(destination, manifestFile))
		return bundleTestDump(dumpBytes)(w)
	})
	if err != nil {
		t.Fatal(err)
	}
	bundleTestAbsent(t, filepath.Join(destination, ".manifest"))
	bundle, err := Open(ctx, destination)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.SiteID != site || bundle.Engine != storage.PostgreSQL || !slices.Equal(bundle.Modules, modules) {
		t.Fatalf("unexpected bundle metadata: %+v", bundle)
	}
	file, err := bundle.Stage(ctx, stage)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write([]byte("cannot write")); err == nil {
		t.Fatal("staged dump descriptor is writable")
	}
	dump, err := io.ReadAll(file)
	if err != nil || string(dump) != dumpBytes {
		t.Fatalf("unexpected staged dump: %q, %v", dump, err)
	}
	bundleTestRead(t, filepath.Join(stage, PrivateDirectory, checksum), blob)
	bundleTestRead(t, filepath.Join(stage, ThemesDirectory, parent.ID, parent.Version, "package", "assets", "styles", "site.css"), "body { color: black }")
	for _, root := range []string{destination, stage} {
		bundleTestAbsent(t, filepath.Join(root, PrivateDirectory, ".upload-pending"))
		bundleTestAbsent(t, filepath.Join(root, PrivateDirectory, "unmanaged"))
		bundleTestAbsent(t, filepath.Join(root, ThemesDirectory, parent.ID, ".install-ignored"))
		bundleTestAbsent(t, filepath.Join(root, ThemesDirectory, parent.ID, parent.Version, "unmanaged"))
	}
	staged, err := themes.Open(filepath.Join(stage, ThemesDirectory))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := staged.Validate(child.Reference); err != nil {
		t.Fatalf("staged child release lost its exact parent dependency: %v", err)
	}
	bundleTestWrite(t, filepath.Join(releases, parent.ID, parent.Version, "package", "unmanaged"), "unexpected package file")
	invalid := filepath.Join(dir, "invalid-export")
	if err := Create(ctx, invalid, private, releases, site, storage.PostgreSQL, nil, bundleTestDump(dumpBytes)); err == nil {
		t.Fatal("created backup from a modified package with an unmanaged file")
	}
	bundleTestAbsent(t, invalid)
}

func TestBundleRejectsTamperingAndExistingDestinations(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	destination := filepath.Join(dir, "backup")
	stage := filepath.Join(dir, "stage")
	private := filepath.Join(dir, "private")
	blobPath := filepath.Join(PrivateDirectory, bundleTestHash("blob"))
	bundleTestWrite(t, filepath.Join(dir, blobPath), "blob")
	site := uuid.New()
	if err := Create(ctx, destination, private, filepath.Join(dir, "missing"), site, storage.MySQL, nil, bundleTestDump("dump")); err != nil {
		t.Fatal(err)
	}
	if err := Create(ctx, destination, "", "", site, storage.MySQL, nil, bundleTestDump("replacement")); err == nil {
		t.Fatal("allowed overwriting a completed bundle")
	}
	bundle, err := Open(ctx, destination)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bundle.Stage(ctx, filepath.Join(destination, "nested")); err == nil {
		t.Fatal("allowed stage inside bundle")
	}
	for _, name := range []string{dumpFile, blobPath} {
		file := filepath.Join(destination, name)
		bundleTestWrite(t, file, "xxxx")
		if _, err := bundle.Stage(ctx, stage); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatalf("tampering of %q returned %v", name, err)
		}
		bundleTestAbsent(t, stage)
		data := "dump"
		if name != dumpFile {
			data = "blob"
		}
		bundleTestWrite(t, file, data)
	}
	bundleTestWrite(t, filepath.Join(stage, "marker"), "existing")
	if _, err := bundle.Stage(ctx, stage); err == nil {
		t.Fatal("allowed overwriting an existing staging directory")
	}
	bundleTestRead(t, filepath.Join(stage, "marker"), "existing")
}

func TestBundleRejectsUnsafeManifestAndFailedCreate(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "bundle")
	site := uuid.New()
	ctx := t.Context()
	dumpErr := errors.New("dump failed")
	if err := Create(ctx, destination, "", "", site, storage.MariaDB, nil, func(w io.Writer) error {
		_, _ = w.Write([]byte("partial"))
		return dumpErr
	}); !errors.Is(err, dumpErr) {
		t.Fatalf("failed dump returned %v", err)
	}
	bundleTestAbsent(t, destination)
	if err := Create(ctx, destination, filepath.Join(destination, "blobs"), "", site, storage.MariaDB, nil, bundleTestDump("dump")); err == nil {
		t.Fatal("allowed overlapping missing paths")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := Create(canceled, destination, "", "", site, storage.MariaDB, nil, bundleTestDump("dump")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled create returned %v", err)
	}
	bundleTestAbsent(t, destination)
	if err := Create(ctx, destination, "", "", site, storage.MariaDB, nil, bundleTestDump("dump")); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(destination, manifestFile)
	encoded, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, encoded string
	}{
		{"duplicate field", strings.Replace(string(encoded), `"version":1`, `"version":1,"version":1`, 1)},
		{"unknown field", strings.Replace(string(encoded), `"version":1`, `"version":1,"extra":true`, 1)},
		{"traversal", strings.Replace(string(encoded), inventoryFile, "../"+inventoryFile, 1)},
		{"no module inventory", strings.Replace(string(encoded), `"modules":[]`, `"modules":null`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.encoded == string(encoded) {
				t.Fatal("manifest mutation had no effect")
			}
			bundleTestWrite(t, manifestPath, tc.encoded)
			if _, err := Open(ctx, destination); err == nil {
				t.Fatal("invalid manifest was accepted")
			}
		})
	}
	var manifest bundleManifest
	if err := json.Unmarshal(encoded, &manifest); err != nil {
		t.Fatal(err)
	}
	original := string(bundleTestReadBytes(t, filepath.Join(destination, inventoryFile)))
	bundleTestWrite(t, manifestPath, string(encoded))
	bundleTestWrite(t, filepath.Join(destination, inventoryFile), strings.Replace(
		original, bundleTestHash("dump"), bundleTestHash("other bytes"), 1))
	if _, err := Open(ctx, destination); err == nil || !strings.Contains(err.Error(), "inventory checksum mismatch") {
		t.Fatalf("inventory-only tampering returned %v", err)
	}
	for _, tc := range []struct {
		name, inventory string
	}{
		{"duplicate file", original + original},
		{"entry traversal", strings.Replace(original, dumpFile, "../"+dumpFile, 1)},
		{"invalid digest", strings.Replace(original, bundleTestHash("dump"), strings.Repeat("Z", 64), 1)},
		{"invalid JSON", "{\n"},
		{"oversized line", strings.Repeat(" ", maxInventoryLineBytes)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundleTestInventory(t, destination, manifest, tc.inventory)
			if _, err := Open(ctx, destination); err == nil {
				t.Fatal("invalid inventory was accepted")
			}
		})
	}
}

func TestBundleStageRejectsRepeatedPrivateFile(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	private := filepath.Join(dir, "private")
	destination := filepath.Join(dir, "backup")
	stage := filepath.Join(dir, "stage")
	bundleTestWrite(t, filepath.Join(private, bundleTestHash("blob")), "blob")
	if err := Create(ctx, destination, private, "", uuid.New(), storage.MySQL, nil, bundleTestDump("dump")); err != nil {
		t.Fatal(err)
	}
	var manifest bundleManifest
	if err := json.Unmarshal(bundleTestReadBytes(t, filepath.Join(destination, manifestFile)), &manifest); err != nil {
		t.Fatal(err)
	}
	inventory := string(bundleTestReadBytes(t, filepath.Join(destination, inventoryFile)))
	_, blobRecord, _ := strings.Cut(inventory, "\n")
	bundleTestInventory(t, destination, manifest, inventory+blobRecord)
	bundle, err := Open(ctx, destination)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bundle.Stage(ctx, stage); err == nil {
		t.Fatal("allowed staging a duplicate blob target")
	}
	bundleTestAbsent(t, stage)
}

func bundleTestInventory(t *testing.T, root string, manifest bundleManifest, inventory string) {
	t.Helper()
	manifest.Inventory.Size = int64(len(inventory))
	manifest.Inventory.SHA256 = bundleTestHash(inventory)
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	bundleTestWrite(t, filepath.Join(root, manifestFile), string(body))
	bundleTestWrite(t, filepath.Join(root, inventoryFile), inventory)
}

func bundleTestReadBytes(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestBundleRejectsAReferencedSymlink(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "backup")
	if err := Create(t.Context(), destination, "", "", uuid.New(), storage.PostgreSQL, nil, bundleTestDump("dump")); err != nil {
		t.Fatal(err)
	}
	bundle, err := Open(t.Context(), destination)
	if err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(dir, "same-data")
	bundleTestWrite(t, sibling, "dump")
	if err := os.Remove(filepath.Join(destination, dumpFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sibling, filepath.Join(destination, dumpFile)); err != nil {
		t.Skipf("host cannot create test symlinks: %v", err)
	}
	stage := filepath.Join(dir, "stage")
	if _, err := bundle.Stage(t.Context(), stage); err == nil {
		t.Fatal("staged a symlink with otherwise valid bytes")
	}
	bundleTestAbsent(t, stage)
}

func bundleTestDump(data string) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, data)
		return err
	}
}

func bundleTestHash(data string) string {
	hash := sha256.Sum256([]byte(data))
	return hex.EncodeToString(hash[:])
}

func bundleTestWrite(t *testing.T, name, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func bundleTestRead(t *testing.T, name, want string) {
	t.Helper()
	got, err := os.ReadFile(name)
	if err != nil || string(got) != want {
		t.Fatalf("read %q = %q, %v; want %q", name, got, err, want)
	}
}

func bundleTestAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %q to be absent, got %v", name, err)
	}
}

func TestBundleRejectsMissingReferencesBeforeCompletion(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "backup")
	missing := errors.New("missing referenced blob")
	err := CreateVerified(t.Context(), folder, "", "", uuid.New(), storage.PostgreSQL, nil, func(w io.Writer) error {
		_, err := io.WriteString(w, "synthetic dump")
		return err
	}, func(private, themes string) error {
		if private != filepath.Join(folder, PrivateDirectory) || themes != filepath.Join(folder, ThemesDirectory) {
			t.Fatalf("unexpected copied paths %q, %q", private, themes)
		}
		if _, err := os.Stat(filepath.Join(folder, manifestFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("manifest visible before verification: %v", err)
		}
		return missing
	})
	if !errors.Is(err, missing) {
		t.Fatalf("wanted reference failure, got %v", err)
	}
	if _, err := os.Stat(folder); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed bundle remains: %v", err)
	}
}
