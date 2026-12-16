package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/password"
)

// TestDownloadEditContract covers what the desk changes on a download beyond
// the HTTP contract: a new per-grant limit counts the transfers an unlimited
// grant already made, account limits move balances, and notes and unbinding are
// scoped to the package.
func TestDownloadEditContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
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

	t.Run("public version and restrictions", func(t *testing.T) {
		file, other := register("public.pdf"), register("other.pdf")
		pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: "Release", Versions: []uuid.UUID{file.ID, other.ID}})
		must(err)
		check := func(got, want error) {
			t.Helper()
			if !errors.Is(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
		set := func(id uuid.UUID, revision int64) error {
			return store.SetPublicDownload(ctx, contractSite, pack, id, revision)
		}
		check(store.CheckPublicDownload(ctx, contractSite, pack, file.ID), ErrNotFound)
		check(set(uuid.New(), 1), ErrNotFound)
		must(set(file.ID, 1))
		must(set(file.ID, 2))
		page, err := store.QueryDownloadPackages(ctx, contractSite, DownloadPackageQuery{Search: "Release", Limit: 10})
		must(err)
		if len(page.Items) != 1 || page.Items[0].PublicVersionID == nil || *page.Items[0].PublicVersionID != file.ID {
			t.Fatalf("public package list %+v", page)
		}
		check(set(other.ID, 1), ErrConflict)
		check(store.RemoveDownloadPackageFile(ctx, contractSite, pack, file.ID), ErrDownloadVersionPublic)
		check(store.CheckPublicDownload(ctx, uuid.New(), pack, file.ID), ErrNotFound)
		check(store.CheckPublicDownload(ctx, contractSite, pack, other.ID), ErrNotFound)
		first, err := store.AuthorizePublicDownload(ctx, contractSite, pack, "GET", true)
		must(err)
		must(store.RecordDownloadResult(ctx, contractSite, first.AuditID, 206, 10))
		must(set(other.ID, 2))
		check(store.CheckPublicDownload(ctx, contractSite, pack, file.ID), ErrNotFound)
		must(store.CheckPublicDownload(ctx, contractSite, pack, other.ID))
		detail, err := store.DownloadPackage(ctx, contractSite, pack)
		must(err)
		if detail.Transfers != 1 || detail.GrantsIssued != 0 || detail.PublicVersionID == nil || *detail.PublicVersionID != other.ID {
			t.Fatalf("public transfers %+v", detail)
		}
		for _, version := range detail.Versions {
			if (version.VersionID == file.ID) != (version.Transfers == 1) {
				t.Fatalf("transfer counted against wrong version %+v", version)
			}
		}
		log, err := store.DownloadLog(ctx, contractSite, DownloadLogQuery{PackageID: pack, Event: "get", From: time.Now().Add(-time.Hour), Until: time.Now().Add(time.Hour), Limit: 10})
		must(err)
		if len(log.Items) != 1 || log.Items[0].GrantID != nil || log.Items[0].FileName != file.Name || !log.Items[0].RangeRequested {
			t.Fatalf("public audit %+v", log)
		}
		verifier, err := password.NewVerifier(uuid.NewString())
		must(err)
		_, err = store.SetDownloadPackagePassword(ctx, contractSite, pack, 0, verifier)
		must(err)
		check(set(other.ID, 4), ErrDownloadRestricted)
		_, err = store.SetDownloadPackagePassword(ctx, contractSite, pack, 1, "")
		must(err)
		check(store.CheckPublicDownload(ctx, contractSite, pack, other.ID), ErrNotFound)
		must(set(file.ID, 4))
		_, _, err = store.SetDownloadPackageLimits(ctx, contractSite, pack, 5, DownloadLimits{DownloadLimit: 1})
		must(err)
		check(set(file.ID, 6), ErrDownloadRestricted)
		check(store.CheckPublicDownload(ctx, contractSite, pack, file.ID), ErrNotFound)
		_, _, err = store.SetDownloadPackageLimits(ctx, contractSite, pack, 6, DownloadLimits{})
		must(err)
		check(store.CheckPublicDownload(ctx, contractSite, pack, file.ID), ErrNotFound)
		must(set(file.ID, 7))
		must(store.RevokeDownloadPackage(ctx, contractSite, pack))
		check(store.CheckPublicDownload(ctx, contractSite, pack, file.ID), ErrNotFound)
		check(set(file.ID, 8), ErrDownloadPackageClosed)
	})

	t.Run("archive and replace at capacity", func(t *testing.T) {
		versions := make([]uuid.UUID, MaxDownloadPackageFiles)
		for i := range versions {
			versions[i] = register("guide.pdf").ID
		}
		pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: "Guide editions", Versions: versions})
		must(err)
		must(store.SetPublicDownload(ctx, contractSite, pack, versions[1], 1))
		old := versions[0]
		token := digest("edition-token")
		grant, err := store.IssueDownloadGrant(ctx, contractSite, pack, old, digest("edition-request"), token, time.Hour)
		must(err)
		must(transfer(grant.ID, token))
		if err := store.RemoveDownloadPackageFile(ctx, contractSite, pack, old); !errors.Is(err, ErrDownloadVersionGranted) {
			t.Fatalf("live grant: %v", err)
		}
		must(store.RevokeDownloadGrant(ctx, contractSite, grant.ID))
		must(store.RemoveDownloadPackageFile(ctx, contractSite, pack, old))
		if _, err := store.IssueDownloadGrant(ctx, contractSite, pack, old, digest("archive-request"), digest("archive-token"), time.Hour); !errors.Is(err, ErrNotFound) {
			t.Fatalf("archived grant: %v", err)
		}
		if err := store.SetPublicDownload(ctx, contractSite, pack, old, 2); !errors.Is(err, ErrNotFound) {
			t.Fatalf("archived public: %v", err)
		}
		next := register("guide.pdf").ID
		must(store.AddDownloadPackageFile(ctx, contractSite, pack, next))
		must(store.SetPublicDownload(ctx, contractSite, pack, next, 2))
		must(store.CheckPublicDownload(ctx, contractSite, pack, next))
		detail, err := store.DownloadPackage(ctx, contractSite, pack)
		must(err)
		if detail.VersionCount != MaxDownloadPackageFiles || len(detail.Versions) != MaxDownloadPackageFiles || detail.Transfers != 1 {
			t.Fatal("incorrect release counts")
		}
		log, err := store.DownloadLog(ctx, contractSite, DownloadLogQuery{PackageID: pack, Event: "get", From: time.Now().Add(-time.Hour), Until: time.Now().Add(time.Hour), Limit: 10})
		must(err)
		if len(log.Items) != 1 || log.Items[0].VersionID == nil || *log.Items[0].VersionID != old {
			t.Fatalf("lost archive history: %+v", log)
		}
		must(store.RemoveDownloadPackageFile(ctx, contractSite, pack, versions[1]))
		must(store.AddDownloadPackageFile(ctx, contractSite, pack, old))
		must(store.SetPublicDownload(ctx, contractSite, pack, old, 3))
	})

	t.Run("restore grant limit", func(t *testing.T) {
		file := register("eight.pdf")
		pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: "Eight", Versions: []uuid.UUID{file.ID}, DownloadLimit: 10})
		must(err)
		token := digest("eight-token")
		grant, err := store.IssueDownloadGrant(ctx, contractSite, pack, file.ID, digest("eight-request"), token, time.Hour)
		must(err)
		for range 8 {
			must(transfer(grant.ID, token))
		}
		for i, limit := range []int64{2, 10} {
			_, _, err := store.SetDownloadPackageLimits(ctx, contractSite, pack, int64(i+1), DownloadLimits{DownloadLimit: limit})
			must(err)
		}
		for range 2 {
			must(transfer(grant.ID, token))
		}
		if err := transfer(grant.ID, token); !errors.Is(err, ErrDownloadTransferQuota) {
			t.Fatalf("extra grant transfer: %v", err)
		}
	})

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
		pack, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, Label: "Members", Versions: []uuid.UUID{file.ID}, AccountDownloadLimit: 10})
		must(err)
		token := digest("member-token")
		grant, err := store.IssueAccountDownloadGrant(ctx, contractSite, pack, file.ID, account, digest("member-request"), token, time.Hour)
		must(err)
		secondToken := digest("second-member-token")
		second, err := store.IssueAccountDownloadGrant(ctx, contractSite, pack, file.ID, account, digest("second-member-request"), secondToken, time.Hour)
		must(err)
		for range 4 {
			must(transfer(grant.ID, token))
			must(transfer(second.ID, secondToken))
		}
		impact, err := store.DownloadPackageLimitImpact(ctx, contractSite, pack, DownloadLimits{AccountDownloadLimit: 2})
		if err != nil || impact.ExhaustedAccounts != 1 {
			t.Fatalf("account impact = %+v, %v", impact, err)
		}
		if _, _, err := store.SetDownloadPackageLimits(ctx, contractSite, pack, 1, DownloadLimits{AccountDownloadLimit: 2}); err != nil {
			t.Fatal(err)
		}
		if err := transfer(grant.ID, token); !errors.Is(err, ErrDownloadTransferQuota) {
			t.Fatalf("an account over its new limit transferred: %v", err)
		}
		_, _, err = store.SetDownloadPackageLimits(ctx, contractSite, pack, 2, DownloadLimits{AccountDownloadLimit: 10})
		must(err)
		must(transfer(grant.ID, token))
		must(transfer(second.ID, secondToken))
		if err := transfer(grant.ID, token); !errors.Is(err, ErrDownloadTransferQuota) {
			t.Fatalf("extra account transfer: %v", err)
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
}
