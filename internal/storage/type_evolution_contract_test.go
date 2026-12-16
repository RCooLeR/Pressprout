package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
)

var (
	evolutionType    = uuid.NewSHA1(contractType, []byte("evolution"))
	evolutionContent = uuid.NewSHA1(evolutionType, []byte("public item"))
	evolutionPrivate = uuid.NewSHA1(evolutionType, []byte("private item"))
	evolutionRows    = uuid.NewSHA1(evolutionType, []byte("rows"))
	evolutionText    = uuid.NewSHA1(evolutionType, []byte("text"))
	evolutionStatus  = uuid.NewSHA1(evolutionType, []byte("status"))
	evolutionCaption = uuid.NewSHA1(evolutionType, []byte("caption"))
)

const evolutionPath = "/en/schema-evolution"

func testTypeEvolutionContract(t *testing.T, ctx context.Context, s, reader *Store) {
	t.Helper()
	fields, values := nestedFixture(1)
	fields[0].ID = evolutionRows
	fields[1].ID, fields[1].ParentID = evolutionText, evolutionRows
	values[0].FieldID, values[1].FieldID = evolutionText, evolutionRows
	fields = append(fields, FieldDefinition{ID: evolutionStatus, Key: "status", Kind: "text", Filterable: true})
	status := "available"
	values = append(values, FieldValue{ID: uuid.New(), FieldID: evolutionStatus, Ordinal: 1, State: "scalar", Kind: "text", Text: &status})
	def := TypeDefinition{SiteID: contractSite, TypeID: evolutionType, Namespace: "contract", Key: "evolution", Label: "Schema evolution", Fields: fields}
	if err := s.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	create := CreateDraftInput{
		SiteID: contractSite, TypeID: evolutionType, ContentID: evolutionContent, OwnerID: contractActor,
		EditorID: contractActor, Locale: "en", Title: "Selected from v1", Body: json.RawMessage(`["v1"]`), Values: values,
	}
	initial, err := s.CreateDraft(ctx, create)
	if err != nil || initial.SchemaVersion != 1 {
		t.Fatalf("create v1: schema %d, %v", initial.SchemaVersion, err)
	}
	private := create
	private.ContentID, private.Title = evolutionPrivate, "Private"
	if _, err := s.CreateDraft(ctx, private); err != nil {
		t.Fatal(err)
	}
	publish := PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: evolutionPrivate, ActorID: contractActor, ExpectedVersion: 1},
		HostID:            contractHost, Revision: 1, Path: evolutionPath + "-private", Visibility: "private",
	}
	if _, err := s.Publish(ctx, publish); err != nil {
		t.Fatal(err)
	}
	draftValues := append([]FieldValue(nil), values...)
	draftText := "draft only"
	draftValues[0].Text = &draftText
	draft := SaveDraftInput{
		ContentID: evolutionContent, TypeID: evolutionType, EditorID: contractActor,
		ExpectedVersion: initial.Version, Title: "Draft from v1", Body: json.RawMessage(`["draft"]`), Values: draftValues,
	}
	saved, err := s.SaveDraft(ctx, draft)
	if err != nil || saved.SchemaVersion != 1 {
		t.Fatalf("save v1: schema %d, %v", saved.SchemaVersion, err)
	}
	publish.ContentID, publish.ExpectedVersion, publish.Path, publish.Visibility = evolutionContent, saved.Version, evolutionPath, "public"
	before, err := s.Publish(ctx, publish)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ListPublished(ctx, evolutionQuery("row 0")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled nested filter: %v", err)
	}

	next := def
	next.Fields = append([]FieldDefinition(nil), fields...)
	next.Fields[1].Key, next.Fields[1].Filterable = "renamed", true
	next.Fields[2].Filterable = false
	next.Fields = append(next.Fields, FieldDefinition{ID: evolutionCaption, Key: "caption", Kind: "text"})
	tab := FieldTab{GroupID: uuid.NewSHA1(evolutionType, []byte("tab group")), ID: uuid.NewSHA1(evolutionType, []byte("tab")),
		Label: "Publishing", Placement: "left"}
	next.Fields[2].EditorTab, next.Fields[3].EditorTab = tab, tab
	for _, incompatible := range []struct {
		name   string
		change func(*TypeDefinition)
	}{
		{"remove field", func(d *TypeDefinition) { d.Fields = d.Fields[:2] }},
		{"change kind", func(d *TypeDefinition) { d.Fields[2].Kind = "integer" }},
		{"move field", func(d *TypeDefinition) { d.Fields[1].ParentID = uuid.Nil }},
		{"change layout", func(d *TypeDefinition) { d.Fields[0].Layout = "other" }},
		{"change required flag", func(d *TypeDefinition) { d.Fields[1].Required = false }},
		{"change max length", func(d *TypeDefinition) { d.Fields[1].MaxLength = 10 }},
		{"add required field", func(d *TypeDefinition) { d.Fields[3].Required = true }},
	} {
		rejected := next
		rejected.Fields = append([]FieldDefinition(nil), next.Fields...)
		incompatible.change(&rejected)
		if _, err := s.UpdateTypeSchema(ctx, rejected, 1); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: update returned %v", incompatible.name, err)
		}
	}
	for _, store := range []*Store{s, reader} {
		if version, err := store.UpdateTypeSchema(ctx, next, 1); err != nil || version != 2 {
			t.Fatalf("update/replay: schema %d, %v", version, err)
		}
	}
	editor, err := reader.TypeSchemaStatus(ctx, contractSite, evolutionType)
	if err != nil || len(editor.Definition.Fields) != 4 ||
		editor.Definition.Fields[2].EditorTab != tab || editor.Definition.Fields[3].EditorTab != tab {
		t.Fatalf("editor tab metadata was not retained: %v", err)
	}
	conflicting := next
	conflicting.Fields = append([]FieldDefinition(nil), next.Fields...)
	conflicting.Fields[1].Key = "different"
	if _, err := s.UpdateTypeSchema(ctx, conflicting, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale incompatible replay returned %v", err)
	}
	after := assertEvolutionPublication(t, ctx, reader)
	if after.Generation != before.Generation || !after.PublishedAt.Equal(before.PublishedAt) {
		t.Fatal("schema update changed the existing publication selection")
	}
	assertEvolutionRevision(t, ctx, reader, 1, 1, "row 0", 3)
	assertEvolutionRevision(t, ctx, reader, 2, 1, draftText, 3)

	publish.ExpectedVersion++
	if _, err := s.Publish(ctx, publish); err != nil {
		t.Fatalf("republish v1 revision after v2 activation: %v", err)
	}
	assertEvolutionPublication(t, ctx, reader)
	caption := "new field"
	draft.Values = append(draftValues, FieldValue{ID: uuid.New(), FieldID: evolutionCaption, Ordinal: 2, State: "scalar", Kind: "text", Text: &caption})
	draft.ExpectedVersion = publish.ExpectedVersion + 1
	draft.Title = "Draft from v2"
	saved, err = reader.SaveDraft(ctx, draft)
	if err != nil || saved.SchemaVersion != 2 || saved.Revision != 3 {
		t.Fatalf("save after activation: schema %d, revision %d, %v", saved.SchemaVersion, saved.Revision, err)
	}
	assertTypeEvolutionRestored(t, ctx, reader)
}

