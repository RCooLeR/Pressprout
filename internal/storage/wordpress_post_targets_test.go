package storage

import (
	"crypto/sha256"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestOrderedWordPressPostTargets(t *testing.T) {
	kind := uuid.New()
	a := WordPressPostTarget{uuid.MustParse("00000000-0000-0000-0000-000000000001"), kind}
	b := WordPressPostTarget{uuid.MustParse("00000000-0000-0000-0000-000000000002"), kind}
	input := []WordPressPostTarget{b, a, a}
	got, err := orderedWordPressPostTargets(input)
	if err != nil || !slices.Equal(got, []WordPressPostTarget{a, b}) || input[0] != b {
		t.Fatalf("targets were not sorted and deduplicated: %+v, %v", got, err)
	}
	for _, invalid := range [][]WordPressPostTarget{{{ContentID: a.ContentID}}, {a, {a.ContentID, uuid.New()}}} {
		if _, err := orderedWordPressPostTargets(invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("unusable target returned %v", err)
		}
	}
}

func TestWordPressGroupLoaderRejectsHeaderDrift(t *testing.T) {
	kind, actor, target := uuid.New(), uuid.New(), uuid.New()
	header := WordPressImportInput{
		SourceKey: "fixture", ExternalID: 1, Fingerprint: sha256.Sum256([]byte("page")),
		Draft: CreateDraftInput{SiteID: uuid.New(), TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en-US", Title: "Page", Slug: "page"},
		PostTargets: []WordPressPostTarget{{target, kind}},
		Attribution: WordPressAttribution{AuthorID: actor, PublishedAt: time.Date(2011, 1, 1, 0, 0, 0, 0, time.UTC)},
		PublishPath: "/en-US/page", HostID: uuid.New(),
	}
	verify := func(edit func(*WordPressImportInput)) error {
		_, err := loadWordPressGroupDraft(t.Context(), header, func(index int) (WordPressImportInput, error) {
			if index != 4 {
				t.Fatalf("unexpected original manifest index: %d", index)
			}
			actual := header
			actual.Draft.Body = []byte(`[]`)
			edit(&actual)
			return actual, nil
		}, 4)
		return err
	}
	if err := verify(func(actual *WordPressImportInput) { actual.Draft.Locale = "en-us" }); err != nil {
		t.Fatalf("same canonical header was rejected: %v", err)
	}
	for _, tc := range []struct {
		name string
		edit func(*WordPressImportInput)
	}{
		{"fingerprint", func(in *WordPressImportInput) { in.Fingerprint = sha256.Sum256([]byte("other")) }},
		{"identity", func(in *WordPressImportInput) { in.ExternalID++ }},
		{"actor", func(in *WordPressImportInput) { in.Draft.EditorID = uuid.New() }},
		{"mapped author", func(in *WordPressImportInput) { in.Attribution.AuthorID = uuid.New() }},
		{"source publication", func(in *WordPressImportInput) { in.Attribution.PublishedAt = in.Attribution.PublishedAt.Add(time.Hour) }},
		{"route", func(in *WordPressImportInput) { in.PublishPath = "/en-US/other" }},
		{"host", func(in *WordPressImportInput) { in.HostID = uuid.New() }},
		{"SEO provider", func(in *WordPressImportInput) { in.SEOProvider = "yoast" }},
		{"featured image conversion", func(in *WordPressImportInput) { in.FeaturedImages = true }},
		{"list conversion", func(in *WordPressImportInput) { in.ConvertLists = true }},
		{"title", func(in *WordPressImportInput) { in.Draft.Title = "Other" }},
		{"targets", func(in *WordPressImportInput) { in.PostTargets = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := verify(tc.edit); !errors.Is(err, ErrInvalid) {
				t.Fatalf("modified header returned %v", err)
			}
		})
	}
}

func TestWordPressPostTargetsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, kind, actor, host, field := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "import", Key: "linked",
		Label: "Linked", Fields: []FieldDefinition{{ID: field, Key: "related", Kind: "reference"}}}); err != nil {
		t.Fatal(err)
	}
	const source = "object-links"
	id := func(externalID int64) uuid.UUID { return WordPressContentID(site, source, externalID) }
	makeInput := func(externalID int64, target uuid.UUID, title string) WordPressImportInput {
		return WordPressImportInput{
			SourceKey: source, ExternalID: externalID, Fingerprint: sha256.Sum256([]byte(title)),
			Draft: CreateDraftInput{SiteID: site, TypeID: kind, EditorID: actor, OwnerID: actor, Locale: "en", Title: title,
				Body: []byte(`[]`), Values: []FieldValue{{ID: uuid.New(), FieldID: field, Kind: "reference", State: "scalar", Reference: &target}}},
			PostTargets: []WordPressPostTarget{{ContentID: target, TypeID: kind}},
		}
	}
	a, b := makeInput(1, id(2), "First"), makeInput(2, id(1), "Second")
	a.PublishPath, a.HostID = "/en/imported-first", host
	b.PublishPath, b.HostID = "bad route", host
	if results, err := store.ImportWordPressGroup(ctx, []WordPressImportInput{b, a}); !errors.Is(err, ErrInvalid) || results != nil {
		t.Fatalf("invalid publication did not abort group: %+v, %v", results, err)
	}
	if err := store.VerifyWordPressPostTargets(ctx, site, []WordPressPostTarget{{id(1), kind}, {id(2), kind}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("one member survived a failed group: %v", err)
	}
	var checkpoints int
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM wordpress_import_items WHERE site_id=? AND source_key=?"),
		store.id(site), source).Scan(&checkpoints); err != nil || checkpoints != 0 {
		t.Fatalf("failed group left checkpoints: %d, %v", checkpoints, err)
	}
	b.PublishPath = ""
	pair := []WordPressImportInput{b, a}
	results, err := store.ImportWordPressGroup(ctx, pair)
	if err != nil || len(results) != 2 || results[0].ContentID != id(2) || results[0].Published ||
		results[1].ContentID != id(1) || !results[1].Published {
		t.Fatalf("cycle did not import in caller order: %+v, %v", results, err)
	}
	for _, tc := range []struct {
		site    uuid.UUID
		targets []WordPressPostTarget
		want    error
	}{
		{site, []WordPressPostTarget{{id(1), kind}, {id(2), kind}, {id(2), kind}}, nil},
		{uuid.New(), []WordPressPostTarget{{id(1), kind}}, ErrNotFound},
		{site, []WordPressPostTarget{{id(1), uuid.New()}}, ErrNotFound},
		{site, []WordPressPostTarget{{id(1), kind}, {id(1), uuid.New()}}, ErrInvalid},
	} {
		if err := store.VerifyWordPressPostTargets(ctx, tc.site, tc.targets); !errors.Is(err, tc.want) {
			t.Fatalf("unexpected verification error: %v, want %v", err, tc.want)
		}
	}
	repeated, err := store.ImportWordPressGroup(ctx, pair)
	if err != nil || len(repeated) != 2 || repeated[0].Action != "unchanged" || repeated[1].Action != "unchanged" || repeated[1].Published {
		t.Fatalf("group retry changed its checkpoint: %+v, %v", repeated, err)
	}
	self := makeInput(3, id(3), "Self")
	if _, err := store.ImportWordPressGroup(ctx, []WordPressImportInput{self}); err != nil {
		t.Fatalf("new in-group self reference: %v", err)
	}
	selfItem, err := store.ImportWordPressItem(ctx, self)
	if err != nil {
		t.Fatalf("existing mapped self reference: %v", err)
	}
	formerlyEligible := makeInput(4, id(3), "Target changed")
	if err := store.VerifyWordPressPostTargets(ctx, site, formerlyEligible.PostTargets); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Trash(ctx, PublicationChange{SiteID: site, ContentID: selfItem.ContentID, ActorID: actor, ExpectedVersion: selfItem.Version}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportWordPressItem(ctx, formerlyEligible); !errors.Is(err, ErrNotFound) {
		t.Fatalf("write did not recheck a target trashed after preflight: %v", err)
	}

	if _, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: id(2), TypeID: kind, EditorID: actor,
		ExpectedVersion: results[0].Version, Title: "Local edit", Body: []byte(`[]`)}); err != nil {
		t.Fatal(err)
	}
	next := makeInput(1, id(2), "Would replace")
	if _, err := store.ImportWordPressGroup(ctx, []WordPressImportInput{next, b}); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("group did not reject a local edit: %v", err)
	}
	if same, err := store.ImportWordPressItem(ctx, a); err != nil || same.Version != results[1].Version || same.Action != "unchanged" {
		t.Fatalf("group persisted changes before reaching the edited member: %+v, %v", same, err)
	}
	other := makeInput(7, uuid.New(), "Unknown target")
	if _, err := store.ImportWordPressItem(ctx, other); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unmapped missing target could be committed: %v", err)
	}

	lazy := []WordPressImportInput{makeInput(9, id(8), "Lazy second"), makeInput(8, id(9), "Lazy first")}
	headers := slices.Clone(lazy)
	for i := range headers {
		headers[i].Draft.Body, headers[i].Draft.Values = nil, nil
	}
	lazyTargets := []WordPressPostTarget{{id(8), kind}, {id(9), kind}}
	hadFirst := false
	loadFailure := errors.New("second fixture draft could not be reloaded")
	results, err = store.ImportWordPressGroupFrom(ctx, headers, func(index int) (WordPressImportInput, error) {
		if index == 1 {
			hadFirst = true
			return lazy[index], nil
		}
		if !hadFirst {
			t.Fatal("second source key loaded before the first")
		}
		return WordPressImportInput{}, loadFailure
	})
	if !hadFirst || !errors.Is(err, loadFailure) || results != nil {
		t.Fatalf("late load failure did not abort the group: %+v, %v", results, err)
	}
	for _, target := range lazyTargets {
		if err := store.VerifyWordPressPostTargets(ctx, site, []WordPressPostTarget{target}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("failed loader left a draft behind: %v", err)
		}
	}
	results, err = store.ImportWordPressGroupFrom(ctx, headers, func(index int) (WordPressImportInput, error) {
		draft := lazy[index]
		if index == 0 {
			draft.PostTargets = append(slices.Clone(draft.PostTargets), WordPressPostTarget{id(1), kind})
		}
		return draft, nil
	})
	if !errors.Is(err, ErrInvalid) || results != nil {
		t.Fatalf("loader changed planned targets: %+v, %v", results, err)
	}
	results, err = store.ImportWordPressGroupFrom(ctx, headers, func(index int) (WordPressImportInput, error) {
		return lazy[index], nil
	})
	if err != nil || len(results) != 2 || results[0].ContentID != id(9) ||
		results[1].ContentID != id(8) || results[0].Action != "created" || results[1].Action != "created" {
		t.Fatalf("lazy retry did not preserve caller order and rollback: %+v, %v", results, err)
	}
}
