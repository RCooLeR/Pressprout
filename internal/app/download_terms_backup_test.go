package app

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Restore both a grant with a receipt and one still awaiting acceptance.
// Losing the receipt denies a legitimate reader, while losing the requirement
// permits the second reader to retrieve a file without accepting it.
func prepareDownloadTermsBackup(t *testing.T, source *storage.Store, site, file, operator uuid.UUID) func(*storage.Store) {
	t.Helper()
	ctx := t.Context()
	const initial = "Attribution required.\n"
	const updated = "Вкажіть джерело.\nInclude the source.\n"
	pkg, err := source.CreateDownloadPackage(ctx, storage.DownloadPackageInput{
		SiteID: site, Label: "Download terms restore", Versions: []uuid.UUID{file}, Quota: 2, Terms: initial,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := []byte(uuid.NewString())
	issue := func(label string) (uuid.UUID, string) {
		t.Helper()
		_, request, digest, err := downloads.GrantCredentials(key, site, pkg, label)
		if err != nil {
			t.Fatal(err)
		}
		grant, err := source.IssueDownloadGrant(ctx, site, pkg, file, request, digest, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return grant.ID, digest
	}
	accepted, acceptedDigest := issue("agreed")
	pending, pendingDigest := issue("awaiting")
	if _, err := source.AcceptDownloadTerms(ctx, site, accepted, acceptedDigest, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := source.SetDownloadPackageTerms(ctx, site, pkg, operator, 1, updated); err != nil {
		t.Fatal(err)
	}
	if _, err := source.AcceptDownloadTerms(ctx, site, accepted, acceptedDigest, 2); err != nil {
		t.Fatal(err)
	}
	return func(restored *storage.Store) {
		t.Helper()
		for version, text := range []string{initial, updated} {
			terms, err := restored.DownloadPackageTerms(ctx, site, pkg, int64(version+1))
			if err != nil || terms.Version != int64(version+1) || terms.Text != text || terms.Acceptances != 1 {
				t.Fatalf("restored terms version %d does not match the source: %v", version+1, err)
			}
		}
		active, err := restored.DownloadGrantTerms(ctx, site, accepted, acceptedDigest)
		if err != nil || !active.Accepted || active.Text != updated || active.Version != 2 {
			t.Fatalf("restored grant lost its current acceptance: %v", err)
		}
		waiting, err := restored.DownloadGrantTerms(ctx, site, pending, pendingDigest)
		if err != nil || waiting.Accepted || waiting.Text != updated || waiting.Version != 2 {
			t.Fatalf("restored pending grant changed state: %v", err)
		}
		if _, err := restored.AuthorizeDownload(ctx, site, pending, pendingDigest, "HEAD", false); !errors.Is(err, storage.ErrDownloadTermsRequired) {
			t.Fatalf("restored file gate returned %v for a pending grant", err)
		}
	}
}
