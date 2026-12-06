package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDownloadTransferLimitContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site := uuid.New()
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	file, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		Checksum: digest("sample"), Size: 6, ContentType: "text/plain", Name: "sample.txt",
	})
	must(err)
	limited, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: site, Label: "Capped package",
		Versions: []uuid.UUID{file.ID}, DownloadLimit: 1})
	must(err)
	capped, err := store.IssueDownloadGrant(ctx, site, limited, file.ID, digest("capped request"), digest("capped bearer"), time.Hour)
	must(err)
	asset, err := store.AuthorizeDownload(ctx, site, capped.ID, digest("capped bearer"), "GET", true)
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
	must(store.CheckSchema(ctx))
	var used int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT downloads_used FROM download_grants WHERE site_id=? AND grant_id=?`),
		store.id(site), store.id(capped.ID)).Scan(&used))
	if used != 1 {
		t.Fatal("admission lost transfer usage")
	}
	must(store.VerifyDownloadTransferLimits(ctx))
}
