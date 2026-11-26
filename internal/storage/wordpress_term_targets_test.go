package storage

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestWordPressGroupLoaderRejectsTermModeDrift(t *testing.T) {
	header := WordPressImportInput{SourceKey: "taxonomy", ExternalID: 1, Fingerprint: [32]byte{1},
		TermTargets: []WordPressTermTarget{}, Draft: CreateDraftInput{
			SiteID: uuid.New(), TypeID: uuid.New(), OwnerID: uuid.New(), EditorID: uuid.New(),
			Locale: "en", TermIDs: []uuid.UUID{},
		}}
	_, err := loadWordPressGroupDraft(t.Context(), header, func(int) (WordPressImportInput, error) {
		in := header
		in.TermTargets, in.Draft.TermIDs = nil, nil
		return in, nil
	}, 0)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("switch from clear to preserve returned %v", err)
	}
}

func TestWordPressTermAssignmentsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, kind, actor := uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "import", Key: "article", Label: "Article"}); err != nil {
		t.Fatal(err)
	}
	register := func(site uuid.UUID, kind, locale, name string) WordPressTermTarget {
		t.Helper()
		term, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, Kind: kind, Locale: locale, Label: name, Slug: name})
		if err != nil {
			t.Fatal(err)
		}
		return WordPressTermTarget{TermID: term.ID, Kind: kind}
	}
	category := register(site, "category", "en", "news")
	tag := register(site, "tag", "en", "latest")
	foreignSite := register(uuid.New(), "tag", "en", "other-site")
	foreignLocale := register(site, "tag", "uk", "other-locale")
	input := func(id int64, targets ...WordPressTermTarget) WordPressImportInput {
		in := WordPressImportInput{SourceKey: "taxonomy", ExternalID: id, Fingerprint: [32]byte{1}, TermTargets: targets,
			Draft: CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Imported article",
				Slug: "article", Body: []byte(`[]`)}}
		if targets != nil {
			in.Draft.TermIDs = make([]uuid.UUID, len(targets))
			for i, target := range targets {
				in.Draft.TermIDs[i] = target.TermID
			}
		}
		return in
	}
	importItem := func(in WordPressImportInput, action string) WordPressImportResult {
		t.Helper()
		result, err := store.ImportWordPressItem(ctx, in)
		if err != nil || result.Action != action {
			t.Fatalf("import action %q: %+v, %v", action, result, err)
		}
		return result
	}
	assertTerms := func(result WordPressImportResult, want ...uuid.UUID) {
		t.Helper()
		got, err := store.readRevisionTerms(ctx, store.db, result.ContentID, result.Revision)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("revision %d assignments: %v, want %v (%v)", result.Revision, got, want, err)
		}
	}
	created := importItem(input(1, category), "created")
	assertTerms(created, category.TermID)
	replayed := importItem(input(1, category), "unchanged")
	if replayed.Version != created.Version || replayed.Revision != created.Revision {
		t.Fatalf("identical import advanced checkpoint: %+v", replayed)
	}
	// All failures still need validation against the destination even when the
	// source fingerprint exactly matches the last import.
	for _, target := range []WordPressTermTarget{{TermID: category.TermID, Kind: "tag"}, foreignSite, foreignLocale} {
		if _, err := store.ImportWordPressItem(ctx, input(1, target)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid assignment was accepted: %+v, %v", target, err)
		}
	}
	updated := importItem(input(1, tag), "updated")
	assertTerms(updated, tag.TermID)
	omitted := input(1)
	assertTerms(importItem(omitted, "unchanged"), tag.TermID)
	omitted.Fingerprint[0]++
	assertTerms(importItem(omitted, "updated"), tag.TermID)
	clearing := input(1, []WordPressTermTarget{}...)
	clearing.Fingerprint = omitted.Fingerprint
	cleared := importItem(clearing, "updated")
	assertTerms(cleared)
	assertTerms(importItem(clearing, "unchanged"))
	assertTerms(updated, tag.TermID)
	if _, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: cleared.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: cleared.Version,
		Title: "Edited locally", Slug: "article", Body: []byte(`[]`), TermIDs: []uuid.UUID{category.TermID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportWordPressItem(ctx, clearing); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("local edit was ignored on retry: %v", err)
	}

	group := []WordPressImportInput{input(2, category), input(3, foreignLocale)}
	runGroup := func() ([]WordPressImportResult, error) {
		headers := slices.Clone(group)
		for i := range headers {
			headers[i].Draft.Body = nil
		}
		return store.ImportWordPressGroupFrom(ctx, headers, func(i int) (WordPressImportInput, error) { return group[i], nil })
	}
	if results, err := runGroup(); !errors.Is(err, ErrInvalid) || results != nil {
		t.Fatalf("invalid target did not abort group: %+v, %v", results, err)
	}
	group[1] = input(3, tag)
	results, err := runGroup()
	if err != nil || len(results) != 2 || results[0].Action != "created" || results[1].Action != "created" {
		t.Fatalf("group left a draft or checkpoint after rollback: %+v, %v", results, err)
	}
	assertTerms(results[0], category.TermID)
	assertTerms(results[1], tag.TermID)
}

func TestWordPressEnsureTermContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	in := TaxonomyTermInput{SiteID: uuid.New(), Kind: "category", Locale: "en", Label: "Coffee", Slug: "cafe%CC%81"}
	type ensureResult struct {
		term    TaxonomyTerm
		created bool
		err     error
	}
	var results [2]ensureResult
	var start sync.WaitGroup
	start.Add(1)
	var pending sync.WaitGroup
	for i := range results {
		pending.Go(func() {
			start.Wait()
			results[i].term, results[i].created, results[i].err = store.EnsureWordPressTerm(ctx, in)
		})
	}
	start.Done()
	pending.Wait()
	a, b := results[0], results[1]
	if a.err != nil || b.err != nil || a.created == b.created || a.term != b.term || a.term.ID == uuid.Nil || a.term.Slug != "café" {
		t.Fatalf("concurrent ensure returned %+v and %+v", a, b)
	}
	in.Label = "Different"
	if _, created, err := store.EnsureWordPressTerm(ctx, in); !errors.Is(err, ErrConflict) || created {
		t.Fatalf("mismatched label returned created=%t, %v", created, err)
	}
	slugs := make([]string, 0, 203)
	for i := range 201 {
		slugs = append(slugs, fmt.Sprintf("missing-%d", i))
	}
	slugs = append(slugs, "caf%C3%A9", "café")
	found, err := store.LookupWordPressTerms(ctx, in.SiteID, "en", in.Kind, slugs)
	if err != nil || len(found.Canonical) != 1 || found.Canonical["café"] != a.term || len(found.HistoricalAliases) != 0 {
		t.Fatalf("batched canonical lookup returned %+v, %v", found, err)
	}
	in.TermID, in.Label, in.Slug = a.term.ID, a.term.Label, "coffee"
	renamed, err := store.RegisterTaxonomyTerm(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	slugs = append(slugs, renamed.Slug)
	found, err = store.LookupWordPressTerms(ctx, in.SiteID, "en", in.Kind, slugs)
	if err != nil || len(found.Canonical) != 1 || found.Canonical[renamed.Slug] != renamed ||
		len(found.HistoricalAliases) != 1 || !found.HistoricalAliases["café"] {
		t.Fatalf("batched lookup mixed a reserved alias with a canonical match: %+v, %v", found, err)
	}
	found, err = store.LookupWordPressTerms(ctx, in.SiteID, "uk", in.Kind, slugs)
	if err != nil || len(found.Canonical) != 0 || len(found.HistoricalAliases) != 0 {
		t.Fatalf("batched lookup leaked claims across locales: %+v, %v", found, err)
	}
}
