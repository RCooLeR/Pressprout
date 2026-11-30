package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const (
	patternParagraph = `{"id":"10000000-0000-4000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"Intro"}}`
	patternList      = `{"id":"10000000-0000-4000-8000-000000000002","type":"core.list","version":1,"attrs":{"ordered":true,"items":[{"id":"10000000-0000-4000-8000-000000000003","content":[{"type":"text","text":"One"}]}]}}`
	patternImage     = `{"id":"10000000-0000-4000-8000-000000000004","type":"core.image","version":1,"attrs":{"version_id":"10000000-0000-4000-8000-000000000005","alt":"Seed packet","caption":""}}`
)

func patternDocument(blocks string, extra string) json.RawMessage {
	return json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[` + blocks + `]` + extra + `}`)
}

func TestBlockPatternValidation(t *testing.T) {
	valid := patternDocument(patternParagraph+","+patternList+","+patternImage, `,"list_blocks":["10000000-0000-4000-8000-000000000002"]`)
	compact, types, err := ValidateBlockPatternDocument(valid)
	if err != nil || strings.Join(types, " ") != "core.paragraph core.list core.image" || !json.Valid(compact) {
		t.Fatalf("valid pattern: %s %v %v", compact, types, err)
	}
	many := strings.TrimSuffix(strings.Repeat(`{"id":"%s","type":"core.paragraph","version":1,"attrs":{"text":"x"}},`, MaxBlockPatternBlocks+1), ",")
	ids := make([]any, MaxBlockPatternBlocks+1)
	for index := range ids {
		ids[index] = uuid.NewString()
	}
	for name, document := range map[string]json.RawMessage{
		"empty":                 patternDocument("", ""),
		"too many blocks":       patternDocument(fmt.Sprintf(many, ids...), ""),
		"unregistered list":     patternDocument(patternList, ""),
		"excerpt":               patternDocument(patternParagraph, `,"excerpt":"Summary"`),
		"field row":             patternDocument(`{"id":"10000000-0000-4000-8000-000000000006","type":"core.field-row","version":1,"attrs":{}}`, `,"field_row_blocks":["10000000-0000-4000-8000-000000000006"]`),
		"extension":             patternDocument(`{"id":"10000000-0000-4000-8000-000000000007","type":"library.resource-summary","version":1,"attrs":{"content_id":"10000000-0000-4000-8000-000000000008"}}`, ""),
		"source":                patternDocument(`{"id":"10000000-0000-4000-8000-000000000009","type":"wordpress.source","version":1,"attrs":{"source_html":"<p>x</p>"}}`, ""),
		"image without version": patternDocument(`{"id":"10000000-0000-4000-8000-000000000004","type":"core.image","version":1,"attrs":{"version_id":"","alt":"","caption":""}}`, ""),
		"duplicate IDs":         patternDocument(patternParagraph+","+patternParagraph, ""),
		"other format":          json.RawMessage(`{"format":"tiptap","version":1,"blocks":[` + patternParagraph + `]}`),
		"trailing data":         json.RawMessage(string(patternDocument(patternParagraph, "")) + `{}`),
		"oversized":             patternDocument(`{"id":"10000000-0000-4000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"`+strings.Repeat("a", MaxBlockPatternBytes)+`"}}`, ""),
	} {
		if _, _, err := ValidateBlockPatternDocument(document); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if title, err := ValidateBlockPatternTitle("  Call to action  "); err != nil || title != "Call to action" {
		t.Fatalf("title: %q %v", title, err)
	}
	for _, title := range []string{"", "   ", "Tab\tinside", "\xff", strings.Repeat("я", MaxBlockPatternTitle+1)} {
		if _, err := ValidateBlockPatternTitle(title); !errors.Is(err, ErrInvalid) {
			t.Errorf("title %q: %v", title, err)
		}
	}
}

