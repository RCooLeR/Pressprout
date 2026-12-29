package app

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// This isolated native contract verifies the consent tables through both an
// original dump and a fresh backup of the restored installation.
func TestConsentBackupContract(t *testing.T) {
	sourceDSN, targetDSN, repeatDSN := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_BACKUP_DSN"), os.Getenv("PRESSPROUT_TEST_BACKUP_REPEAT_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || sourceDSN == "" || targetDSN == "" || repeatDSN == "" {
		t.Skip("requires disposable native backup databases")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, sourceDSN, backupTestSource)
	checkBackupTestDSN(t, engine, targetDSN, backupTestTarget)
	checkBackupTestDSN(t, engine, repeatDSN, backupTestRepeat)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	credential := func(name, value string) string {
		file := filepath.Join(root, name)
		must(os.WriteFile(file, []byte(value), 0600))
		return file
	}
	sourceFile, targetFile, repeatFile := credential("source.dsn", sourceDSN), credential("target.dsn", targetDSN), credential("repeat.dsn", repeatDSN)
	cli := func(file string, args ...string) {
		t.Helper()
		must(Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", file}, args...), io.Discard))
	}
	cli(sourceFile, "migrate")
	cli(sourceFile, "site", "init", "--username", "consent-backup-owner", "--password-file", credential("owner.password", uuid.NewString()), "--modules", "all")
	source, err := storage.Open(ctx, engine, sourceDSN)
	must(err)
	defer source.Close()
	installation, err := source.InstalledSite(ctx)
	must(err)
	site, host, kind := installation.SiteID, installation.HostID, uuid.New()
	actor, err := source.CreateSiteUser(ctx, site, "consent-fixture-operator", "fixture-verifier", storage.UserGrant{Role: "admin"}, false)
	must(err)
	withoutClosingSlash(t, source, site)
	must(source.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "consent", Key: "article", Label: "Article"}))
	private, library := filepath.Join(root, "source-private"), filepath.Join(root, "source-themes")
	must(os.Mkdir(private, 0700))
	must(os.Mkdir(library, 0700))
	inspect := prepareMeasurementBackup(t, ctx, source, site, host, kind, actor, library)
	bundle := filepath.Join(root, "original-bundle")
	cli(sourceFile, "backup", "--output", bundle, "--private-files-dir", private, "--themes-dir", library)
	assets := filepath.Join(root, "restored-assets")
	cli(targetFile, "restore", "--input", bundle, "--assets-dir", assets)
	cli(targetFile, "restore", "finish", "--assets-dir", assets)
	restored, err := storage.Open(ctx, engine, targetDSN)
	must(err)
	defer restored.Close()
	inspect(restored, filepath.Join(assets, "themes"))
	must(restored.VerifyConsent(ctx))
	nextBundle := filepath.Join(root, "next-bundle")
	cli(targetFile, "backup", "--output", nextBundle, "--private-files-dir", filepath.Join(assets, "private"), "--themes-dir", filepath.Join(assets, "themes"))
	nextAssets := filepath.Join(root, "repeated-assets")
	cli(repeatFile, "restore", "--input", nextBundle, "--assets-dir", nextAssets)
	cli(repeatFile, "restore", "finish", "--assets-dir", nextAssets)
	repeated, err := storage.Open(ctx, engine, repeatDSN)
	must(err)
	defer repeated.Close()
	inspect(repeated, filepath.Join(nextAssets, "themes"))
	must(repeated.VerifyConsent(ctx))
}