func evolutionQuery(text string) ArchiveQuery {
	return ArchiveQuery{
		SiteID: contractSite, TypeID: evolutionType, Locale: "en", Limit: 10,
		Filter: &FilterExpr{Op: "any", FieldID: evolutionRows, Children: []FilterExpr{{Op: "eq", FieldID: evolutionText, Value: text}}},
	}
}

func assertEvolutionPublication(t *testing.T, ctx context.Context, s *Store) PublishedItem {
	t.Helper()
	pub, redirect, err := s.ResolvePublic(ctx, contractSite, contractHost, evolutionPath)
	if err != nil || redirect || pub.ContentID != evolutionContent || pub.Revision != 1 || pub.Title != "Selected from v1" {
		t.Fatalf("public v1 snapshot: %+v, redirect %t, %v", pub, redirect, err)
	}
	items, err := s.ListPublished(ctx, evolutionQuery("row 0"))
	if err != nil || len(items) != 1 || items[0].ContentID != evolutionContent || items[0].Generation != pub.Generation {
		t.Fatalf("active nested filter over published v1 selection: %+v, %v", items, err)
	}
	items, err = s.ListPublished(ctx, evolutionQuery("draft only"))
	if err != nil || len(items) != 0 {
		t.Fatalf("draft metadata leaked into archive: %+v, %v", items, err)
	}
	disabled := evolutionQuery("")
	disabled.Filter = &FilterExpr{Op: "eq", FieldID: evolutionStatus, Value: "available"}
	if _, err := s.ListPublished(ctx, disabled); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled filter after activation: %v", err)
	}
	if _, _, err := s.ResolvePublic(ctx, contractSite, contractHost, evolutionPath+"-private"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private publication resolved: %v", err)
	}
	articles, err := s.LoadPublishedArticles(ctx, contractSite, []PublishedItem{pub})
	if err != nil || len(articles) != 1 || articles[0].SchemaVersion != 1 || string(articles[0].Body) != `["v1"]` {
		t.Fatalf("hydrate v1 publication: %+v, %v", articles, err)
	}
	return pub
}