// TestBlockPatternContract covers saved patterns: who may add, rename and delete them, versions,
// site isolation, the per-site limit and the guarded downgrade.
func TestBlockPatternContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site, other := uuid.New(), uuid.New()
	create := func(siteID uuid.UUID, name string, grant UserGrant, bootstrap bool) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, siteID, name, "fixture-verifier", grant, bootstrap)
		must(err)
		return id
	}
	operator := create(site, "pattern-operator", UserGrant{Role: "admin"}, true)
	editor := create(site, "pattern-editor", UserGrant{Role: "editor"}, false)
	translator := create(site, "pattern-translator", UserGrant{Role: "translator", Locale: "uk"}, false)
	publisher := create(site, "pattern-publisher", UserGrant{Role: "publisher"}, false)
	scoped := create(site, "pattern-scoped", UserGrant{Role: "editor", ObjectID: uuid.New()}, false)
	foreign := create(other, "pattern-operator", UserGrant{Role: "admin"}, true)

	document := patternDocument(patternParagraph+","+patternList, `,"list_blocks":["10000000-0000-4000-8000-000000000002"]`)
	if list, err := store.BlockPatterns(ctx, site); err != nil || len(list) != 0 {
		t.Fatalf("no patterns yet: %+v %v", list, err)
	}
	for _, actor := range []uuid.UUID{publisher, scoped, foreign} {
		_, err := store.CreateBlockPattern(ctx, site, actor, "Not allowed", document)
		want(err, ErrForbidden)
	}
	_, err := store.CreateBlockPattern(ctx, site, editor, "Bad", patternDocument(patternList, ""))
	want(err, ErrInvalid)
	_, err = store.CreateBlockPattern(ctx, site, editor, " ", document)
	want(err, ErrInvalid)

	saved, err := store.CreateBlockPattern(ctx, site, editor, "  Steps  ", document)
	must(err)
	if saved.Title != "Steps" || saved.Version != 1 || saved.CreatedBy != editor || strings.Join(saved.BlockTypes, " ") != "core.paragraph core.list" {
		t.Fatalf("created: %+v", saved)
	}
	translated, err := store.CreateBlockPattern(ctx, site, translator, "Кроки", patternDocument(patternParagraph, ""))
	must(err)
	read, err := store.BlockPattern(ctx, site, saved.ID)
	must(err)
	var stored, sent any
	must(json.Unmarshal(read.Document, &stored))
	must(json.Unmarshal(document, &sent))
	if fmt.Sprint(stored) != fmt.Sprint(sent) || read.Title != "Steps" || !read.CreatedAt.Equal(saved.CreatedAt) {
		t.Fatalf("read back: %+v %s", read, read.Document)
	}
	list, err := store.BlockPatterns(ctx, site)
	must(err)
	if len(list) != 2 || list[0].Document != nil || list[1].Document != nil {
		t.Fatalf("list: %+v", list)
	}
	_, err = store.BlockPattern(ctx, other, saved.ID)
	want(err, ErrNotFound)
	if foreignList, err := store.BlockPatterns(ctx, other); err != nil || len(foreignList) != 0 {
		t.Fatalf("patterns crossed sites: %+v %v", foreignList, err)
	}

	// The creator or an operator renames and deletes; others cannot.
	_, err = store.RenameBlockPattern(ctx, site, saved.ID, translator, 1, "Taken over")
	want(err, ErrForbidden)
	_, err = store.RenameBlockPattern(ctx, site, saved.ID, foreign, 1, "Taken over")
	want(err, ErrForbidden)
	renamed, err := store.RenameBlockPattern(ctx, site, saved.ID, editor, 1, "Numbered steps")
	if err != nil || renamed.Title != "Numbered steps" || renamed.Version != 2 || renamed.UpdatedAt.Before(renamed.CreatedAt) {
		t.Fatalf("renamed: %+v %v", renamed, err)
	}
	_, err = store.RenameBlockPattern(ctx, site, saved.ID, editor, 1, "Stale")
	want(err, ErrConflict)
	same, err := store.RenameBlockPattern(ctx, site, saved.ID, operator, 2, "Numbered steps")
	if err != nil || same.Version != 2 {
		t.Fatalf("unchanged name: %+v %v", same, err)
	}
	byOperator, err := store.RenameBlockPattern(ctx, site, translated.ID, operator, 1, "Steps (Ukrainian)")
	if err != nil || byOperator.Version != 2 {
		t.Fatalf("operator rename: %+v %v", byOperator, err)
	}
	want(store.DeleteBlockPattern(ctx, site, saved.ID, translator, 2), ErrForbidden)
	want(store.DeleteBlockPattern(ctx, site, saved.ID, editor, 1), ErrConflict)
	must(store.DeleteBlockPattern(ctx, site, saved.ID, editor, 2))
	want(store.DeleteBlockPattern(ctx, site, saved.ID, editor, 2), ErrNotFound)
	_, err = store.RenameBlockPattern(ctx, site, uuid.New(), operator, 1, "Missing")
	want(err, ErrNotFound)

	// A site keeps at most MaxBlockPatterns patterns.
	for index := 1; index < MaxBlockPatterns; index++ {
		_, err := store.CreateBlockPattern(ctx, site, operator, fmt.Sprintf("Pattern %d", index), patternDocument(patternParagraph, ""))
		must(err)
	}
	_, err = store.CreateBlockPattern(ctx, site, operator, "One too many", patternDocument(patternParagraph, ""))
	want(err, ErrBlockPatternLimit)
	if _, err := store.CreateBlockPattern(ctx, other, foreign, "Other site", patternDocument(patternParagraph, "")); err != nil {
		t.Fatalf("another site's limit is its own: %v", err)
	}

	runGuardedDown(t, ctx, engine, dsn, 257, "retained block patterns require a verified pre-update backup")
}
