package storage

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func testDeepProjectionLifecycleContract(t *testing.T, ctx context.Context, writer, reader *Store) {
	t.Helper()
	// This branch fits the revision model but exceeds InnoDB's recursive
	// cascade limit. A sibling filter keeps the root after schema cleanup.
	const levels = 20
	const extraRows = 100
	typeID, contentID := uuid.New(), uuid.New()
	def := TypeDefinition{SiteID: contractSite, TypeID: typeID, Namespace: "contract",
		Key: "deep-projection", Label: "Deep projection cleanup"}
	values := make([]FieldValue, 0, levels+2)
	var parentField uuid.UUID
	var parentValue *uuid.UUID
	for level := range levels {
		layout := "group"
		if level == levels-1 {
			layout = "repeater"
		}
		fieldID, valueID, rowID := uuid.New(), uuid.New(), uuid.New()
		def.Fields = append(def.Fields, FieldDefinition{ID: fieldID, ParentID: parentField,
			Key: "nested", Kind: "container", Layout: layout})
		values = append(values, FieldValue{ID: valueID, FieldID: fieldID, ParentID: parentValue,
			Kind: "container", State: "container", RowID: &rowID, Layout: &layout})
		parentField, parentValue = fieldID, &valueID
	}
	deepField, retainedField := uuid.New(), uuid.New()
	rootField, rootValue := def.Fields[0].ID, values[0].ID
	def.Fields = append(def.Fields,
		FieldDefinition{ID: deepField, ParentID: parentField, Key: "score", Kind: "integer", Filterable: true},
		FieldDefinition{ID: retainedField, ParentID: rootField, Key: "caption", Kind: "text", Filterable: true})
	oldScore, caption := int64(5), "Retained sibling"
	values = append(values,
		FieldValue{ID: uuid.New(), FieldID: deepField, ParentID: parentValue, State: "scalar", Kind: "integer", Integer: &oldScore},
		FieldValue{ID: uuid.New(), FieldID: retainedField, ParentID: &rootValue, Ordinal: 1, State: "scalar", Kind: "text", Text: &caption})
	// Cross the large-replacement threshold with nested containers and a
	// nullable leaf. Removing the last row later also exercises a shape change.
	var nullScore, nullParent uuid.UUID
	for i := range extraRows {
		row := values[levels-1]
		rowID := uuid.New()
		row.ID, row.RowID, row.Ordinal = uuid.New(), &rowID, int64(i+1)
		score := values[levels]
		score.ID, score.ParentID = uuid.New(), &row.ID
		if i == 0 {
			score.State, score.Integer = "null", nil
			nullScore, nullParent = score.ID, row.ID
		}
		values = append(values, row, score)
	}
	if err := writer.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	first, err := writer.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typeID, ContentID: contentID,
		OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Deep draft", Body: []byte(`[]`), Values: values})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/en/deep-projection-contract"
	publish := func(draft Snapshot) PublishedItem {
		t.Helper()
		result, err := writer.Publish(ctx, PublishInput{PublicationChange: PublicationChange{
			SiteID: contractSite, ContentID: contentID, ActorID: contractActor, ExpectedVersion: draft.Version},
			HostID: contractHost, Path: path, Visibility: "public", Revision: draft.Revision})
		if err != nil {
			t.Fatalf("publish deep revision %d: %v", draft.Revision, err)
		}
		return result
	}
	checkCount := func(want int) {
		t.Helper()
		var count int
		err := reader.db.QueryRowContext(ctx, reader.bind("SELECT COUNT(*) FROM published_field_values WHERE content_id=?"),
			reader.id(contentID)).Scan(&count)
		if err != nil || count != want {
			t.Fatalf("deep projection retained %d facts, want %d: %v", count, want, err)
		}
	}
	publication := publish(first)
	checkCount(len(values))
	newScore := int64(7)
	values[levels].Integer = &newScore
	second, err := writer.SaveDraft(ctx, SaveDraftInput{ContentID: contentID, TypeID: typeID, EditorID: contractActor,
		ExpectedVersion: first.Version + 1, Title: "Next deep draft", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`), Values: values})
	if err != nil {
		t.Fatal(err)
	}
	next := publish(second)
	if next.Generation != publication.Generation+1 {
		t.Fatalf("deep republish kept generation %d", next.Generation)
	}
	checkCount(len(values))
	restoredScaleCount(t, ctx, reader, `SELECT COUNT(*) FROM published_field_values
		WHERE content_id=? AND value_id=? AND parent_value_id=? AND revision=? AND publication_generation=? AND state='null'`,
		1, reader.id(contentID), reader.id(nullScore), reader.id(nullParent), next.Revision, next.Generation)
	page, err := reader.LookupPublicPage(ctx, contractSite, contractHost, path)
	if err != nil || !page.NoIndex || page.Title != second.Title || page.Generation != next.Generation {
		t.Fatalf("deep republish did not switch the title, discovery flag and generation together: %v", err)
	}
	var score int64
	err = reader.db.QueryRowContext(ctx, reader.bind(`SELECT integer_value FROM published_field_values
		WHERE content_id=? AND value_id=? AND revision=? AND publication_generation=?`),
		reader.id(contentID), reader.id(values[levels].ID), next.Revision, next.Generation).Scan(&score)
	if err != nil || score != newScore {
		t.Fatalf("deep republish retained the wrong selected score: %d %v", score, err)
	}
	// Republishing the same revision still advances the public generation.
	again := second
	again.Version++
	unchanged := publish(again)
	if unchanged.Revision != next.Revision || unchanged.Generation != next.Generation+1 {
		t.Fatalf("unchanged fields did not advance the public selection: %+v", unchanged)
	}
	removed := values[len(values)-2].ID
	shorter := values[:len(values)-2]
	third, err := writer.SaveDraft(ctx, SaveDraftInput{ContentID: contentID, TypeID: typeID, EditorID: contractActor,
		ExpectedVersion: again.Version + 1, Title: "Removed one row", Body: []byte(`[]`), Values: shorter})
	if err != nil {
		t.Fatal(err)
	}
	next = publish(third)
	checkCount(len(shorter))
	restoredScaleCount(t, ctx, reader, "SELECT COUNT(*) FROM published_field_values WHERE content_id=? AND revision=? AND publication_generation=?", len(shorter), reader.id(contentID), next.Revision, next.Generation)
	restoredScaleCount(t, ctx, reader, "SELECT COUNT(*) FROM published_field_values WHERE content_id=? AND (value_id=? OR parent_value_id=?)", 0, reader.id(contentID), reader.id(removed), reader.id(removed))
	restoredScaleCount(t, ctx, reader, "SELECT COUNT(*) FROM outbox WHERE content_id=? AND event_name='content.published'", 4, reader.id(contentID))

	updated := def
	updated.Fields = slices.Clone(def.Fields)
	updated.Fields[levels].Filterable = false
	if version, err := writer.UpdateTypeSchema(ctx, updated, 1); err != nil || version != 2 {
		t.Fatalf("remove deep branch from public index: %d %v", version, err)
	}
	checkCount(2)
	var retainedParent uuid.UUID
	var retainedCaption string
	err = reader.db.QueryRowContext(ctx, reader.bind(`SELECT parent_value_id,text_value FROM published_field_values
		WHERE content_id=? AND field_id=? AND revision=? AND publication_generation=?`),
		reader.id(contentID), reader.id(retainedField), next.Revision, next.Generation).Scan(&retainedParent, &retainedCaption)
	if err != nil || retainedParent != rootValue || retainedCaption != caption {
		t.Fatalf("deep cleanup removed or disconnected the retained sibling: %v", err)
	}
	retained, err := reader.GetRevision(ctx, contentID, typeID, second.Revision)
	if err != nil || len(retained.Values) != len(values) {
		t.Fatalf("index cleanup altered the immutable revision: %v", err)
	}
}
