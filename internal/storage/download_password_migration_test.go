package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/password"
)

func TestDownloadPackagePasswordMigrationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const prior = 211
	migrateUpgradeFixture(t, ctx, engine, dsn, prior)
	site := uuid.New()
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	file, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{Checksum: digest("fixture"),
		Size: 7, ContentType: "text/plain", Name: "sample.txt"})
	must(err)
	pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: site, Versions: []uuid.UUID{file.ID}, Label: "Existing package"})
	must(err)
	token := digest("synthetic bearer")
	grant, err := store.IssueDownloadGrant(ctx, site, pack, file.ID, digest("synthetic request"), token, time.Hour)
	must(err)
	must(Migrate(ctx, engine, dsn))
	gate, err := store.DownloadPackagePasswordStatus(ctx, site, pack)
	must(err)
	if gate.Version != 0 || gate.Enabled {
		t.Fatal("upgrade imposed a password on a retained package")
	}
	if _, err := store.AuthorizeDownload(ctx, site, grant.ID, token, "HEAD", false); err != nil {
		t.Fatal("upgrade invalidated a retained bearer")
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, prior)
	must(Migrate(ctx, engine, dsn))
	verifier, err := password.NewVerifier("synthetic fixture package proof")
	must(err)
	_, err = store.SetDownloadPackagePassword(ctx, site, pack, 0, verifier)
	must(err)

	db, err := openPool(engine, dsn, true)
	must(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	must(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	assertGuard := func() {
		t.Helper()
		down, _, err := source.ReadDown(212)
		must(err)
		err = driver.Run(down)
		must(down.Close())
		if err == nil || !strings.Contains(err.Error(), "retained download package password policies") {
			t.Fatalf("populated downgrade did not guard the retained version: %v", err)
		}
	}
	// Run the exact guarded DDL without dirtying the healthy migration journal.
	assertGuard()
	_, err = store.SetDownloadPackagePassword(ctx, site, pack, 1, "")
	must(err)
	assertGuard()
	must(store.CheckSchema(ctx))
	must(store.VerifyDownloadPackagePasswords(ctx))
	t.Log("populated 211 upgrade, empty-policy downgrade, and retained active/cleared guards passed")
}
