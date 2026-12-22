package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A site stays in use while it is backed up. The bundle holds what the dump
// names: files deleted or replaced after the dump, but no file added after it.
func TestBackupDuringEditsContract(t *testing.T) {
	sourceDSN, targetDSN := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_BACKUP_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || sourceDSN == "" || targetDSN == "" {
		t.Skip("requires disposable native backup databases")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, sourceDSN, backupTestSource)
	checkBackupTestDSN(t, engine, targetDSN, backupTestTarget)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	private, library := filepath.Join(root, "source-private"), filepath.Join(root, "source-themes")
	must(os.Mkdir(private, 0700))
	must(os.Mkdir(library, 0700))
	credential := func(name, value string) string {
		file := filepath.Join(root, name)
		must(os.WriteFile(file, []byte(value), 0600))
		return file
	}
	sourceFile, targetFile := credential("source.dsn", sourceDSN), credential("target.dsn", targetDSN)
	cli := func(file string, args ...string) {
		t.Helper()
		must(Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", file}, args...), io.Discard))
	}
	cli(sourceFile, "migrate")
	cli(sourceFile, "site", "init", "--username", "busy-site-owner", "--password-file", credential("owner.password", uuid.NewString()))
	store, err := storage.Open(ctx, engine, sourceDSN)
	must(err)
	defer store.Close()
	installation, err := store.InstalledSite(ctx)
	must(err)
	site := installation.SiteID
	actor, err := store.CreateSiteUser(ctx, site, "busy-site-editor", "fixture-verifier", storage.UserGrant{Role: "admin"}, false)
	must(err)
	upload := func(text string) storage.PrivateFileVersion {
		t.Helper()
		version, err := downloads.Import(ctx, private, store, site, uuid.Nil, "notes.txt", "", strings.NewReader(text))
		must(err)
		return version
	}
	kept, deleted, replaced := upload("kept"), upload("deleted during the backup"), upload("replaced during the backup")
	prune := func() {
		t.Helper()
		_, err := downloads.Prune(ctx, private, store, downloads.PruneOptions{Grace: downloads.MinPruneGrace, Apply: true})
		must(err)
	}

	registry, err := modules.Compile()
	must(err)
	inventory, _, err := backupModules(registry)
	must(err)
	dump, check := siteBackupSteps(ctx, store, func(w io.Writer) error {
		if err := backup.DumpDatabase(ctx, engine, sourceDSN, w); err != nil {
			return err
		}
		must(store.DeleteMediaFile(ctx, site, deleted.FileID))
		_, err := downloads.ImportReplacement(ctx, private, store, site, replaced.FileID, actor, "notes.txt", strings.NewReader("replacement"))
		must(err)
		prune()
		return nil
	})
	var late storage.PrivateFileVersion
	bundle := filepath.Join(root, "bundle")
	must(backup.CreateVerified(ctx, bundle, private, library, site, engine, inventory, dump, func(private, themes string) error {
		late = upload("added after the files were copied")
		return check(private, themes)
	}))

	assets := filepath.Join(root, "restored-assets")
	cli(targetFile, "restore", "--input", bundle, "--assets-dir", assets)
	cli(targetFile, "restore", "finish", "--assets-dir", assets)
	restored, err := storage.Open(ctx, engine, targetDSN)
	must(err)
	defer restored.Close()
	versions, err := restored.PrivateFileVerificationPage(ctx, site, uuid.Nil)
	must(err)
	found := make(map[uuid.UUID]bool, len(versions))
	for _, version := range versions {
		found[version.ID] = true
		must(downloads.VerifyBlob(ctx, filepath.Join(assets, backup.PrivateDirectory), version))
	}
	if len(found) != 3 || !found[kept.ID] || !found[deleted.ID] || !found[replaced.ID] || found[late.ID] {
		t.Fatalf("the restored site does not match the moment of the dump: %v", found)
	}
}
