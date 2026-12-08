package storage

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func TestTaxonomyAliasContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	other, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	register := func(in TaxonomyTermInput) TaxonomyTerm {
		t.Helper()
		term, err := store.RegisterTaxonomyTerm(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return term
	}
	in := TaxonomyTermInput{SiteID: contractSite, Kind: "category", Locale: "en", Label: "Term", Slug: "cafe%CC%81"}
	original := register(in)
	in.TermID = original.ID
	assertAliases := func(after string, limit int, want ...string) {
		t.Helper()
		got, err := other.ListTaxonomyAliases(ctx, in.SiteID, in.TermID, "EN", after, limit)
		if err != nil || got == nil || !slices.Equal(got, want) {
			t.Fatalf("aliases after %q = %v, want %v: %v", after, got, want, err)
		}
	}
	in.Slug = "café"
	in.Label = "Label changed"
	register(in)
	assertAliases("", 1)
	in.Slug = "middle"
	register(in)
	in.Slug = "start"
	register(in)
	assertAliases("", 1, "café")
	assertAliases("caf%C3%A9", 1, "middle")
	assertAliases("middle", 1)
	if _, err := other.ListTaxonomyAliases(ctx, in.SiteID, in.TermID, "uk", "", 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing localization listed aliases: %v", err)
	}

	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: in.SiteID, TypeID: contractType,
		Namespace: "contract", Key: "alias", Label: "Aliases"}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: in.SiteID, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: in.Locale, Title: "Article", Slug: "article", Body: []byte(`[]`), TermIDs: []uuid.UUID{original.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: in.SiteID, ContentID: draft.ContentID,
		ActorID: contractActor, ExpectedVersion: draft.Version}, HostID: contractHost, Revision: draft.Revision, Path: "/en/article", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	trace := diagnostics.NewStore(8, 0)
	query := ArchiveQuery{SiteID: in.SiteID, HostID: contractHost, Locale: in.Locale, Limit: 20}
	checkLookup := func(slug, canonical string, members, calls int) {
		t.Helper()
		lookup, capture := trace.Begin(ctx, in.SiteID, "GET", "/")
		term, got, err := other.PublicTaxonomy(lookup, query, in.Kind, slug)
		trace.Finish(capture)
		if canonical == "" {
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("lookup %q returned %v, want not found", slug, err)
			}
		} else if err != nil || term.ID != original.ID || term.Slug != canonical || len(got) != members || members > 0 && got[0].ContentID != draft.ContentID {
			t.Fatalf("lookup %q = %+v, members %v, err %v", slug, term, got, err)
		}
		if got := trace.Latest(in.SiteID, 1); len(got) != 1 || got[0].SQLCalls != calls {
			t.Fatalf("lookup %q used unexpected SQL: %+v", slug, got)
		}
	}
	checkLookup("cafe%CC%81", "start", 0, 1)
	checkLookup("middle", "start", 0, 1)
	checkLookup("start", "start", 1, 2)
	in.Slug = "caf%C3%A9"
	register(in)
	checkLookup("start", "café", 0, 1)
	checkLookup("middle", "café", 0, 1)
	checkLookup("café", "café", 1, 2)
	assertAliases("", 10, "middle", "start")

	unowned := TaxonomyTermInput{SiteID: in.SiteID, Kind: in.Kind, Locale: in.Locale, Label: "Other", Slug: "middle"}
	if _, err := other.RegisterTaxonomyTerm(ctx, unowned); !errors.Is(err, ErrConflict) {
		t.Fatalf("retained slug could be stolen: %v", err)
	}
	scope := unowned
	scope.SiteID = uuid.New()
	register(scope)
	scope = unowned
	scope.Kind = "tag"
	register(scope)
	scope = unowned
	scope.Locale = "uk"
	register(scope)
	if err := other.ReleaseTaxonomyAlias(ctx, in.SiteID, in.TermID, in.Locale, "cafe%CC%81"); !errors.Is(err, ErrConflict) {
		t.Fatalf("released current canonical slug: %v", err)
	}
	for _, wrong := range []TaxonomyTermInput{
		{SiteID: uuid.New(), TermID: in.TermID, Locale: in.Locale},
		{SiteID: in.SiteID, TermID: in.TermID, Locale: "uk"},
		{SiteID: in.SiteID, TermID: uuid.New(), Locale: in.Locale},
	} {
		if err := other.ReleaseTaxonomyAlias(ctx, wrong.SiteID, wrong.TermID, wrong.Locale, "middle"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("invalid alias owner returned %v", err)
		}
	}
	if err := store.ReleaseTaxonomyAlias(ctx, in.SiteID, in.TermID, in.Locale, "middle"); err != nil {
		t.Fatal(err)
	}
	checkLookup("middle", "", 0, 1)
	if err := other.ReleaseTaxonomyAlias(ctx, in.SiteID, in.TermID, in.Locale, "middle"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("released the same alias twice: %v", err)
	}
	adopted := register(unowned)
	if adopted.ID == original.ID {
		t.Fatal("reused slug still belongs to its original owner")
	}
	if err := other.ReleaseTaxonomyAlias(ctx, in.SiteID, in.TermID, in.Locale, "middle"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old owner released another term's canonical slug: %v", err)
	}

	if _, err := store.SaveNavigationMenu(ctx, in.SiteID, contractActor, in.Locale, "alias", 0, []NavigationEntry{{Label: "Term", TermID: &in.TermID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE dependency_generations SET generation=? WHERE site_id=? AND scope='navigation' AND scope_key=?"),
		int64(math.MaxInt64), store.id(in.SiteID), navigationScopeKey(in.Locale, "alias")); err != nil {
		t.Fatal(err)
	}
	in.Slug = "rolled-back"
	if _, err := store.RegisterTaxonomyTerm(ctx, in); err == nil {
		t.Fatal("menu generation failure did not roll back claim")
	}
	checkLookup("rolled-back", "", 0, 1)
	assertAliases("", 10, "start")
	checkLookup("start", "café", 0, 1)
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE dependency_generations SET generation=1 WHERE site_id=? AND scope='navigation' AND scope_key=?"),
		store.id(in.SiteID), navigationScopeKey(in.Locale, "alias")); err != nil {
		t.Fatal(err)
	}
	testConcurrentTaxonomyAliases(t, ctx, store, other, in)
}