func assertEvolutionRevision(t *testing.T, ctx context.Context, s *Store, revision, schema int64, text string, values int) {
	t.Helper()
	snap, err := s.GetRevision(ctx, evolutionContent, evolutionType, revision)
	if err != nil || snap.SchemaVersion != schema || len(snap.Values) != values {
		t.Fatalf("revision %d: schema %d, %d values, %v", revision, snap.SchemaVersion, len(snap.Values), err)
	}
	for _, value := range snap.Values {
		if value.FieldID == evolutionText && value.Text != nil && *value.Text == text && value.ParentID != nil {
			return
		}
	}
	t.Fatalf("revision %d lost nested value %q", revision, text)
}

func assertTypeEvolutionRestored(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	assertEvolutionPublication(t, ctx, s)
	assertEvolutionRevision(t, ctx, s, 1, 1, "row 0", 3)
	assertEvolutionRevision(t, ctx, s, 2, 1, "draft only", 3)
	assertEvolutionRevision(t, ctx, s, 3, 2, "draft only", 4)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM schema_versions WHERE type_id=?", 2, s.id(evolutionType))
	status, err := s.TypeSchemaStatus(ctx, contractSite, evolutionType)
	if err != nil || status.Version != 2 || status.Update != nil || len(status.Definition.Fields) != 4 {
		t.Fatalf("restored type status: %+v, %v", status, err)
	}
	for _, want := range []struct {
		version int64
		key     string
		count   int
	}{{1, "text", 3}, {2, "renamed", 4}} {
		fields, err := s.retainedSchema(ctx, s.db, evolutionType, want.version)
		if err != nil || len(fields) != want.count {
			t.Fatalf("retained schema %d: %d fields, %v", want.version, len(fields), err)
		}
		var key string
		for _, field := range fields {
			if field.ID == evolutionText {
				key = field.Key
			}
		}
		if key != want.key {
			t.Fatalf("retained schema %d: nested key %q, want %q", want.version, key, want.key)
		}
	}
}

