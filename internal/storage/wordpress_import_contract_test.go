package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func testWordPressImportContract(t *testing.T, ctx context.Context, store, reopened *Store) {
	t.Helper()
	site, kind, actor, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "imported", Label: "Imported item"}); err != nil {
		t.Fatal(err)
	}
	draft := CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Imported", Body: json.RawMessage(`[]`)}
	in := WordPressImportInput{SourceKey: "original", ExternalID: 42, GroupKey: "translation", Fingerprint: sha256.Sum256([]byte("one")), Draft: draft}
	created, err := store.ImportWordPressItem(ctx, in)
	if err != nil || created.Action != "created" || created.Revision != 1 || created.Version != 1 || created.Published {
		t.Fatalf("first import: %+v (%v)", created, err)
	}
	resumed, err := reopened.ImportWordPressItem(ctx, in)
	if err != nil || resumed.Action != "unchanged" || resumed.ContentID != created.ContentID || resumed.Version != 1 {
		t.Fatalf("checkpoint was not recoverable from another pool: %+v (%v)", resumed, err)
	}
	in.HostID, in.PublishPath = host, "/en/approved"
	published, err := reopened.ImportWordPressItem(ctx, in)
	if err != nil || published.Action != "unchanged" || published.Revision != 1 || published.Version != 2 || !published.Published {
		t.Fatalf("explicit cutover: %+v (%v)", published, err)
	}
	repeat, err := store.ImportWordPressItem(ctx, in)
	if err != nil || repeat.Published || repeat.Version != 2 {
		t.Fatalf("cutover duplicated a publication: %+v (%v)", repeat, err)
	}
	var payload []byte
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT payload FROM outbox WHERE site_id=? AND content_id=?"), store.id(site), store.id(created.ContentID)).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var notification struct {
		Suppress bool `json:"suppress_notifications"`
	}
	if err := json.Unmarshal(payload, &notification); err != nil || !notification.Suppress {
		t.Fatal("imported publication omitted notification suppression", err)
	}
	in.Draft.Title, in.Fingerprint = "Source update", sha256.Sum256([]byte("two"))
	updated, err := store.ImportWordPressItem(ctx, in)
	if err != nil || updated.Action != "updated" || updated.Revision != 2 || updated.Version != 4 || !updated.Published {
		t.Fatalf("source update did not preserve identity or publish its exact new revision: %+v (%v)", updated, err)
	}
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: created.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: updated.Version, Title: "Local edit", Body: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.ImportWordPressItem(ctx, in); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("import did not detect local edit: %v", err)
	}
	page, err := store.LookupPublicPage(ctx, site, host, in.PublishPath)
	if err != nil || page.Title != "Source update" || page.Revision != 2 {
		t.Fatalf("local edit changed the published revision: %+v (%v)", page, err)
	}

	// A route conflict occurs after assembling the draft. Retrying with a
	// corrected route must create revision one, proving both writes rolled back.
	other := WordPressImportInput{SourceKey: "other", ExternalID: in.ExternalID, Fingerprint: in.Fingerprint,
		Draft: draft, HostID: host, PublishPath: in.PublishPath}
	if _, err = reopened.ImportWordPressItem(ctx, other); !errors.Is(err, ErrConflict) {
		t.Fatalf("route collision did not stop the import: %v", err)
	}
	other.PublishPath = "/en/corrected"
	resumed, err = store.ImportWordPressItem(ctx, other)
	if err != nil || resumed.Action != "created" || resumed.Revision != 1 || resumed.ContentID == created.ContentID {
		t.Fatalf("failed item left a draft/checkpoint or crossed source namespaces: %+v (%v)", resumed, err)
	}
	translation := WordPressImportInput{SourceKey: in.SourceKey, ExternalID: 81, GroupKey: in.GroupKey, Fingerprint: in.Fingerprint, Draft: draft}
	translation.Draft.Locale = "uk"
	linked, err := store.ImportWordPressItem(ctx, translation)
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.GetRevision(ctx, created.ContentID, kind, 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.GetRevision(ctx, linked.ContentID, kind, 1)
	if err != nil || first.TranslationGroupID == uuid.Nil || first.TranslationGroupID != second.TranslationGroupID {
		t.Fatalf("explicit translation group not retained: %v", err)
	}
	change := PublicationChange{SiteID: site, ContentID: linked.ContentID, ActorID: actor, ExpectedVersion: linked.Version}
	if _, err := reopened.Trash(ctx, change); err != nil {
		t.Fatal(err)
	}
	translation.HostID, translation.PublishPath = host, "/uk/trashed-import"
	if _, err := store.ImportWordPressItem(ctx, translation); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("matching fingerprint accepted a trashed import target: %v", err)
	}
	if _, err := reopened.LookupPublicPage(ctx, site, host, translation.PublishPath); !errors.Is(err, ErrNotFound) {
		t.Fatalf("import exposed a trashed locale: %v", err)
	}

	cover, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
		Checksum: strings.Repeat("1", 64), Size: 1, ContentType: "image/png", Name: "Cover",
	})
	if err != nil {
		t.Fatal(err)
	}
	withCover := WordPressImportInput{SourceKey: "cover", ExternalID: in.ExternalID, Fingerprint: in.Fingerprint,
		Draft: draft, FeaturedImages: true}
	withCover.Draft.FeaturedImageVersionID = &cover.ID
	featured, err := store.ImportWordPressItem(ctx, withCover)
	if err != nil || featured.Action != "created" {
		t.Fatalf("import could not select a private cover: %+v, %v", featured, err)
	}
	withCover.FeaturedImages, withCover.Draft.FeaturedImageVersionID = false, nil
	withCover.Fingerprint = sha256.Sum256([]byte("no cover feature"))
	legacy, err := store.ImportWordPressItem(ctx, withCover)
	if err != nil || legacy.Action != "updated" {
		t.Fatalf("legacy import update failed: %+v, %v", legacy, err)
	}
	retained, err := store.GetRevision(ctx, featured.ContentID, kind, legacy.Revision)
	if err != nil || !sameOccurrenceKey(retained.FeaturedImageVersionID, &cover.ID) {
		t.Fatalf("legacy import cleared the existing cover: %v", err)
	}
	withCover.FeaturedImages = true
	cleared, err := store.ImportWordPressItem(ctx, withCover)
	if err != nil || cleared.Action != "updated" || cleared.Revision != legacy.Revision+1 {
		t.Fatalf("opt-in import could not clear with a matching fingerprint: %+v, %v", cleared, err)
	}
	latest, err := store.GetRevision(ctx, featured.ContentID, kind, cleared.Revision)
	if err != nil || latest.FeaturedImageVersionID != nil {
		t.Fatalf("latest imported revision kept the cover: %v", err)
	}
}