func testConcurrentTaxonomyAliases(t *testing.T, ctx context.Context, store, other *Store, owner TaxonomyTermInput) {
	t.Helper()
	updated := owner
	updated.Slug = "start"
	start, released := make(chan struct{}), make(chan error, 1)
	go func() {
		<-start
		released <- other.ReleaseTaxonomyAlias(ctx, owner.SiteID, owner.TermID, owner.Locale, updated.Slug)
	}()
	close(start)
	if _, err := store.RegisterTaxonomyTerm(ctx, updated); err != nil {
		t.Fatal(err)
	}
	if err := <-released; err != nil && !errors.Is(err, ErrConflict) {
		t.Fatalf("release/revert did not serialize: %v", err)
	}
	query := ArchiveQuery{SiteID: owner.SiteID, HostID: contractHost, Locale: owner.Locale, Limit: 20}
	if term, _, err := other.PublicTaxonomy(ctx, query, owner.Kind, updated.Slug); err != nil || term.ID != owner.TermID || term.Slug != updated.Slug {
		t.Fatalf("canonical slug lost after release/revert: %+v %v", term, err)
	}
	// Different logical terms race for one unclaimed address.
	first := owner
	first.Slug = "shared-claim"
	second := first
	second.TermID = uuid.Nil
	start, claimed := make(chan struct{}), make(chan error, 1)
	go func() {
		<-start
		_, err := other.RegisterTaxonomyTerm(ctx, second)
		claimed <- err
	}()
	close(start)
	_, firstErr := store.RegisterTaxonomyTerm(ctx, first)
	secondErr := <-claimed
	if !(firstErr == nil && errors.Is(secondErr, ErrConflict) || secondErr == nil && errors.Is(firstErr, ErrConflict)) {
		t.Fatalf("concurrent namespace claim yielded %v and %v", firstErr, secondErr)
	}
}
