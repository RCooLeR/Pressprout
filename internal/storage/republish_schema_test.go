package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRepublishOutdatedSchemaValidation(t *testing.T) {
	s := &Store{}
	siteID, typeID, actorID := uuid.New(), uuid.New(), uuid.New()
	for _, in := range []RepublishSchemaInput{
		{TypeID: typeID, ActorID: actorID},
		{SiteID: siteID, ActorID: actorID},
		{SiteID: siteID, TypeID: typeID},
		{SiteID: siteID, TypeID: typeID, ActorID: actorID, Limit: -1},
	} {
		if _, err := s.RepublishOutdatedSchema(context.Background(), in); !errors.Is(err, ErrInvalid) {
			t.Fatalf("input %+v returned %v, want ErrInvalid", in, err)
		}
	}
}

func TestRepublishOutdatedSchemaContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	fieldID := uuid.New()
	defV1 := TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "repub", Key: "article", Label: "Article",
		Fields: []FieldDefinition{{ID: fieldID, Key: "summary", Kind: "text", Public: true}},
	}
	must(s.ProvisionType(ctx, defV1))
	owner := analyticsOperationSession(t, s, contractSite, "repub-admin", UserGrant{Role: "admin"}, true)

	textVal := func(v string) []FieldValue {
		return []FieldValue{{ID: uuid.New(), FieldID: fieldID, State: "scalar", Kind: "text", Text: &v}}
	}

	// Article 1: published and clean (draft == published).
	a1, err := s.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID,
		Locale: "en", Title: "Clean Article", Slug: "clean-article", Body: []byte("[]"),
		Values: textVal("First summary"),
	})
	must(err)
	_, err = s.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: a1.ContentID, ActorID: owner.ActorID, ExpectedVersion: a1.Version},
		HostID:            contractHost, Revision: a1.Revision, Path: "/en/clean-article", Visibility: "public",
	})
	must(err)

	// Article 2: published (private) AND has unpublished draft changes (draft != published).
	a2, err := s.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID,
		Locale: "en", Title: "Dirty Article", Slug: "dirty-article", Body: []byte("[]"),
		Values: textVal("Published summary"),
	})
	must(err)
	_, err = s.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: a2.ContentID, ActorID: owner.ActorID, ExpectedVersion: a2.Version},
		HostID:            contractHost, Revision: a2.Revision, Path: "/en/dirty-article", Visibility: "private",
	})
	must(err)
	a2Draft, err := s.SaveDraft(ctx, SaveDraftInput{
		ContentID: a2.ContentID, TypeID: contractType, EditorID: owner.ActorID, ExpectedVersion: a2.Version + 1,
		Title: "Dirty Article (WIP)", Slug: "dirty-article", Body: []byte("[]"),
		Values: textVal("Unpublished WIP summary"),
	})
	must(err)

	// Rename field key summary -> brief (schema v2) and check warnings.
	defV2 := defV1
	defV2.Fields = []FieldDefinition{{ID: fieldID, Key: "brief", Kind: "text", Public: true}}
	preview, err := s.PlanSchemaImport(ctx, defV2)
	must(err)
	if len(preview.Warnings) != 1 || preview.Warnings[0].Code != "field_key_renamed" ||
		preview.Warnings[0].OldKey != "summary" || preview.Warnings[0].NewKey != "brief" ||
		preview.Warnings[0].AffectedPublishedCount != 2 {
		t.Fatalf("unexpected preview rename warnings: %+v", preview.Warnings)
	}
	applied, err := s.ApplySchemaImport(ctx, defV2, 1)
	must(err)
	if len(applied.Warnings) != 1 || applied.Warnings[0].AffectedPublishedCount != 2 {
		t.Fatalf("unexpected apply rename warnings: %+v", applied.Warnings)
	}

	// Dry run reports 2 outdated, 1 eligible, 1 skipped (unpublished changes).
	dry, err := s.RepublishOutdatedSchema(ctx, RepublishSchemaInput{
		SiteID: contractSite, TypeID: contractType, DryRun: true,
	})
	must(err)
	if dry.ActiveSchemaVersion != 2 || dry.OutdatedCount != 2 || dry.EligibleCount != 1 ||
		dry.SkippedUnpublishedChanges != 1 || dry.RepublishedCount != 0 {
		t.Fatalf("unexpected dry-run result: %+v", dry)
	}

	// Apply republishes article 1 only and leaves article 2's WIP draft untouched.
	res, err := s.RepublishOutdatedSchema(ctx, RepublishSchemaInput{
		SiteID: contractSite, TypeID: contractType, ActorID: owner.ActorID,
	})
	must(err)
	if res.ActiveSchemaVersion != 2 || res.OutdatedCount != 2 || res.EligibleCount != 1 ||
		res.RepublishedCount != 1 || res.SkippedUnpublishedChanges != 1 ||
		len(res.RepublishedIDs) != 1 || res.RepublishedIDs[0] != a1.ContentID {
		t.Fatalf("unexpected apply result: %+v", res)
	}

	// Verify article 1 is published at revision 2 on schema v2 at its exact path/visibility.
	st1, err := s.ContentStatus(ctx, contractSite, a1.ContentID)
	must(err)
	if st1.PublishedRevision == nil || *st1.PublishedRevision != 2 || st1.DraftRevision != 2 ||
		st1.Path == nil || *st1.Path != "/en/clean-article" || st1.Visibility == nil || *st1.Visibility != "public" {
		t.Fatalf("unexpected status for republished article 1: %+v", st1)
	}
	var a1Schema int64
	must(s.db.QueryRowContext(ctx, s.bind(`SELECT schema_version FROM article_revisions WHERE content_id=? AND revision=?`),
		s.id(a1.ContentID), *st1.PublishedRevision).Scan(&a1Schema))
	if a1Schema != 2 {
		t.Fatalf("article 1 published revision schema_version = %d, want 2", a1Schema)
	}

	// Verify article 2 was skipped cleanly (published remains rev 1, draft remains rev 2 WIP).
	st2, err := s.ContentStatus(ctx, contractSite, a2.ContentID)
	must(err)
	if st2.PublishedRevision == nil || *st2.PublishedRevision != 1 || st2.DraftRevision != a2Draft.Revision {
		t.Fatalf("article 2 with unpublished changes was modified: %+v", st2)
	}

	// A second dry run sees only article 2 remaining.
	dry2, err := s.RepublishOutdatedSchema(ctx, RepublishSchemaInput{
		SiteID: contractSite, TypeID: contractType, DryRun: true,
	})
	must(err)
	if dry2.OutdatedCount != 1 || dry2.EligibleCount != 0 || dry2.SkippedUnpublishedChanges != 1 {
		t.Fatalf("unexpected second dry-run result: %+v", dry2)
	}

	// PreserveUpdatedAt keeps the prior published_items.updated_at across schema v3.
	var beforeUpdated time.Time
	must(s.db.QueryRowContext(ctx, s.bind(`SELECT COALESCE(updated_at, published_at) FROM published_items WHERE site_id=? AND content_id=?`),
		s.id(contractSite), s.id(a1.ContentID)).Scan(&beforeUpdated))
	beforeUpdated = beforeUpdated.UTC()
	defV3 := defV2
	defV3.Fields = []FieldDefinition{{ID: fieldID, Key: "synopsis", Kind: "text", Public: true}}
	_, err = s.ApplySchemaImport(ctx, defV3, 2)
	must(err)
	s.now = func() time.Time { return beforeUpdated.Add(48 * time.Hour) }
	res3, err := s.RepublishOutdatedSchema(ctx, RepublishSchemaInput{
		SiteID: contractSite, TypeID: contractType, ActorID: owner.ActorID, PreserveUpdatedAt: true,
	})
	must(err)
	if res3.RepublishedCount != 1 {
		t.Fatalf("expected 1 republished item on schema v3, got %+v", res3)
	}
	var afterUpdated time.Time
	must(s.db.QueryRowContext(ctx, s.bind(`SELECT COALESCE(updated_at, published_at) FROM published_items WHERE site_id=? AND content_id=?`),
		s.id(contractSite), s.id(a1.ContentID)).Scan(&afterUpdated))
	if !afterUpdated.UTC().Equal(beforeUpdated) {
		t.Fatalf("PreserveUpdatedAt bumped updated_at from %v to %v", beforeUpdated, afterUpdated.UTC())
	}
}
