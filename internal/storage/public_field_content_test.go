package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestPublicFieldContentContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	release, order, secret := uuid.New(), uuid.New(), uuid.New()
	def := TypeDefinition{SiteID: site, TypeID: kind, Namespace: "site", Key: "documentation", Label: "Documentation", Fields: []FieldDefinition{{ID: release, Key: "release", Kind: "text", Public: true, Filterable: true}, {ID: order, Key: "position", Kind: "integer", Public: true, Filterable: true}, {ID: secret, Key: "secret", Kind: "text", Filterable: true}}}
	must(store.ProvisionType(ctx, def))
	makeItem := func(title, visibility string, target uuid.UUID, n *int64) Snapshot {
		t.Helper()
		text := "v1"
		hidden := "private"
		values := []FieldValue{{ID: uuid.New(), FieldID: release, Kind: "text", State: "scalar", Text: &text}, {ID: uuid.New(), FieldID: secret, Kind: "text", State: "scalar", Text: &hidden, Ordinal: 1}}
		if n != nil {
			values = append(values, FieldValue{ID: uuid.New(), FieldID: order, Kind: "integer", State: "scalar", Integer: n, Ordinal: 2})
		} else if title == "null" {
			values = append(values, FieldValue{ID: uuid.New(), FieldID: order, Kind: "integer", State: "null", Ordinal: 2})
		}
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: title, Slug: uuid.NewString(), Body: []byte("[]"), Values: values})
		must(err)
		if visibility != "draft" {
			_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: target, Revision: 1, Visibility: visibility, Path: "/" + draft.ContentID.String()})
			must(err)
		}
		return draft
	}
	a, b := int64(1), int64(2)
	first := makeItem("first", "public", host, &a)
	_ = makeItem("second", "public", host, &b)
	_ = makeItem("tied", "public", host, &a)
	_ = makeItem("missing", "public", host, nil)
	_ = makeItem("null", "public", host, nil)
	_ = makeItem("private", "private", host, &a)
	_ = makeItem("other-host", "public", uuid.New(), &a)
	_ = makeItem("draft", "draft", host, &a)
	q := PublicFieldQuery{Base: PublicContentQuery{SiteID: site, HostID: host, Locale: "en", Namespace: "site", TypeKey: "documentation", Limit: 2}, Filters: []PublicFieldFilter{{Key: "release", Value: "v1"}}, Sort: "position"}
	// Explain the exact parameterized production query on each supported engine.
	planSQL, planArgs, err := store.publicFieldContentSQL(q, "site", "documentation", "Documentation", kind, def.Fields[1], def.Fields, []FilterExpr{{Op: "eq", FieldID: release, Value: "v1"}}, []int64{1})
	must(err)
	plan, err := store.db.QueryContext(ctx, "EXPLAIN "+store.bind(planSQL), planArgs...)
	must(err)
	columns, err := plan.Columns()
	must(err)
	rows := 0
	for plan.Next() {
		values := make([]any, len(columns))
		targets := make([]any, len(values))
		for i := range values {
			targets[i] = &values[i]
		}
		must(plan.Scan(targets...))
		rows++
	}
	must(plan.Err())
	must(plan.Close())
	if rows == 0 {
		t.Fatal("empty query plan")
	}
	t.Logf("field query EXPLAIN returned %d rows", rows)
	page, err := store.ListPublicFieldContent(ctx, q)
	must(err)
	if len(page.Items) != 2 || page.Items[0].SortValue == nil || *page.Items[0].SortValue != 1 || page.Items[1].SortValue == nil || *page.Items[1].SortValue != 1 || page.Items[0].ContentID == page.Items[1].ContentID {
		t.Fatalf("wrong ordered page: %+v", page.Items)
	}
	last := page.Items[1]
	stalePolicy := page.Policy
	staleCursor := &PublicFieldCursor{ID: last.ContentID, PublishedAt: last.PublishedAt, SortValue: last.SortValue, Policy: stalePolicy}
	q.After = &PublicFieldCursor{ID: last.ContentID, PublishedAt: last.PublishedAt, SortValue: last.SortValue, Policy: page.Policy}
	next, err := store.ListPublicFieldContent(ctx, q)
	must(err)
	if len(next.Items) != 2 || next.Items[0].Title != "second" || next.Items[1].SortValue != nil {
		t.Fatalf("wrong null continuation: %+v", next.Items)
	}
	nullCursor := next.Items[1]
	q.After = &PublicFieldCursor{ID: nullCursor.ContentID, PublishedAt: nullCursor.PublishedAt, SortValue: nil, Policy: page.Policy}
	final, err := store.ListPublicFieldContent(ctx, q)
	must(err)
	if len(final.Items) != 1 || final.Items[0].SortValue != nil || final.Items[0].ContentID == nullCursor.ContentID {
		t.Fatal("null/missing continuation skipped or duplicated a row")
	}
	q.After = nil
	q.Sort = "-position"
	page, err = store.ListPublicFieldContent(ctx, q)
	must(err)
	if page.Items[0].Title != "second" || page.Items[1].SortValue == nil || *page.Items[1].SortValue != 1 {
		t.Fatal("descending order wrong")
	}
	must(store.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: 2}))
	q.Sort = "position"
	page, err = store.ListPublicFieldContent(ctx, q)
	must(err)
	if len(page.Items) != 2 || page.Items[0].Title != "tied" || page.Items[1].Title != "second" {
		t.Fatal("withdrawn item remained queryable")
	}
	q.Sort = ""
	q.Filters = []PublicFieldFilter{{Key: "release", Value: "v1"}, {Key: "position", Value: "1"}}
	page, err = store.ListPublicFieldContent(ctx, q)
	must(err)
	if len(page.Items) != 1 || page.Items[0].Title != "tied" {
		t.Fatal("AND integer filter mismatch")
	}
	q.Filters[1].Value = "01"
	if _, err = store.ListPublicFieldContent(ctx, q); !errors.Is(err, ErrInvalid) {
		t.Fatal("noncanonical integer accepted")
	}
	q.Sort = ""
	q.Filters = []PublicFieldFilter{{Key: "secret", Value: "private"}}
	if _, err = store.ListPublicFieldContent(ctx, q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("private filter accepted: %v", err)
	}
	def.Fields[2].Public = true
	_, err = store.UpdateTypeSchema(ctx, def, 1)
	must(err)
	q.Sort = "position"
	q.Filters = []PublicFieldFilter{{Key: "release", Value: "v1"}}
	q.After = staleCursor
	if _, err = store.ListPublicFieldContent(ctx, q); !errors.Is(err, ErrInvalid) {
		t.Fatal("cursor survived field policy change")
	}
	q.Sort = ""
	q.After = nil
	q.Filters = []PublicFieldFilter{{Key: "secret", Value: "private"}}
	page, err = store.ListPublicFieldContent(ctx, q)
	must(err)
	if len(page.Items) != 0 {
		t.Fatal("historically private field became queryable")
	}
	def.Fields[0].Public = false
	_, err = store.UpdateTypeSchema(ctx, def, 2)
	must(err)
	q.Filters = []PublicFieldFilter{{Key: "release", Value: "v1"}}
	if _, err = store.ListPublicFieldContent(ctx, q); !errors.Is(err, ErrInvalid) {
		t.Fatal("revoked public field remained queryable")
	}
}

func TestPublicFilteredSearchContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	release, position, secret := uuid.New(), uuid.New(), uuid.New()
	def := TypeDefinition{SiteID: site, TypeID: kind, Namespace: "site", Key: "docs", Label: "Docs", Fields: []FieldDefinition{{ID: release, Key: "release", Kind: "text", Public: true, Filterable: true}, {ID: position, Key: "position", Kind: "integer", Public: true, Filterable: true}, {ID: secret, Key: "secret", Kind: "text", Filterable: true}}}
	must(store.ProvisionType(ctx, def))
	makeItem := func(title, visibility string, target uuid.UUID, n *int64) Snapshot {
		t.Helper()
		text := "v1"
		values := []FieldValue{{ID: uuid.New(), FieldID: release, Kind: "text", State: "scalar", Text: &text}, {ID: uuid.New(), FieldID: position, Kind: "integer", State: "scalar", Integer: n, Ordinal: 1}, {ID: uuid.New(), FieldID: secret, Kind: "text", State: "scalar", Text: &text, Ordinal: 2}}
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: title, Slug: uuid.NewString(), Body: []byte("[]"), Values: values})
		must(err)
		_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: target, Revision: 1, Visibility: visibility, Path: "/" + draft.ContentID.String()})
		must(err)
		return draft
	}
	a, b := int64(1), int64(2)
	q := PublicFieldQuery{Base: PublicContentQuery{SiteID: site, HostID: host, Locale: "en", Namespace: "site", TypeKey: "docs", Limit: 2}}
	// Keyword filtering must occur before LIMIT and be rechecked at release.
	_ = makeItem("common alpha", "public", host, &a)
	_ = makeItem("common beta", "public", host, &a)
	_ = makeItem("common mismatch", "public", host, &b)
	_ = makeItem("What is common", "public", host, &b)
	searchBase := q.Base
	searchBase.Limit = 1
	searchFilters := []PublicFieldFilter{{Key: "release", Value: "v1"}, {Key: "position", Value: "1"}}
	// Inspect the same builder used by production with representative bindings.
	planPolicy := publicFieldPolicy{typeID: kind, active: def.Fields, expressions: []FilterExpr{{Op: "eq", FieldID: release, Value: "v1"}, {Op: "eq", FieldID: position, Value: int64(1)}}, eligible: []int64{1}}
	planSQL, planArgs, err := store.publicFilteredSearchSQL(searchBase, planPolicy, []string{"common"})
	must(err)
	plan, err := store.db.QueryContext(ctx, "EXPLAIN "+store.bind(planSQL), planArgs...)
	must(err)
	columns, err := plan.Columns()
	must(err)
	planRows := 0
	for plan.Next() {
		values := make([]any, len(columns))
		targets := make([]any, len(values))
		for i := range values {
			targets[i] = &values[i]
		}
		must(plan.Scan(targets...))
		for i, v := range values {
			if b, ok := v.([]byte); ok {
				values[i] = string(b)
			}
		}
		t.Logf("filtered search EXPLAIN: %v", values)
		planRows++
	}
	must(plan.Err())
	must(plan.Close())
	if planRows == 0 {
		t.Fatal("empty filtered search query plan")
	}

	hits, subject, selected, err := store.SearchPublicFilteredPage(ctx, searchBase, searchFilters, "common", false, "")
	must(err)
	if subject || len(hits) != 1 || hits[0].Title == "common mismatch" {
		t.Fatalf("bad filtered search page: %+v", hits)
	}
	fallback, usedSubject, _, err := store.SearchPublicFilteredPage(ctx, searchBase, searchFilters, "What is common", false, "")
	must(err)
	if !usedSubject || len(fallback) != 1 || fallback[0].Title == "What is common" {
		t.Fatal("fallback was not scoped to the filters")
	}
	firstHit := hits[0]
	searchBase.After = &ArchiveCursor{ContentID: firstHit.ContentID, PublishedAt: firstHit.PublishedAt}
	hits, _, _, err = store.SearchPublicFilteredPage(ctx, searchBase, searchFilters, "common", false, selected.Policy)
	must(err)
	if len(hits) != 1 || hits[0].ContentID == firstHit.ContentID || hits[0].Title == "common mismatch" {
		t.Fatal("filtered continuation missed or repeated a match")
	}
	searchBase.After = nil
	checked, err := store.RecheckPublicFilteredSearch(ctx, searchBase, uuid.Nil, selected, []PublishedItem{firstHit}, searchFilters, "common", false)
	must(err)
	if len(checked) != 1 {
		t.Fatal("matching candidate did not survive release check")
	}
	changed := []PublicFieldFilter{{Key: "release", Value: "v1"}, {Key: "position", Value: "2"}}
	checked, err = store.RecheckPublicFilteredSearch(ctx, searchBase, uuid.Nil, selected, []PublishedItem{firstHit}, changed, "common", false)
	must(err)
	if len(checked) != 0 {
		t.Fatal("stale field predicate survived release check")
	}

	// A withdrawal and later republication must invalidate the old candidate.
	must(store.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: firstHit.ContentID, ActorID: actor, ExpectedVersion: 2}))
	checked, err = store.RecheckPublicFilteredSearch(ctx, searchBase, uuid.Nil, selected, []PublishedItem{firstHit}, searchFilters, "common", false)
	must(err)
	if len(checked) != 0 {
		t.Fatal("withdrawn candidate survived")
	}
	_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: firstHit.ContentID, ActorID: actor, ExpectedVersion: 3}, HostID: host, Revision: 1, Visibility: "public", Path: "/" + firstHit.ContentID.String()})
	must(err)
	checked, err = store.RecheckPublicFilteredSearch(ctx, searchBase, uuid.Nil, selected, []PublishedItem{firstHit}, searchFilters, "common", false)
	must(err)
	if len(checked) != 0 {
		t.Fatal("republished candidate retained stale generation")
	}
	if _, err = store.RecheckPublicFilteredSearch(ctx, searchBase, uuid.New(), selected, nil, searchFilters, "common", false); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("restore epoch mismatch accepted")
	}
	wrongHost := searchBase
	wrongHost.HostID = uuid.New()
	if got, _, _, err := store.SearchPublicFilteredPage(ctx, wrongHost, searchFilters, "common", false, ""); err != nil && !errors.Is(err, ErrNotFound) || len(got) > 0 {
		t.Fatalf("other host isolation failed: %v", err)
	}
	wrongLocale := searchBase
	wrongLocale.Locale = "fr"
	if got, _, _, err := store.SearchPublicFilteredPage(ctx, wrongLocale, searchFilters, "common", false, ""); err != nil && !errors.Is(err, ErrNotFound) || len(got) > 0 {
		t.Fatalf("other locale isolation failed: %v", err)
	}
	wrongType := searchBase
	wrongType.TypeKey = "other"
	if _, _, _, err := store.SearchPublicFilteredPage(ctx, wrongType, searchFilters, "common", false, ""); !errors.Is(err, ErrNotFound) {
		t.Fatal("wrong type accepted")
	}
	def.Fields[2].Public = true
	_, err = store.UpdateTypeSchema(ctx, def, 1)
	must(err)
	privateHits, _, _, err := store.SearchPublicFilteredPage(ctx, searchBase, []PublicFieldFilter{{Key: "secret", Value: "v1"}}, "common", false, "")
	must(err)
	if len(privateHits) != 0 {
		t.Fatal("historically private field became searchable")
	}
	selected, err = store.ResolvePublicSearchType(ctx, searchBase)
	must(err)
	searchFilters[1].Value = "01"
	if _, _, _, err = store.SearchPublicFilteredPage(ctx, searchBase, searchFilters, "common", false, ""); !errors.Is(err, ErrInvalid) {
		t.Fatal("noncanonical integer accepted")
	}
	searchFilters[1].Value = "1"
	def.Fields[0].Public = false
	_, err = store.UpdateTypeSchema(ctx, def, 2)
	must(err)
	if _, err = store.RecheckPublicFilteredSearch(ctx, searchBase, uuid.Nil, selected, []PublishedItem{firstHit}, searchFilters, "common", false); !errors.Is(err, ErrInvalid) {
		t.Fatal("stale active policy accepted")
	}

}
