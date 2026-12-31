package storage

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// testTaxonomyHierarchy covers parents, descriptions, published counts and
// deleting localizations. It expects contractType to be provisioned.
func testTaxonomyHierarchy(t *testing.T, ctx context.Context, store *Store, engine Engine, dsn string) {
	register := func(in TaxonomyTermInput) TaxonomyTerm {
		t.Helper()
		in.SiteID = contractSite
		term, err := store.RegisterTaxonomyTerm(ctx, in)
		if err != nil {
			t.Fatalf("register %+v: %v", in, err)
		}
		return term
	}
	ptr := func(id uuid.UUID) *uuid.UUID { return &id }
	text := func(value string) *string { return &value }
	list := func(locale, kind string) map[uuid.UUID]TaxonomyTerm {
		t.Helper()
		items, err := store.ListTaxonomyTermsWithCounts(ctx, contractSite, locale, kind, uuid.Nil, 101)
		if err != nil {
			t.Fatal(err)
		}
		found := make(map[uuid.UUID]TaxonomyTerm, len(items))
		for _, item := range items {
			if item.Count == nil {
				t.Fatalf("counted listing omitted a count: %+v", item)
			}
			found[item.ID] = item
		}
		return found
	}

	garden := register(TaxonomyTermInput{Kind: "category", Locale: "en", Label: "Garden", Slug: "h-garden",
		Description: text("Planting and\r\nseasonal work")})
	if garden.Description != "Planting and\nseasonal work" || garden.ParentID != uuid.Nil {
		t.Fatalf("new category returned %+v", garden)
	}
	if archive, err := store.PublicTaxonomyPage(ctx, ArchiveQuery{SiteID: contractSite, HostID: contractHost, Locale: garden.Locale, Limit: 10}, garden.Kind, garden.Slug); err != nil || archive.Term.Description != garden.Description {
		t.Fatalf("public description = %q, %v", archive.Term.Description, err)
	}
	seeds := register(TaxonomyTermInput{Kind: "category", Locale: "en", Label: "Seeds", Slug: "h-seeds", ParentID: ptr(garden.ID)})
	tomatoes := register(TaxonomyTermInput{Kind: "category", Locale: "en", Label: "Tomatoes", Slug: "h-tomatoes", ParentID: ptr(seeds.ID)})
	tag := register(TaxonomyTermInput{Kind: "tag", Locale: "en", Label: "Heirloom", Slug: "h-heirloom"})
	if tomatoes.ParentID != seeds.ID {
		t.Fatalf("child returned parent %v", tomatoes.ParentID)
	}
	for name, in := range map[string]TaxonomyTermInput{
		"cycle":        {TermID: garden.ID, Kind: "category", Locale: "en", Label: "Garden", Slug: "h-garden", ParentID: ptr(tomatoes.ID)},
		"self":         {TermID: garden.ID, Kind: "category", Locale: "en", Label: "Garden", Slug: "h-garden", ParentID: ptr(garden.ID)},
		"tag parent":   {TermID: tag.ID, Kind: "tag", Locale: "en", Label: "Heirloom", Slug: "h-heirloom", ParentID: ptr(garden.ID)},
		"other kind":   {Kind: "category", Locale: "en", Label: "Mixed", Slug: "h-mixed", ParentID: ptr(tag.ID)},
		"missing":      {Kind: "category", Locale: "en", Label: "Orphan", Slug: "h-orphan", ParentID: ptr(uuid.New())},
		"control char": {Kind: "category", Locale: "en", Label: "Bell", Slug: "h-bell", Description: text("ring\a")},
	} {
		in.SiteID = contractSite
		_, err := store.RegisterTaxonomyTerm(ctx, in)
		want := ErrTaxonomyParent
		if name == "control char" {
			want = ErrInvalid
		}
		if !errors.Is(err, want) {
			t.Fatalf("%s returned %v", name, err)
		}
	}
	if _, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "category", Locale: "en",
		Label: "Long", Slug: "h-long", Description: text(strings.Repeat("ж", maxTaxonomyDescription+1))}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized description returned %v", err)
	}

	// A save without description or parent keeps both; an empty parent moves
	// the term to the top level.
	kept := register(TaxonomyTermInput{TermID: seeds.ID, Kind: "category", Locale: "en", Label: "Seed saving", Slug: "h-seeds",
		Expected: &TaxonomyTermLocalization{Label: "Seeds", Slug: "h-seeds"}})
	if kept.ParentID != garden.ID || kept.Description != "" {
		t.Fatalf("partial save changed the parent or description: %+v", kept)
	}
	uk := register(TaxonomyTermInput{TermID: seeds.ID, Kind: "category", Locale: "uk", Label: "Насіння", Slug: "h-насіння",
		Description: text("Український опис")})
	if uk.ParentID != garden.ID {
		t.Fatalf("a localization does not share the logical parent: %+v", uk)
	}
	_, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, TermID: seeds.ID, Kind: "category", Locale: "uk",
		Label: "Насіння", Slug: "h-насіння", Description: text("Інший"),
		Expected: &TaxonomyTermLocalization{Label: "Насіння", Slug: "h-насіння", Description: text("Застарілий")}})
	var conflict *TaxonomyLocalizationConflict
	if !errors.As(err, &conflict) || conflict.Current.Description == nil || *conflict.Current.Description != "Український опис" {
		t.Fatalf("stale description returned %v", err)
	}
	moved := register(TaxonomyTermInput{TermID: tomatoes.ID, Kind: "category", Locale: "en", Label: "Tomatoes", Slug: "h-tomatoes", ParentID: ptr(uuid.Nil)})
	if moved.ParentID != uuid.Nil {
		t.Fatalf("empty parent kept %v", moved.ParentID)
	}
	register(TaxonomyTermInput{TermID: tomatoes.ID, Kind: "category", Locale: "en", Label: "Tomatoes", Slug: "h-tomatoes", ParentID: ptr(seeds.ID)})
	translated, err := store.CreateTaxonomyTranslation(ctx, contractSite, tomatoes.ID, "uk", "Томати", "h-томати", "Опис\r\nрядком")
	if err != nil || translated.Description != "Опис\nрядком" {
		t.Fatalf("translation description returned %+v, %v", translated, err)
	}
	listed := list("en", "category")
	if listed[garden.ID].Description != "Planting and\nseasonal work" || listed[seeds.ID].ParentID != garden.ID ||
		listed[tomatoes.ID].ParentID != seeds.ID || listed[garden.ID].ParentID != uuid.Nil {
		t.Fatalf("listing lost hierarchy or descriptions: %+v", listed)
	}
	plain, err := store.ListTaxonomyTerms(ctx, contractSite, "uk", "category", uuid.Nil, 101)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range plain {
		if item.Count != nil {
			t.Fatal("plain listing counted articles")
		}
		if item.ID == seeds.ID && (item.Description != "Український опис" || item.ParentID != garden.ID) {
			t.Fatalf("plain listing returned %+v", item)
		}
	}

	// Counts follow published revisions in the term's locale.
	draft := func(locale string, terms ...uuid.UUID) Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor,
			EditorID: contractActor, Locale: locale, Title: "Hierarchy fixture", Slug: "hierarchy", Body: []byte(`[]`), TermIDs: terms})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	publish := func(snap Snapshot, path string) {
		t.Helper()
		if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite,
			ContentID: snap.ContentID, ActorID: contractActor, ExpectedVersion: snap.Version},
			HostID: snap.GardenID, Revision: snap.Revision, Path: path, Visibility: "public"}); err != nil {
			t.Fatal(err)
		}
	}
	published := draft("en", seeds.ID, tag.ID)
	publish(published, "/en/hierarchy-published")
	unpublished := draft("en", seeds.ID)
	if got := *list("en", "category")[seeds.ID].Count; got != 1 {
		t.Fatalf("seeds count %d, want the one published article", got)
	}
	if got := *list("uk", "category")[seeds.ID].Count; got != 0 {
		t.Fatalf("uk seeds count %d, want 0", got)
	}
	if got := *list("en", "tag")[tag.ID].Count; got != 1 {
		t.Fatalf("tag count %d", got)
	}

	// Deleting works like WordPress: the confirmation counts what changes.
	usage, err := store.TaxonomyTermUsage(ctx, contractSite, seeds.ID, "en")
	if err != nil || usage.Revision == "" || usage != (TaxonomyTermUsage{Articles: 2, Published: 1, Revision: usage.Revision}) {
		t.Fatalf("usage before deletion returned %+v, %v", usage, err)
	}
	if _, err := store.DeleteTaxonomyLocalization(ctx, contractSite, contractActor, seeds.ID, "pl"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting a missing localization returned %v", err)
	}
	if _, err := store.DeleteTaxonomyLocalization(ctx, uuid.New(), contractActor, seeds.ID, "en"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting another site's localization returned %v", err)
	}
	// The uk localization is unused: deleting it frees its address and keeps
	// the English term, its hierarchy and its children.
	if deleted, err := store.DeleteTaxonomyLocalization(ctx, contractSite, contractActor, seeds.ID, "uk"); err != nil || deleted != (TaxonomyTermDeletion{}) {
		t.Fatalf("deleting an unused localization returned %+v, %v", deleted, err)
	}
	if _, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "category", Locale: "uk",
		Label: "Інше насіння", Slug: "h-насіння"}); err != nil {
		t.Fatalf("released address was not reusable: %v", err)
	}
	if _, ok := list("uk", "category")[seeds.ID]; ok {
		t.Fatal("deleted localization is still listed")
	}
	if list("en", "category")[seeds.ID].ParentID != garden.ID {
		t.Fatal("deleting one localization changed the shared parent")
	}
	// The English localization is used by a live article and a draft. Each
	// gets a new revision without it; the live one replaces the publication.
	deleted, err := store.DeleteTaxonomyLocalization(ctx, contractSite, contractActor, seeds.ID, "en")
	if err != nil || deleted != (TaxonomyTermDeletion{Articles: 2, Published: 1}) {
		t.Fatalf("deleting a used localization returned %+v, %v", deleted, err)
	}
	live, err := store.ContentStatus(ctx, contractSite, published.ContentID)
	if err != nil || live.PublishedRevision == nil || *live.PublishedRevision != published.Revision+1 ||
		live.DraftRevision != published.Revision+1 || live.Path == nil || *live.Path != "/en/hierarchy-published" {
		t.Fatalf("live article after deletion: %+v, %v", live, err)
	}
	copied, err := store.GetRevision(ctx, published.ContentID, contractType, published.Revision+1)
	if err != nil || len(copied.TermIDs) != 1 || copied.TermIDs[0] != tag.ID || copied.Title != "Hierarchy fixture" || copied.EditorID != contractActor {
		t.Fatalf("live copy kept %+v, %v", copied, err)
	}
	history, err := store.GetRevision(ctx, published.ContentID, contractType, published.Revision)
	if err != nil || len(history.TermIDs) != 2 {
		t.Fatalf("earlier revision lost its terms: %+v, %v", history.TermIDs, err)
	}
	pending, err := store.ContentStatus(ctx, contractSite, unpublished.ContentID)
	if err != nil || pending.PublishedRevision != nil || pending.DraftRevision != unpublished.Revision+1 || pending.Version != unpublished.Version+1 {
		t.Fatalf("draft after deletion: %+v, %v", pending, err)
	}
	if draftCopy, err := store.GetRevision(ctx, unpublished.ContentID, contractType, pending.DraftRevision); err != nil || len(draftCopy.TermIDs) != 0 {
		t.Fatalf("draft copy kept %+v, %v", draftCopy.TermIDs, err)
	}
	if got := *list("en", "tag")[tag.ID].Count; got != 1 {
		t.Fatalf("tag count after deletion %d", got)
	}
	after := list("en", "category")
	if _, ok := after[seeds.ID]; ok {
		t.Fatal("deleted term is still listed")
	}
	if after[tomatoes.ID].ParentID != garden.ID {
		t.Fatalf("child was not moved to the deleted term's parent: %v", after[tomatoes.ID].ParentID)
	}
	if list("uk", "category")[tomatoes.ID].ParentID != garden.ID {
		t.Fatal("the moved parent is not shared by the child's other localization")
	}
	var retained bool
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT EXISTS (SELECT 1 FROM taxonomy_terms WHERE site_id=? AND term_id=?)`),
		store.id(contractSite), store.id(seeds.ID)).Scan(&retained); err != nil || !retained {
		t.Fatalf("a term named by earlier revisions was removed: %v", err)
	}
	// Restoring a revision that names the deleted term leaves it out.
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()},
		ContentID: unpublished.ContentID, EditorID: contractActor, Revision: unpublished.Revision, ExpectedVersion: pending.Version})
	if err != nil || len(restored.TermIDs) != 0 || len(restored.DroppedTermIDs) != 1 || restored.DroppedTermIDs[0] != seeds.ID {
		t.Fatalf("restoring a revision with a deleted term returned %+v, %v", restored, err)
	}
	restoredLive, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()},
		ContentID: published.ContentID, EditorID: contractActor, Revision: published.Revision, ExpectedVersion: live.Version})
	if err != nil || restoredLive.Revision != live.DraftRevision+1 || len(restoredLive.DroppedTermIDs) != 1 || restoredLive.DroppedTermIDs[0] != seeds.ID || len(restoredLive.TermIDs) != 1 || restoredLive.TermIDs[0] != tag.ID {
		t.Fatalf("restore did not report the omitted category: %+v %v", restoredLive, err)
	}
	status, err := store.ContentStatus(ctx, contractSite, published.ContentID)
	if err != nil || status.PublishedRevision == nil || *status.PublishedRevision != *live.PublishedRevision {
		t.Fatalf("restore changed the publication: %+v %v", status, err)
	}
	// An unused term without revisions disappears entirely with its last
	// localization.
	spare := register(TaxonomyTermInput{Kind: "tag", Locale: "en", Label: "Spare", Slug: "h-spare"})
	if _, err := store.DeleteTaxonomyLocalization(ctx, contractSite, contractActor, spare.ID, "en"); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT EXISTS (SELECT 1 FROM taxonomy_terms WHERE site_id=? AND term_id=?)`),
		store.id(contractSite), store.id(spare.ID)).Scan(&retained); err != nil || retained {
		t.Fatalf("an unused term stayed after its last localization: %v", err)
	}
}
