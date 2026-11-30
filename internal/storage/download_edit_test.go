package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/password"
)

// TestDownloadEditContract covers what the desk changes on a download beyond
// the HTTP contract: a new per-grant limit counts the transfers an unlimited
// grant already made, account limits move balances, notes and unbinding are
// scoped to the package, and the two migrations refuse to drop edits.
func TestDownloadEditContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	register := func(name string) PrivateFileVersion {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: digest(name + uuid.NewString()),
			Size: 100, ContentType: "application/pdf", Name: name})
		must(err)
		return version
	}
	transfer := func(grant uuid.UUID, token string) error {
		t.Helper()
		asset, err := store.AuthorizeDownload(ctx, contractSite, grant, token, "GET", false)
		if err != nil {
			return err
		}
		if err := store.AdmitDownloadTransfer(ctx, contractSite, grant, asset.AuditID, token, 200); err != nil {
			return err
		}
		return store.RecordDownloadResult(ctx, contractSite, asset.AuditID, 200, 100)
	}

	t.Run("unlimited to limited", func(t *testing.T) {
		file := register("open.pdf")
		pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: "Open", Versions: []uuid.UUID{file.ID}})
		must(err)
		token := digest("open-token")
		grant, err := store.IssueDownloadGrant(ctx, contractSite, pack, file.ID, digest("open-request"), token, time.Hour)
		must(err)
		must(transfer(grant.ID, token))
		must(transfer(grant.ID, token))
		limits := DownloadLimits{DownloadLimit: 2}
		impact, err := store.DownloadPackageLimitImpact(ctx, contractSite, pack, limits)
		if err != nil || impact.ExhaustedGrants != 1 || impact.ActiveGrants != 1 {
			t.Fatalf("impact = %+v, %v", impact, err)
		}
		if _, _, err := store.SetDownloadPackageLimits(ctx, contractSite, pack, 1, DownloadLimits{AccountDownloadLimit: 1}); !errors.Is(err, ErrDownloadAccountMode) {
			t.Fatalf("switching the account requirement: %v", err)
		}
		revision, _, err := store.SetDownloadPackageLimits(ctx, contractSite, pack, 1, limits)
		if err != nil || revision != 2 {
			t.Fatalf("limit = %d, %v", revision, err)
		}
		if err := transfer(grant.ID, token); !errors.Is(err, ErrDownloadTransferQuota) {
			t.Fatalf("a grant over its new limit transferred: %v", err)
		}
		must(store.VerifyDownloadTransferLimits(ctx))
		// Back to unlimited: the grant downloads again and counts nothing.
		if _, _, err := store.SetDownloadPackageLimits(ctx, contractSite, pack, 2, DownloadLimits{}); err != nil {
			t.Fatal(err)
		}
		must(transfer(grant.ID, token))
		must(store.VerifyDownloadTransferLimits(ctx))
		// Unchanged limits keep the revision.
		if revision, _, err = store.SetDownloadPackageLimits(ctx, contractSite, pack, 3, DownloadLimits{}); err != nil || revision != 3 {
			t.Fatalf("unchanged limits = %d, %v", revision, err)
		}
		if _, _, err = store.SetDownloadPackageLimits(ctx, contractSite, pack, 2, DownloadLimits{Quota: 1}); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale limits: %v", err)
		}
		if impact, err = store.DownloadPackageLimitImpact(ctx, contractSite, pack, DownloadLimits{Quota: 1}); err != nil || !impact.QuotaReached {
			t.Fatalf("quota impact = %+v, %v", impact, err)
		}
		must(store.RevokeDownloadPackage(ctx, contractSite, pack))
		if _, _, err = store.SetDownloadPackageLimits(ctx, contractSite, pack, 3, DownloadLimits{Quota: 1}); !errors.Is(err, ErrDownloadPackageClosed) {
			t.Fatalf("limits on a revoked package: %v", err)
		}
		if revision, err = store.SetDownloadPackageLabel(ctx, contractSite, pack, 3, "Open (revoked)"); err != nil || revision != 4 {
			t.Fatalf("renaming a revoked package = %d, %v", revision, err)
		}
	})

	t.Run("account limit", func(t *testing.T) {
		verifier, err := password.NewVerifier(uuid.NewString())
		must(err)
		account, err := store.CreateSiteUser(ctx, contractSite, "reader-"+uuid.NewString()[:8], verifier, UserGrant{Role: "translator", Locale: "en"}, false)
		must(err)
		file := register("members.pdf")
		pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: "Members", Versions: []uuid.UUID{file.ID}, AccountDownloadLimit: 3})
		must(err)
		token := digest("member-token")
		grant, err := store.IssueAccountDownloadGrant(ctx, contractSite, pack, file.ID, account, digest("member-request"), token, time.Hour)
		must(err)
		must(transfer(grant.ID, token))
		must(transfer(grant.ID, token))
		impact, err := store.DownloadPackageLimitImpact(ctx, contractSite, pack, DownloadLimits{AccountDownloadLimit: 1})
		if err != nil || impact.ExhaustedAccounts != 1 {
			t.Fatalf("account impact = %+v, %v", impact, err)
		}
		if _, _, err := store.SetDownloadPackageLimits(ctx, contractSite, pack, 1, DownloadLimits{AccountDownloadLimit: 1}); err != nil {
			t.Fatal(err)
		}
		if err := transfer(grant.ID, token); !errors.Is(err, ErrDownloadTransferQuota) {
			t.Fatalf("an account over its new limit transferred: %v", err)
		}
		must(store.VerifyDownloadAccountQuotas(ctx))
	})

	t.Run("notes and unbinding", func(t *testing.T) {
		a, b := register("a.pdf"), register("b.pdf")
		pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: "Pair", Versions: []uuid.UUID{a.ID, b.ID}})
		must(err)
		other, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: "Other", Versions: []uuid.UUID{b.ID}})
		must(err)
		if _, err := store.SetDownloadVersionNotes(ctx, contractSite, pack, b.ID, 0, "bad\x00text"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("control characters in notes: %v", err)
		}
		notes, err := store.SetDownloadVersionNotes(ctx, contractSite, pack, b.ID, 0, "Second edition.")
		if err != nil || notes.Revision != 1 {
			t.Fatalf("notes = %+v, %v", notes, err)
		}
		if notes, err = store.SetDownloadVersionNotes(ctx, contractSite, pack, b.ID, 1, "   "); err != nil || notes.Notes != "" || notes.Revision != 2 {
			t.Fatalf("cleared notes = %+v, %v", notes, err)
		}
		detail, err := store.DownloadPackage(ctx, contractSite, other)
		must(err)
		if detail.Versions[0].Notes != "" || detail.Versions[0].NotesRevision != 0 {
			t.Fatalf("notes crossed packages: %+v", detail.Versions[0])
		}
		must(store.RemoveDownloadPackageFile(ctx, contractSite, pack, a.ID))
		if err := store.RemoveDownloadPackageFile(ctx, contractSite, pack, b.ID); !errors.Is(err, ErrDownloadLastVersion) {
			t.Fatalf("removing the last version: %v", err)
		}
		if err := store.RemoveDownloadPackageFile(ctx, uuid.New(), pack, b.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unbinding across sites: %v", err)
		}
		if detail, err = store.DownloadPackage(ctx, contractSite, pack); err != nil || len(detail.Versions) != 1 || detail.Versions[0].VersionID != b.ID {
			t.Fatalf("after unbinding = %+v, %v", detail.Versions, err)
		}
	})

	t.Run("guarded downgrade", func(t *testing.T) {
		source, err := newCoreMigrationSource(engine)
		must(err)
		defer source.Close()
		for version, message := range map[uint]string{258: "retained download package edits", 259: "retained download version notes"} {
			down, _, err := source.ReadDown(version)
			must(err)
			if engine == PostgreSQL {
				script, readErr := io.ReadAll(down)
				must(readErr)
				_, err = store.db.ExecContext(ctx, string(script))
			} else {
				err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(down)
			}
			down.Close()
			if err == nil || !strings.Contains(err.Error(), message) {
				t.Fatalf("downgrade %d with edits returned %v", version, err)
			}
		}
		must(store.CheckSchema(ctx))
	})
}
