package app

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func prepareRepositoryPackageBackup(t *testing.T, ctx context.Context, store *storage.Store, site uuid.UUID) func(*storage.Store) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := store.CreateSiteUser(ctx, site, "repository-backup-owner", "fixture-verifier", storage.UserGrant{Role: "admin"}, false)
	must(err)
	typ := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "backup", Key: "repository_article", Label: "Repository drafts"}))
	anchor, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Native metadata anchor", Body: json.RawMessage("[]")})
	must(err)
	artifact, err := store.ExportContentPackage(ctx, site, actor, []storage.ContentPackageSelection{{ContentID: anchor.ContentID, Revision: anchor.Revision}})
	must(err)
	artifact.Version = 3
	artifact.SourceSiteID = uuid.Nil
	artifact.Source = &storage.ContentPackageSource{Kind: "repository", ID: uuid.New()}
	artifact.Entries[0].ContentID = uuid.New()
	artifact.Entries[0].Document.Title = "Retained authored draft"
	input := storage.ContentPromotionInput{SiteID: site, ActorID: actor, Package: artifact, Targets: []storage.ContentPromotionTarget{{SourceContentID: artifact.Entries[0].ContentID, TypeID: typ, Locale: "en"}}}
	plan, err := store.PlanContentPromotion(ctx, input)
	must(err)
	request := uuid.New()
	receipt, err := store.ApplyContentPromotion(ctx, input, request, plan.Fingerprint)
	must(err)
	adopted, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Retired adopted draft", Body: json.RawMessage("[]")})
	must(err)
	retired := input
	retired.Package.Entries = slices.Clone(artifact.Entries)
	retired.Package.Entries[0].ContentID = uuid.New()
	retired.Package.Entries[0].Document.Title = adopted.Title
	retired.Targets = []storage.ContentPromotionTarget{{SourceContentID: retired.Package.Entries[0].ContentID, ContentID: adopted.ContentID, TypeID: typ, Locale: "en"}}
	retiredPlan, err := store.PlanContentPromotion(ctx, retired)
	must(err)
	retiredReceipt, err := store.ApplyContentPromotion(ctx, retired, uuid.New(), retiredPlan.Fingerprint)
	must(err)
	_, err = store.DetachContentPromotion(ctx, storage.ContentPromotionDetach{SiteID: site, ActorID: actor, ContentID: adopted.ContentID, ExpectedVersion: retiredReceipt.Entries[0].Version, ExpectedSourceRevision: 1})
	must(err)
	trash, err := store.Trash(ctx, storage.PublicationChange{SiteID: site, ActorID: actor, ContentID: adopted.ContentID, ExpectedVersion: retiredReceipt.Entries[0].Version})
	must(err)
	purged, err := store.PurgeTrashedContent(ctx, storage.PurgeContentInput{SiteID: site, ActorID: actor, ContentID: adopted.ContentID, ExpectedVersion: trash.Version})
	must(err)
	if purged.Source == nil || purged.Source.ID != artifact.Source.ID {
		t.Fatal("backup fixture did not retain repository provenance")
	}
	return func(restored *storage.Store) {
		t.Helper()
		must(restored.VerifyContentPromotionSources(ctx))
		link, err := restored.ContentPromotionLink(ctx, site, actor, receipt.Entries[0].ContentID)
		must(err)
		if link.Source == nil || link.Source.ID != artifact.Source.ID || link.SourceSiteID != uuid.Nil || link.SourceContentID != artifact.Entries[0].ContentID {
			t.Fatal("command restore lost repository identity")
		}
		repeated, err := restored.ApplyContentPromotion(ctx, input, request, plan.Fingerprint)
		must(err)
		if string(mustPackageJSON(t, repeated)) != string(mustPackageJSON(t, receipt)) {
			t.Fatal("command restore lost repository receipt")
		}
		retired.Targets[0].ContentID = uuid.Nil
		refused, err := restored.PlanContentPromotion(ctx, retired)
		must(err)
		if !slices.Contains(refused.Entries[0].Conflicts, "repository_source_or_target_purged") {
			t.Fatal("command restore lost adopted detached source tombstone")
		}
	}
}
