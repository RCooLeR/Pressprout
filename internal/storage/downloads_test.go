package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDownloadContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	foreignSite := uuid.New()
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	file, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{
		Checksum: digest("payload"), Size: 7, ContentType: "text/plain", Name: "version.txt",
	})
	if err != nil || file.ID == uuid.Nil {
		t.Fatalf("private file version %+v, %v", file, err)
	}
	other := PrivateFileVersion{FileID: file.FileID, Checksum: digest("replacement"), Size: 11, ContentType: "text/plain", Name: "latest.txt"}
	replacement, err := store.RegisterPrivateFileVersion(ctx, contractSite, other)
	if err != nil || replacement.ID == file.ID || replacement.FileID != file.FileID {
		t.Fatalf("replacement version %+v, %v", replacement, err)
	}
	if err = second.VerifyMediaVersions(ctx, contractSite, []uuid.UUID{file.ID, file.ID}); err != nil {
		t.Fatalf("older immutable media version: %v", err)
	}
	if err = second.VerifyMediaVersions(ctx, foreignSite, []uuid.UUID{file.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign media version: %v", err)
	}
	if err = second.VerifyMediaVersions(ctx, contractSite, []uuid.UUID{file.ID, file.FileID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("logical media file accepted as a version: %v", err)
	}
	if _, err = second.CreateDownloadPackage(ctx, DownloadPackageInput{
		SiteID: foreignSite, Label: "offsite", Versions: []uuid.UUID{file.ID},
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("package included another site's private version: %v", err)
	}
	pkg, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{
		SiteID: contractSite, Label: "quota fixture", Versions: []uuid.UUID{file.ID, replacement.ID}, Quota: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		key, token string
		grant      DownloadGrant
		err        error
	}
	start, results := make(chan struct{}), make(chan result, 2)
	for i, pool := range []*Store{store, second} {
		go func() {
			<-start
			key, token := digest("request"+string(rune('a'+i))), digest("token"+string(rune('a'+i)))
			grant, err := pool.IssueDownloadGrant(ctx, contractSite, pkg, file.ID, key, token, time.Hour)
			results <- result{key, token, grant, err}
		}()
	}
	close(start)
	var winner result
	for range 2 {
		got := <-results
		if errors.Is(got.err, ErrDownloadQuota) {
			continue
		}
		if got.err != nil || got.grant.ID == uuid.Nil || winner.grant.ID != uuid.Nil {
			t.Fatalf("unexpected quota grant %+v, %v", got.grant, got.err)
		}
		winner = got
	}
	if winner.grant.ID == uuid.Nil {
		t.Fatal("neither connection reserved the one available grant")
	}
	id := winner.grant.ID
	same, err := second.IssueDownloadGrant(ctx, contractSite, pkg, file.ID, winner.key, winner.token, time.Hour)
	if err != nil || same != winner.grant {
		t.Fatalf("idempotency did not recover the same grant: %+v, %v", same, err)
	}
	if _, err = second.IssueDownloadGrant(ctx, contractSite, pkg, replacement.ID, winner.key, winner.token, time.Hour); !errors.Is(err, ErrConflict) {
		t.Fatalf("same request key changed the immutable version: %v", err)
	}
	if _, err = store.AuthorizeDownload(ctx, foreignSite, id, winner.token, "HEAD", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("offsite HEAD reported a private file: %v", err)
	}
	if _, err = store.AuthorizeDownload(ctx, contractSite, id, digest("wrong"), "GET", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong bearer obtained private metadata: %v", err)
	}
	for _, method := range []string{"HEAD", "GET", "GET"} {
		asset, err := second.AuthorizeDownload(ctx, contractSite, id, winner.token, method, true)
		if err != nil || asset.PrivateFileVersion != file || asset.AuditID == uuid.Nil {
			t.Fatalf("valid resume or HEAD returned %+v, %v", asset, err)
		}
		if err = second.RecordDownloadResult(ctx, contractSite, asset.AuditID, 206, 3); err != nil {
			t.Fatal(err)
		}
	}
	var count, quota int
	if err = store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM download_audit WHERE site_id=? AND grant_id=? AND status_code=206"),
		store.id(contractSite), store.id(id)).Scan(&count); err != nil || count != 3 {
		t.Fatalf("audit outcomes %d, err %v", count, err)
	}
	if err = store.db.QueryRowContext(ctx, store.bind("SELECT grants_issued FROM download_packages WHERE site_id=? AND package_id=?"),
		store.id(contractSite), store.id(pkg)).Scan(&quota); err != nil || quota != 1 {
		t.Fatalf("multiple transfers spent %d grants, err %v", quota, err)
	}
	if err = store.RevokeDownloadGrant(ctx, contractSite, id); err != nil {
		t.Fatal(err)
	}
	if _, err = second.AuthorizeDownload(ctx, contractSite, id, winner.token, "GET", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("next range survived revocation: %v", err)
	}

	if err = store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "downloadasset", Label: "Download asset"}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: contractContent,
		OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Download reference", Slug: "asset", Body: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	change := PublicationChange{SiteID: contractSite, ContentID: contractContent, ActorID: contractActor, ExpectedVersion: draft.Version}
	if _, err = store.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: draft.Revision,
		Visibility: "public", Path: "/en/asset"}); err != nil {
		t.Fatal(err)
	}
	bound, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, ContentID: contractContent,
		Label: "publication-bound", Versions: []uuid.UUID{file.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetPublicDownload(ctx, contractSite, bound, file.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err = second.CheckPublicDownload(ctx, contractSite, bound, file.ID); err != nil {
		t.Fatal(err)
	}
	boundGrant, err := second.IssueDownloadGrant(ctx, contractSite, bound, file.ID, digest("key bound"), digest("token bound"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	change.ExpectedVersion++
	next, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: contractContent, TypeID: contractType, EditorID: contractActor, ExpectedVersion: change.ExpectedVersion, Title: "Updated reference", Body: []byte("[]")})
	if err != nil {
		t.Fatal(err)
	}
	change.ExpectedVersion = next.Version
	if _, err = store.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: next.Revision, Visibility: "public", Path: "/en/asset"}); err != nil {
		t.Fatal(err)
	}
	if detail, err := second.DownloadPackage(ctx, contractSite, bound); err != nil || !detail.PublicationUnavailable {
		t.Fatalf("republished package: %+v %v", detail, err)
	}
	if err := second.CheckPublicDownload(ctx, contractSite, bound, file.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("republished link: %v", err)
	}
	newPackage, err := store.CreateDownloadPackage(ctx, DownloadPackageInput{SiteID: contractSite, ContentID: contractContent, Label: "Replacement", Versions: []uuid.UUID{file.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if detail, err := second.DownloadPackage(ctx, contractSite, newPackage); err != nil || detail.PublicationUnavailable {
		t.Fatalf("replacement: %+v %v", detail, err)
	}
	change.ExpectedVersion++
	if err = store.Unpublish(ctx, change); err != nil {
		t.Fatal(err)
	}
	if detail, err := second.DownloadPackage(ctx, contractSite, newPackage); err != nil || !detail.PublicationUnavailable {
		t.Fatalf("withdrawal: %+v %v", detail, err)
	}
	if _, err = second.AuthorizePublicDownload(ctx, contractSite, bound, "GET", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdrawn publication left its public link eligible: %v", err)
	}
	if _, err = second.AuthorizeDownload(ctx, contractSite, boundGrant.ID, digest("token bound"), "HEAD", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdrawn publication left its download eligible: %v", err)
	}
}