func testTypeEvolutionRecovery(t *testing.T, ctx context.Context, s, second *Store) {
	t.Helper()
	typeID, enabled, disabled := scaleID(t), scaleID(t), scaleID(t)
	def := TypeDefinition{
		SiteID: contractSite, TypeID: typeID, Namespace: "contract", Key: "evolution-recovery", Label: "Schema recovery",
		Fields: []FieldDefinition{
			{ID: enabled, Key: "enable", Kind: "text"},
			{ID: disabled, Key: "disable", Kind: "text", Filterable: true},
		},
	}
	if err := s.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	old, replacement, stable := "original", "replacement", "stable"
	values := []FieldValue{
		{ID: uuid.New(), FieldID: enabled, State: "scalar", Kind: "text", Text: &old},
		{ID: uuid.New(), FieldID: disabled, Ordinal: 1, State: "scalar", Kind: "text", Text: &stable},
	}
	var first PublishInput
	var batchEnd uuid.UUID
	count := typeSchemaBatchSize + 1
	for i := range count {
		id := scaleID(t)
		draft, err := s.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: typeID, ContentID: id, OwnerID: contractActor, EditorID: contractActor,
			Locale: "en", Title: old, Body: json.RawMessage(`[]`), Values: values,
		})
		if err != nil {
			t.Fatal(err)
		}
		publish := PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: id, ActorID: contractActor, ExpectedVersion: draft.Version},
			HostID:            contractHost, Revision: draft.Revision, Path: fmt.Sprintf("/en/schema-recovery-%d", i), Visibility: "public",
		}
		if _, err := s.Publish(ctx, publish); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = publish
		}
		if i == typeSchemaBatchSize-1 {
			batchEnd = id
		}
	}
	next := def
	next.Fields = append([]FieldDefinition(nil), def.Fields...)
	next.Fields[0].Filterable, next.Fields[1].Filterable = true, false
	interrupted := errors.New("interrupted schema update")
	stopAfter := func(point string) {
		t.Helper()
		s.provisionHook = func(at string) error {
			if at == point {
				return interrupted
			}
			return nil
		}
		defer func() { s.provisionHook = nil }()
		if _, err := s.UpdateTypeSchema(ctx, next, 1); !errors.Is(err, interrupted) {
			t.Fatalf("stop at %s: %v", point, err)
		}
	}
	query := func(field uuid.UUID, text string) ArchiveQuery {
		return ArchiveQuery{SiteID: contractSite, TypeID: typeID, Locale: "en", Limit: count, Filter: &FilterExpr{Op: "eq", FieldID: field, Value: text}}
	}
	assertMatches := func(field uuid.UUID, text string, want int) []PublishedItem {
		t.Helper()
		items, err := second.ListPublished(ctx, query(field, text))
		if err != nil || len(items) != want {
			t.Fatalf("filter %q matched %d items, want %d: %v", text, len(items), want, err)
		}
		return items
	}
	assertStatus := func(version int64, phase string, active TypeDefinition, cursor *uuid.UUID) {
		t.Helper()
		status, err := second.TypeSchemaStatus(ctx, contractSite, typeID)
		if err != nil || status.Version != version || !slices.Equal(status.Definition.Fields, active.Fields) {
			t.Fatalf("type status after %s: %+v, %v", phase, status, err)
		}
		if phase == "" {
			if status.Update != nil {
				t.Fatalf("completed update remains in type status: %+v", status.Update)
			}
			return
		}
		update := status.Update
		if update == nil || update.Phase != phase || update.BaseVersion != 1 || update.TargetVersion != 2 ||
			!slices.Equal(update.Definition.Fields, next.Fields) {
			t.Fatalf("type status update after %s: %+v", phase, update)
		}
		if cursor == nil {
			if update.LastContentID != nil {
				t.Fatalf("%s cursor was not reset: %s", phase, update.LastContentID)
			}
		} else if update.LastContentID == nil || *update.LastContentID != *cursor {
			t.Fatalf("%s cursor: got %v, want %s", phase, update.LastContentID, cursor)
		}
	}

	stopAfter("schema.build.batch")
	assertStatus(1, "build", def, &batchEnd)
	if _, err := second.ListPublished(ctx, query(enabled, old)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("pending filter exposed before activation: %v", err)
	}
	assertMatches(disabled, stable, count)
	conflicting := next
	conflicting.Fields = append([]FieldDefinition(nil), next.Fields...)
	conflicting.Fields[0].Key = "different"
	if _, err := second.UpdateTypeSchema(ctx, conflicting, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("competing update replaced the pending job: %v", err)
	}

	// This publication is behind the committed build cursor. The writer must
	// refresh both sets of filter facts since the remaining build skips it.
	values[0].Text = &replacement
	draft, err := second.SaveDraft(ctx, SaveDraftInput{
		ContentID: first.ContentID, TypeID: typeID, EditorID: contractActor, ExpectedVersion: first.ExpectedVersion + 1,
		Title: replacement, Body: json.RawMessage(`[]`), Values: values,
	})
	if err != nil || draft.SchemaVersion != 1 {
		t.Fatalf("save while build is pending: schema %d, %v", draft.SchemaVersion, err)
	}
	first.Revision, first.ExpectedVersion = draft.Revision, draft.Version
	pub, err := second.Publish(ctx, first)
	if err != nil {
		t.Fatalf("publish while build is pending: %v", err)
	}
	assertMatches(disabled, stable, count)

	stopAfter("schema.activated")
	assertStatus(2, "cleanup", next, nil)
	assertMatches(enabled, old, count-1)
	items := assertMatches(enabled, replacement, 1)
	if items[0].ContentID != first.ContentID || items[0].Generation != pub.Generation {
		t.Fatalf("recovery did not use the generation published during build: %+v", items[0])
	}
	if _, err := second.ListPublished(ctx, query(disabled, stable)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled filter available after activation: %v", err)
	}
	stopAfter("schema.cleanup.batch")
	assertStatus(2, "cleanup", next, &batchEnd)
	assertMatches(enabled, replacement, 1)
	if _, err := second.UpdateTypeSchema(ctx, conflicting, 2); !errors.Is(err, ErrConflict) {
		t.Fatalf("different target resumed cleanup: %v", err)
	}
	if version, err := second.UpdateTypeSchema(ctx, next, 2); err != nil || version != 2 {
		t.Fatalf("resume cleanup: schema %d, %v", version, err)
	}
	assertStatus(2, "", next, nil)
	restoredScaleCount(t, ctx, second, "SELECT COUNT(*) FROM published_field_values WHERE type_id=? AND field_id=?", 0, s.id(typeID), s.id(disabled))
	assertMatches(enabled, old, count-1)
	assertMatches(enabled, replacement, 1)
	contentGeneration := func() int64 {
		t.Helper()
		var gen int64
		if err := s.db.QueryRowContext(ctx, s.bind("SELECT generation FROM dependency_generations WHERE site_id=? AND scope='content' AND scope_key='en'"), s.id(contractSite)).Scan(&gen); err != nil {
			t.Fatal(err)
		}
		return gen
	}
	before := contentGeneration()
	if version, err := s.UpdateTypeSchema(ctx, next, 2); err != nil || version != 2 || contentGeneration() != before {
		t.Fatalf("unchanged definition advanced version or listing generation: version=%d err=%v", version, err)
	}
	start, results := make(chan struct{}), make(chan error, 2)
	for i, store := range []*Store{s, second} {
		edit := next
		edit.Fields = slices.Clone(next.Fields)
		edit.Fields[0].Key = fmt.Sprintf("renamed_%d", i)
		go func() {
			<-start
			_, err := store.UpdateTypeSchema(ctx, edit, 2)
			results <- err
		}()
	}
	close(start)
	left, right := <-results, <-results
	if !((left == nil && errors.Is(right, ErrConflict)) || (right == nil && errors.Is(left, ErrConflict))) {
		t.Fatalf("competing schema edits: %v, %v", left, right)
	}
	if contentGeneration() != before+1 {
		t.Fatal("one accepted schema edit must advance the listing generation once")
	}
	if _, err := s.UpdateTypeSchema(ctx, next, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("replaying an edit after a later version was activated: %v", err)
	}
}
