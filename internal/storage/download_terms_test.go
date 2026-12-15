package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNormalizeDownloadTerms(t *testing.T) {
	exact := "  First line\r\n\tДругий рядок  "
	for _, test := range []struct {
		input, want string
	}{
		{"\t\r\n\u00a0", ""},
		{exact, exact},
		{strings.Repeat("і", MaxDownloadTermsBytes/2), strings.Repeat("і", MaxDownloadTermsBytes/2)},
	} {
		got, err := normalizeDownloadTerms(test.input)
		if err != nil || got != test.want {
			t.Fatalf("normalize valid text of %d bytes: %v", len(test.input), err)
		}
	}
	for _, input := range []string{strings.Repeat("x", MaxDownloadTermsBytes+1), "x\x00", "x\x7f", "x\x85", string([]byte{255})} {
		if _, err := normalizeDownloadTerms(input); !errors.Is(err, ErrInvalid) {
			t.Fatalf("normalize invalid text of %d bytes: %v", len(input), err)
		}
	}
}

func TestDownloadTermsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wantErr := func(got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	digest := func(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
	site, foreign := uuid.New(), uuid.New()
	admin, err := s.CreateSiteUser(ctx, site, "terms-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	editor, err := s.CreateSiteUser(ctx, site, "terms-editor", "fixture-verifier", UserGrant{Role: "editor"}, false)
	must(err)
	file, err := s.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{Checksum: digest("file"), Size: 46, ContentType: "application/pdf", Name: "terms.pdf"})
	must(err)
	create := func(label string, contentID uuid.UUID, terms string) uuid.UUID {
		t.Helper()
		id, err := s.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: site, ContentID: contentID, Label: label,
			Terms: terms, Versions: []uuid.UUID{file.ID}, Quota: 1})
		must(err)
		return id
	}
	issue := func(packageID uuid.UUID, key string) DownloadGrant {
		t.Helper()
		grant, err := s.IssueDownloadGrant(ctx, site, packageID, file.ID, digest("request "+key), digest(key), time.Hour)
		must(err)
		return grant
	}
	t.Run("terms withdraw public access until explicitly published again", func(t *testing.T) {
		pack, err := s.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: site, Label: "Public", Versions: []uuid.UUID{file.ID}})
		must(err)
		must(s.SetPublicDownload(ctx, site, pack, file.ID, 1))
		_, err = s.SetDownloadPackageTerms(ctx, site, pack, admin, 0, "Read before use")
		must(err)
		wantErr(s.CheckPublicDownload(ctx, site, pack, file.ID), ErrNotFound)
		wantErr(s.SetPublicDownload(ctx, site, pack, file.ID, 3), ErrDownloadRestricted)
		_, err = s.SetDownloadPackageTerms(ctx, site, pack, admin, 1, "")
		must(err)
		wantErr(s.CheckPublicDownload(ctx, site, pack, file.ID), ErrNotFound)
	})
	unrestricted := create("No terms", uuid.Nil, "")
	old := issue(unrestricted, "unrestricted token")
	original, err := s.DownloadGrantTerms(ctx, site, old.ID, digest("unrestricted token"))
	must(err)
	if original.Version != 0 || original.Text != "" || !original.Accepted {
		t.Fatalf("grant without terms acquired a requirement: %+v", original)
	}
	_, err = s.AuthorizeDownload(ctx, site, old.ID, digest("unrestricted token"), "HEAD", false)
	must(err)

	const exact = "  Read before use\r\n\tЗавантаження  "
	_, err = s.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: site, Label: "Invalid files", Terms: exact, Versions: []uuid.UUID{uuid.New()}})
	wantErr(err, ErrNotFound)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM download_packages WHERE site_id=? AND label='Invalid files'", 0, s.id(site))
	pkg := create("Terms required", uuid.Nil, exact)
	grant := issue(pkg, "issued token")
	token := digest("issued token")
	checkPackage := func(version int64, expected DownloadPackageTerms) {
		t.Helper()
		actual, err := s.DownloadPackageTerms(ctx, site, pkg, version)
		must(err)
		if actual != expected {
			t.Fatalf("package terms %+v, want %+v", actual, expected)
		}
	}
	checkPackage(0, DownloadPackageTerms{})
	checkPackage(-1, DownloadPackageTerms{Version: 1, Text: exact})
	for _, method := range []string{"GET", "HEAD"} {
		asset, err := s.AuthorizeDownload(ctx, site, grant.ID, token, method, true)
		wantErr(err, ErrDownloadTermsRequired)
		if asset != (DownloadAsset{}) {
			t.Fatalf("blocked %s access disclosed metadata: %+v", method, asset)
		}
	}
	_, err = s.DownloadGrantTerms(ctx, foreign, grant.ID, token)
	wantErr(err, ErrNotFound)
	_, err = s.AcceptDownloadTerms(ctx, site, grant.ID, digest("wrong"), 1)
	wantErr(err, ErrNotFound)
	_, err = s.SetDownloadPackageTerms(ctx, site, pkg, editor, 1, "Changed")
	wantErr(err, ErrForbidden)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM download_audit WHERE site_id=? AND package_id=?", 1, s.id(site), s.id(pkg))
	for range 2 {
		accepted, err := s.AcceptDownloadTerms(ctx, site, grant.ID, token, 1)
		must(err)
		if !accepted.Accepted || accepted.Version != 1 || accepted.Text != exact || !accepted.ExpiresAt.Equal(grant.ExpiresAt) {
			t.Fatalf("acceptance changed exact terms or grant expiry: %+v", accepted)
		}
	}
	checkPackage(1, DownloadPackageTerms{Version: 1, Text: exact, Acceptances: 1})
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM download_audit WHERE site_id=? AND package_id=?", 1, s.id(site), s.id(pkg))
	restoredScaleCount(t, ctx, s, "SELECT grants_issued FROM download_packages WHERE site_id=? AND package_id=?", 1, s.id(site), s.id(pkg))
	asset, err := s.AuthorizeDownload(ctx, site, grant.ID, token, "HEAD", true)
	must(err)
	if asset.PrivateFileVersion != file || asset.AuditID == uuid.Nil {
		t.Fatalf("accepted grant did not authorize the bound file: %+v", asset)
	}
	noOp, err := s.SetDownloadPackageTerms(ctx, site, pkg, admin, 1, exact)
	must(err)
	if noOp.Version != 1 || noOp.Acceptances != 1 {
		t.Fatalf("identical edit invalidated an acceptance: %+v", noOp)
	}
	cleared, err := s.SetDownloadPackageTerms(ctx, site, pkg, admin, 1, " \r\n\t")
	must(err)
	if cleared != (DownloadPackageTerms{Version: 2}) {
		t.Fatalf("clear lost version or retained the requirement: %+v", cleared)
	}
	_, err = s.AuthorizeDownload(ctx, site, grant.ID, token, "GET", false)
	must(err)
	latest, err := s.SetDownloadPackageTerms(ctx, site, pkg, admin, 2, exact)
	must(err)
	if latest.Version != 3 {
		t.Fatalf("re-added terms reused a historical version: %+v", latest)
	}
	stale, err := s.AcceptDownloadTerms(ctx, site, grant.ID, token, 1)
	wantErr(err, ErrConflict)
	if stale.Version != 3 || stale.Accepted {
		t.Fatalf("stale terms acceptance did not return the current requirement: %+v", stale)
	}
	_, err = s.AuthorizeDownload(ctx, site, grant.ID, token, "GET", false)
	wantErr(err, ErrDownloadTermsRequired)
	_, err = s.AcceptDownloadTerms(ctx, site, grant.ID, token, 3)
	must(err)
	must(s.RevokeDownloadPackage(ctx, site, pkg))
	_, err = s.DownloadGrantTerms(ctx, site, grant.ID, token)
	wantErr(err, ErrNotFound)
	_, err = s.AcceptDownloadTerms(ctx, site, grant.ID, token, 3)
	wantErr(err, ErrNotFound)
	checkPackage(1, DownloadPackageTerms{Version: 1, Text: exact, Acceptances: 1})
	checkPackage(2, DownloadPackageTerms{Version: 2})
	checkPackage(3, DownloadPackageTerms{Version: 3, Text: exact, Acceptances: 1})

	racePackage := create("Race", uuid.Nil, exact)
	raceGrant := issue(racePackage, "race token")
	raceCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start, ready := make(chan struct{}), make(chan struct{}, 2)
	editDone, acceptDone := make(chan error, 1), make(chan error, 1)
	go func() {
		ready <- struct{}{}
		<-start
		_, err := s.SetDownloadPackageTerms(raceCtx, site, racePackage, admin, 1, "Revised terms")
		editDone <- err
	}()
	go func() {
		ready <- struct{}{}
		<-start
		_, err := s.AcceptDownloadTerms(raceCtx, site, raceGrant.ID, digest("race token"), 1)
		acceptDone <- err
	}()
	<-ready
	<-ready
	close(start)
	must(<-editDone)
	raceErr := <-acceptDone
	if raceErr != nil && !errors.Is(raceErr, ErrConflict) {
		t.Fatalf("acceptance vs edit returned %v", raceErr)
	}
	history, err := s.DownloadPackageTerms(ctx, site, racePackage, 1)
	must(err)
	if (raceErr == nil && history.Acceptances != 1) || (raceErr != nil && history.Acceptances != 0) {
		t.Fatalf("acceptance race left the wrong historical receipt count: %+v, %v", history, raceErr)
	}
	current, err := s.DownloadGrantTerms(ctx, site, raceGrant.ID, digest("race token"))
	must(err)
	if current.Version != 2 || current.Accepted || current.Text != "Revised terms" {
		t.Fatalf("acceptance race unlocked revised terms: %+v", current)
	}
	_, err = s.AuthorizeDownload(ctx, site, raceGrant.ID, digest("race token"), "GET", true)
	wantErr(err, ErrDownloadTermsRequired)
	must(s.RevokeDownloadGrant(ctx, site, raceGrant.ID))
	_, err = s.AcceptDownloadTerms(ctx, site, raceGrant.ID, digest("race token"), 2)
	wantErr(err, ErrNotFound)
	expired := issue(create("Expiry", uuid.Nil, exact), "expired token")
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE download_grants SET expires_at=? WHERE site_id=? AND grant_id=?"),
		time.Now().UTC().Add(-time.Hour), s.id(site), s.id(expired.ID))
	must(err)
	_, err = s.DownloadGrantTerms(ctx, site, expired.ID, digest("expired token"))
	wantErr(err, ErrNotFound)
	_, err = s.AcceptDownloadTerms(ctx, site, expired.ID, digest("expired token"), 1)
	wantErr(err, ErrNotFound)

	kind, host := uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "downloads", Key: "story", Label: "Story"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: admin, EditorID: admin, Locale: "en",
		Title: "Download story", Body: []byte("[]")})
	must(err)
	pub := PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: admin, ExpectedVersion: draft.Version},
		HostID: host, Revision: draft.Revision, Path: "/en/download-story", Visibility: "public"}
	_, err = s.Publish(ctx, pub)
	must(err)
	pinned := issue(create("Pinned", draft.ContentID, exact), "pinned token")
	pub.ExpectedVersion++
	_, err = s.Publish(ctx, pub)
	must(err)
	_, err = s.DownloadGrantTerms(ctx, site, pinned.ID, digest("pinned token"))
	wantErr(err, ErrNotFound)
	_, err = s.AcceptDownloadTerms(ctx, site, pinned.ID, digest("pinned token"), 1)
	wantErr(err, ErrNotFound)
	must(s.VerifyDownloadTerms(ctx))

	_, err = s.db.ExecContext(ctx, s.bind("UPDATE download_packages SET terms_required=FALSE WHERE site_id=? AND package_id=?"), s.id(site), s.id(pkg))
	must(err)
	if err := s.VerifyDownloadTerms(ctx); err == nil {
		t.Fatal("restore verification accepted an inconsistent required-terms pointer")
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE download_packages SET terms_required=TRUE WHERE site_id=? AND package_id=?"), s.id(site), s.id(pkg))
	must(err)
}
