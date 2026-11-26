package storage

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestRevisionFieldEditContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	adminOnly, err := NewFieldEditRoles([]string{"admin"})
	if err != nil {
		t.Fatal(err)
	}
	editable, protected, copied, shared, attachment := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: editable, Key: "summary", Kind: "text"},
		{ID: protected, Key: "credit", Kind: "text", EditRoles: adminOnly},
		{ID: copied, Key: "source_credit", Kind: "text", EditRoles: adminOnly, TranslationPolicy: TranslationCopyOnce},
		{ID: shared, Key: "licence", Kind: "text", EditRoles: adminOnly, TranslationPolicy: TranslationShared},
		{ID: attachment, Key: "attachment", Kind: "reference", ReferenceEditor: "file", EditRoles: adminOnly},
	}
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "field_roles", Label: "Field roles", Fields: fields}); err != nil {
		t.Fatal(err)
	}
	value := func(field uuid.UUID, ordinal int64, text string) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, Ordinal: ordinal, Kind: "text", State: "scalar", Text: &text}
	}
	find := func(draft Snapshot, field uuid.UUID) FieldValue {
		for _, value := range draft.Values {
			if value.FieldID == field {
				return value
			}
		}
		return FieldValue{}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("error = %v, want %v", err, expected)
		}
	}
	fileID := uuid.New()
	originalFile := registerEditorialTestMedia(t, ctx, store, contractSite, fileID, "original.pdf", "application/pdf")
	replacement := registerEditorialTestMedia(t, ctx, store, contractSite, fileID, "replacement.pdf", "application/pdf")
	if err := store.SetMediaEditorial(ctx, contractSite, replacement.ID, true); err != nil {
		t.Fatal(err)
	}
	draft := CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: contractContent,
		OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Article", Slug: "article",
		Body: []byte("[]"), Values: []FieldValue{value(editable, 0, "Original"), value(protected, 1, "Credit"),
			value(copied, 2, "Source"), value(shared, 3, "License"),
			{ID: uuid.New(), FieldID: attachment, Ordinal: 4, State: "scalar", Kind: "reference", Reference: &originalFile.ID}},
		FieldEditRole: "editor"}
	_, err = store.CreateDraft(ctx, draft)
	want(err, ErrForbidden)
	draft.FieldEditRole = "admin"
	initial, err := store.CreateDraft(ctx, draft)
	want(err, nil)

	save := SaveDraftInput{ContentID: initial.ContentID, TypeID: initial.TypeID, EditorID: contractActor,
		ExpectedVersion: initial.Version, Title: initial.Title, Slug: initial.Slug,
		Body: initial.Body, FieldEditRole: "editor"}
	save.Values = slices.Clone(initial.Values)
	bogus := "Forged"
	for i := range save.Values {
		if save.Values[i].FieldID == protected {
			save.Values[i].Text = &bogus
		}
	}
	_, err = store.SaveDraft(ctx, save)
	want(err, ErrForbidden)
	save.Values = []FieldValue{value(editable, 1, "Edited")}
	edited, err := store.SaveDraft(ctx, save)
	want(err, nil)
	if !sameRestrictedFieldValue(find(initial, protected), find(edited, protected)) {
		t.Fatal("partial save changed the protected field occurrence")
	}
	_, err = store.SaveDraft(ctx, save)
	want(err, ErrConflict)

	save.Values, save.ExpectedVersion, save.FieldEditRole = slices.Clone(edited.Values), edited.Version, "admin"
	for i := range save.Values {
		if save.Values[i].FieldID == protected || save.Values[i].FieldID == shared {
			save.Values[i].Text = &bogus
		}
	}
	latest, err := store.SaveDraft(ctx, save)
	want(err, nil)
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: contractSite},
		ContentID: latest.ContentID, EditorID: contractActor, Revision: initial.Revision,
		ExpectedVersion: latest.Version, FieldEditRole: "editor"})
	want(err, nil)
	if *find(restored, editable).Text != "Original" ||
		!sameRestrictedFieldValue(find(latest, protected), find(restored, protected)) ||
		restored.SharedEditionID != latest.SharedEditionID {
		t.Fatal("restore failed to replay editable values while retaining current protected values")
	}

	translation := TranslationDraftInput{SiteID: contractSite, SourceContentID: restored.ContentID,
		SourceRevision: initial.Revision, ExpectedSourceVersion: restored.Version, OwnerID: contractActor,
		EditorID: contractActor, Locale: "uk", Title: "Translation", Slug: "translation", Body: initial.Body,
		FieldEditRole: "editor", Values: []FieldValue{value(protected, 0, "Forged")}}
	_, err = store.CreateTranslationDraft(ctx, translation)
	want(err, ErrForbidden)
	translation.Values = []FieldValue{value(editable, 0, "Translated")}
	translated, err := store.CreateTranslationDraft(ctx, translation)
	want(err, nil)
	if find(translated, protected).ID != uuid.Nil || *find(translated, copied).Text != "Source" ||
		find(translated, copied).ID == find(initial, copied).ID || translated.SharedEditionID != initial.SharedEditionID {
		t.Fatal("translation did not retain server-selected protected seeds")
	}
	adoption := SharedAdoptionInput{SiteID: contractSite, ContentID: translated.ContentID, EditorID: contractActor,
		EditionID: latest.SharedEditionID, ExpectedVersion: translated.Version, FieldEditRole: "editor"}
	_, err = store.AdoptSharedEdition(ctx, adoption)
	want(err, ErrForbidden)
	adoption.EditionID = initial.SharedEditionID
	unchanged, err := store.AdoptSharedEdition(ctx, adoption)
	want(err, nil)
	if unchanged.SharedEditionID != initial.SharedEditionID {
		t.Fatal("adoption of matching protected values changed the edition")
	}
	adoption.EditionID, adoption.ExpectedVersion, adoption.FieldEditRole = latest.SharedEditionID, unchanged.Version, "admin"
	adopted, err := store.AdoptSharedEdition(ctx, adoption)
	want(err, nil)
	if *find(adopted, shared).Text != bogus || adopted.SharedEditionID != latest.SharedEditionID {
		t.Fatal("admin could not adopt updated shared values")
	}

	scope := EditorialScope{SiteID: contractSite, Locale: "en"}
	uses, err := store.ReferenceUsage(ctx, ReferenceUsageQuery{Scope: scope, Kind: "media", Stage: "draft",
		TargetID: originalFile.ID, Limit: 10})
	want(err, nil)
	if len(uses) != 1 {
		t.Fatalf("expected one draft attachment use, got %d", len(uses))
	}
	status, err := store.ContentStatus(ctx, contractSite, restored.ContentID)
	want(err, nil)
	change := ReferenceChange{Kind: "media", TargetID: originalFile.ID, SourceRevision: restored.Revision,
		Ordinal: uses[0].Ordinal, ReplacementID: replacement.ID}
	_, _, err = store.PlanReferenceChange(ctx, status, scope, contractActor, false, change, "editor")
	want(err, ErrForbidden)
	in, _, err := store.PlanReferenceChange(ctx, status, scope, contractActor, false, change, "admin")
	want(err, nil)
	in.FieldEditRole = "editor"
	_, err = store.SaveDraft(ctx, in)
	want(err, ErrForbidden)
	in.FieldEditRole = "admin"
	applied, err := store.SaveDraft(ctx, in)
	want(err, nil)
	if got := find(applied, attachment).Reference; got == nil || *got != replacement.ID {
		t.Fatal("admin could not replace the protected attachment")
	}
	checkGuardedDowngrade(t, store, "000178_editorial_field_roles", "retained editorial field policies")
}
