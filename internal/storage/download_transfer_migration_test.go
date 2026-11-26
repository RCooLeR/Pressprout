package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDownloadTransferLimitMigrationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const prior = 197
	migrateUpgradeFixture(t, ctx, engine, dsn, prior)
	site, pkg, grant := uuid.New(), uuid.New(), uuid.New()
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	file, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		Checksum: digest("sample"), Size: 6, ContentType: "text/plain", Name: "sample.txt",
	})
	must(err)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		must(err)
	}
	expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	exec(`INSERT INTO download_packages(site_id,package_id,label,generation,grant_quota,grants_issued,revoked)
		VALUES (?,?,?,1,1,1,false)`, store.id(site), store.id(pkg), "Legacy package")
	exec(`INSERT INTO download_package_files(site_id,package_id,version_id) VALUES (?,?,?)`,
		store.id(site), store.id(pkg), store.id(file.ID))
	exec(`INSERT INTO download_grants(site_id,grant_id,package_id,version_id,generation,request_digest,token_digest,expires_at,revoked)
		VALUES (?,?,?,?,1,?,?,?,false)`, store.id(site), store.id(grant), store.id(pkg), store.id(file.ID),
		digest("legacy request"), digest("legacy bearer"), expiry)
	must(Migrate(ctx, engine, dsn))
	legacy, err := store.IssueDownloadGrant(ctx, site, pkg, file.ID, digest("legacy request"), digest("legacy bearer"), time.Hour)
	must(err)
	if legacy.ID != grant || legacy.DownloadLimit != 0 || !legacy.ExpiresAt.Equal(expiry) {
		t.Fatal("migration changed the existing grant")
	}
	asset, err := store.AuthorizeDownload(ctx, site, grant, digest("legacy bearer"), "GET", false)
	must(err)
	if asset.Limited || asset.ID != file.ID {
		t.Fatal("migration limited the existing entitlement or changed its file")
	}
	if engine == PostgreSQL {
		// Another server has authorized a request and is about to commit its
		// audit. Its foreign keys check the identities of this package and grant.
		// Admission updates counters and must be able to run while that read holds.
		pending, err := store.db.BeginTx(ctx, nil)
		must(err)
		defer pending.Rollback()
		_, err = store.insertDownloadAudit(ctx, pending, site, pkg, grant, "get", false)
		must(err)
		bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = store.AdmitDownloadTransfer(bounded, site, grant, asset.AuditID, digest("legacy bearer"), 200)
		cancel()
		must(err)
		must(pending.Rollback())
	}
	must(store.RecordDownloadResult(ctx, site, asset.AuditID, 200, 6))
	migrateUpgradeFixture(t, ctx, engine, dsn, prior)
	var status, written int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT status_code,bytes_written FROM download_audit WHERE site_id=? AND audit_id=?`),
		store.id(site), store.id(asset.AuditID)).Scan(&status, &written))
	if status != 200 || written != 6 {
		t.Fatal("downgrading the unconfigured database lost a legacy delivery receipt")
	}
	must(Migrate(ctx, engine, dsn))
	limited, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: site, Label: "Capped package",
		Versions: []uuid.UUID{file.ID}, DownloadLimit: 1})
	must(err)
	capped, err := store.IssueDownloadGrant(ctx, site, limited, file.ID, digest("capped request"), digest("capped bearer"), time.Hour)
	must(err)
	asset, err = store.AuthorizeDownload(ctx, site, capped.ID, digest("capped bearer"), "GET", true)
	must(err)
	if engine == PostgreSQL {
		must(store.AdmitDownloadTransfer(ctx, site, capped.ID, asset.AuditID, digest("capped bearer"), 206))
	} else {
		// InnoDB authorization's audit foreign key takes a shared package lock.
		// Admission must be able to read that same package while charging the
		// grant without waiting to acquire an unnecessary exclusive package lock.
		pending, err := store.db.BeginTx(ctx, nil)
		must(err)
		defer pending.Rollback()
		var packageID uuid.UUID
		must(pending.QueryRowContext(ctx, store.bind(`SELECT package_id FROM download_packages
			WHERE site_id=? AND package_id=? LOCK IN SHARE MODE`), store.id(site), store.id(limited)).Scan(&packageID))
		bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = store.AdmitDownloadTransfer(bounded, site, capped.ID, asset.AuditID, digest("capped bearer"), 206)
		cancel()
		must(err)
		must(pending.Rollback())
	}
	db, err := openPool(engine, dsn, true)
	must(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	must(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	// Execute the exact embedded statements without marking the otherwise
	// healthy test journal dirty when the intentional preflight guard rejects.
	for _, version := range []uint{199, 198} {
		down, _, err := source.ReadDown(version)
		must(err)
		err = driver.Run(down)
		must(down.Close())
		if err == nil || !strings.Contains(err.Error(), "retained download transfer limits") {
			t.Fatalf("migration %d downgrade did not guard retained limits: %v", version, err)
		}
	}
	must(store.CheckSchema(ctx))
	var used int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT downloads_used FROM download_grants WHERE site_id=? AND grant_id=?`),
		store.id(site), store.id(capped.ID)).Scan(&used))
	if used != 1 {
		t.Fatal("guarded downgrade lost transfer usage")
	}
	must(store.VerifyDownloadTransferLimits(ctx))
	t.Log("populated schema 197 upgraded and could downgrade unconfigured; configured limits guarded both downgrade steps")
}
