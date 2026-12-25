package storage

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestTranslationPolicyDefinitions(t *testing.T) {
	parent, child := uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: parent, Key: "rows", Kind: "container", Layout: "rows", TranslationPolicy: TranslationShared},
		{ID: child, ParentID: parent, Key: "label", Kind: "text"},
	}
	if err := validateFields(fields); err != nil || translationPolicies(fields)[child] != TranslationShared {
		t.Fatalf("nested field did not inherit its root policy: %v", err)
	}
	fields[1].TranslationPolicy = TranslationCopyOnce
	if err := validateFields(fields); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mixed policies split a parent-linked row: %v", err)
	}
	fields[1].TranslationPolicy, fields[0].TranslationPolicy, fields[0].Required = "", TranslationExcluded, true
	if err := validateFields(fields); !errors.Is(err, ErrInvalid) {
		t.Fatalf("required source-only field prevented valid translation: %v", err)
	}
}

func TestSharedEditionHiddenMinimum(t *testing.T) {
	toggle, rows, label := uuid.New(), uuid.New(), uuid.New()
	show, err := NewFieldConditions([][]FieldPredicate{{{Controller: toggle, Operator: FieldEqual, Value: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	fields := []FieldDefinition{
		{ID: toggle, Key: "enabled", Kind: "boolean"},
		{ID: rows, Key: "rows", Kind: "container", Layout: "row", TranslationPolicy: TranslationShared, Conditions: show, MinRows: 1, MaxRows: 1},
		{ID: label, ParentID: rows, Key: "label", Kind: "text", Required: true},
	}
	control := FieldValue{ID: uuid.New(), FieldID: toggle, Kind: "boolean", State: "scalar", Boolean: new(false)}
	row := FieldValue{ID: uuid.New(), FieldID: rows, Kind: "container", State: "container", RowID: new(uuid.New()), Layout: new("row"), Ordinal: 1}
	shared := sharedDefinitions(fields, translationPolicies(fields))
	for _, values := range [][]FieldValue{nil, {row}} {
		if _, err := validateValues(fields, append([]FieldValue{control}, values...)); err != nil {
			t.Fatal(err)
		}
		if _, err := encodeFieldValues(shared, values); err != nil {
			t.Fatalf("isolated edition reintroduced a hidden requirement: %v", err)
		}
		visible := control
		visible.Boolean = new(true)
		if _, err := validateValues(fields, append([]FieldValue{visible}, values...)); !errors.Is(err, ErrInvalid) {
			t.Fatal("visible requirement was lost")
		}
	}
	other := row
	other.ID, other.RowID, other.Ordinal = uuid.New(), new(uuid.New()), 2
	if _, err := encodeFieldValues(shared, []FieldValue{row, other}); !errors.Is(err, ErrInvalid) {
		t.Fatal("detached edition lost its maximum row count")
	}
}

func TestTranslationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	local, copied, excluded, shared := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: local, Key: "local", Kind: "text"},
		{ID: copied, Key: "copied", Kind: "text", TranslationPolicy: TranslationCopyOnce},
		{ID: excluded, Key: "source_only", Kind: "text", TranslationPolicy: TranslationExcluded},
		{ID: shared, Key: "shared", Kind: "integer", TranslationPolicy: TranslationShared, Public: true},
	}
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "translation", Label: "Translation", Fields: fields}); err != nil {
		t.Fatal(err)
	}
	text := func(id uuid.UUID, ord int64, label string) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: id, Ordinal: ord, Kind: "text", State: "scalar", Text: &label}
	}
	number := func(id uuid.UUID, ord, value int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: id, Ordinal: ord, Kind: "integer", State: "scalar", Integer: &value}
	}
	body := json.RawMessage(`[]`)
	old, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: contractContent,
		OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Source", Slug: "source", LayoutKey: "feature", Body: body,
		Values: []FieldValue{text(local, 0, "English"), text(copied, 1, "Seed"), text(excluded, 2, "Source only"), number(shared, 3, 10)}})
	if err != nil || old.SharedEditionID == uuid.Nil {
		t.Fatalf("source revision did not pin a shared edition: %v", err)
	}
	save := func(draft Snapshot, values []FieldValue, layout *string) Snapshot {
		t.Helper()
		next, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: contractType, EditorID: contractActor,
			ExpectedVersion: draft.Version, Title: draft.Title, Slug: draft.Slug, LayoutKey: layout, Body: draft.Body, Values: values})
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	latestValues := slices.Clone(old.Values)
	latestValues[1] = text(copied, 1, "Later seed")
	nextShared := int64(20)
	latestValues[3].Integer = &nextShared
	newLayout := "editorial"
	latest := save(old, latestValues, &newLayout)
	if latest.SharedEditionID == old.SharedEditionID {
		t.Fatal("an edited shared value reused the previous edition")
	}
	stable := save(latest, latest.Values, nil)
	if stable.SharedEditionID != latest.SharedEditionID || stable.LayoutKey != newLayout {
		t.Fatal("a normal save changed the pinned edition or omitted layout")
	}
	request := TranslationDraftInput{SiteID: contractSite, SourceContentID: old.ContentID, SourceRevision: old.Revision,
		ExpectedSourceVersion: old.Version, OwnerID: contractActor, EditorID: contractActor,
		Locale: "uk", Title: "Переклад", Slug: "translation", Body: body, Values: []FieldValue{text(local, 0, "Українська")}}
	if _, err = store.CreateTranslationDraft(ctx, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("translation accepted stale source version: %v", err)
	}
	request.ExpectedSourceVersion = stable.Version
	translated, err := store.CreateTranslationDraft(ctx, request)
	if err != nil || translated.ContentID == old.ContentID || translated.TranslationGroupID != old.TranslationGroupID ||
		translated.SharedEditionID != old.SharedEditionID || translated.LayoutKey != old.LayoutKey {
		t.Fatalf("translation did not use the selected source revision: %v", err)
	}
	assertTranslations := func(draft Snapshot, sharedNumber int64) {
		t.Helper()
		values := make(map[uuid.UUID]FieldValue)
		for _, value := range draft.Values {
			values[value.FieldID] = value
		}
		if len(values) != 3 || values[excluded].ID != uuid.Nil || *values[local].Text != "Українська" ||
			*values[copied].Text != "Seed" || values[copied].ID == old.Values[1].ID || *values[shared].Integer != sharedNumber {
			t.Fatal("translated, copied-once, source-only and shared values were not kept distinct")
		}
	}
	assertTranslations(translated, 10)
	if _, err = store.CreateTranslationDraft(ctx, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate locale was created in the group: %v", err)
	}
	bad := append(slices.Clone(translated.Values), text(excluded, 12, "Leak"))
	if _, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: translated.ContentID, TypeID: contractType, EditorID: contractActor,
		ExpectedVersion: translated.Version, Title: translated.Title, Slug: translated.Slug, Body: translated.Body, Values: bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("later translated draft wrote a source-only field: %v", err)
	}
	editions, err := store.SharedEditions(ctx, contractSite, translated.ContentID)
	if err != nil || len(editions) != 2 || editions[0].ID != latest.SharedEditionID || editions[1].ID != old.SharedEditionID {
		t.Fatalf("edition listing did not isolate group lineage: %+v, %v", editions, err)
	}
	publication := PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: translated.ContentID,
		ActorID: contractActor, ExpectedVersion: translated.Version}, HostID: contractHost, Revision: translated.Revision,
		Path: "/uk/translation", Visibility: "public"}
	if _, err = store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	adoption := SharedAdoptionInput{SiteID: contractSite, ContentID: translated.ContentID, EditorID: contractActor,
		EditionID: latest.SharedEditionID, ExpectedVersion: translated.Version}
	if _, err = store.AdoptSharedEdition(ctx, adoption); !errors.Is(err, ErrConflict) {
		t.Fatalf("adoption ignored target concurrency version: %v", err)
	}
	adoption.ExpectedVersion++
	crossGroup := adoption
	crossGroup.EditionID = uuid.New()
	if _, err = store.AdoptSharedEdition(ctx, crossGroup); !errors.Is(err, ErrNotFound) {
		t.Fatalf("adoption accepted an edition outside the group: %v", err)
	}
	adopted, err := store.AdoptSharedEdition(ctx, adoption)
	if err != nil || adopted.SharedEditionID != latest.SharedEditionID || adopted.Revision != 2 || adopted.LayoutKey != old.LayoutKey {
		t.Fatalf("adoption did not append a pinned draft: %v", err)
	}
	assertTranslations(adopted, 20)
	page, err := store.LookupPublicPage(ctx, contractSite, contractHost, publication.Path)
	if err != nil || page.Revision != translated.Revision || page.LayoutKey != old.LayoutKey ||
		page.Fields["shared"] == nil || page.Fields["shared"].Value != int64(10) {
		t.Fatalf("draft adoption changed the already published locale: %v", err)
	}
	publication.ExpectedVersion, publication.Revision = adopted.Version, adopted.Revision
	if _, err = store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	page, err = store.LookupPublicPage(ctx, contractSite, contractHost, publication.Path)
	if err != nil || page.Fields["shared"] == nil || page.Fields["shared"].Value != int64(20) {
		t.Fatalf("publishing adopted draft did not select the new edition: %v", err)
	}
	history, err := store.GetRevision(ctx, translated.ContentID, contractType, translated.Revision)
	if err != nil || history.SharedEditionID != old.SharedEditionID {
		t.Fatalf("later adoption altered historical revision: %v", err)
	}
	assertTranslations(history, 10)
	invalid := "../malformed"
	if _, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: old.ContentID, TypeID: contractType, EditorID: contractActor,
		ExpectedVersion: stable.Version, Title: stable.Title, Slug: stable.Slug, LayoutKey: &invalid,
		Body: stable.Body, Values: stable.Values}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("draft accepted an invalid layout key: %v", err)
	}
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()},
		ContentID: old.ContentID, EditorID: contractActor, Revision: old.Revision, ExpectedVersion: stable.Version})
	if err != nil || restored.LayoutKey != old.LayoutKey || restored.Revision != stable.Revision+1 {
		t.Fatalf("restore did not copy the retained layout: %+v, %v", restored, err)
	}
	trashed, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: old.ContentID, ActorID: contractActor, ExpectedVersion: restored.Version})
	if err != nil {
		t.Fatal(err)
	}
	scope := EditorialScope{SiteID: contractSite, Reach: EverythingReach()}
	if _, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: old.ContentID, TypeID: contractType, EditorID: contractActor,
		ExpectedVersion: trashed.Version, Title: restored.Title, Slug: restored.Slug, Body: restored.Body,
		Values: restored.Values}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("trashed item could append a draft revision: %v", err)
	}
	if _, err := store.CreateTranslationDraft(ctx, TranslationDraftInput{SiteID: contractSite, SourceContentID: old.ContentID,
		OwnerID: contractActor, EditorID: contractActor, Locale: "de", ExpectedSourceVersion: trashed.Version, SourceRevision: old.Revision,
		Title: "Blocked translation", Body: body}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("trashed source created a translation draft: %v", err)
	}
	if _, err := store.AdoptSharedEdition(ctx, SharedAdoptionInput{SiteID: contractSite, ContentID: old.ContentID,
		EditionID: old.SharedEditionID, EditorID: contractActor, ExpectedVersion: trashed.Version}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("trashed item could adopt a shared edition: %v", err)
	}
	if _, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: scope, ContentID: old.ContentID,
		EditorID: contractActor, Revision: old.Revision, ExpectedVersion: trashed.Version}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("trashed item could restore a revision: %v", err)
	}
	if _, err := store.EditorialRevision(ctx, scope, old.ContentID, old.Revision); !errors.Is(err, ErrNotFound) {
		t.Fatalf("scoped history exposed a trashed item: %v", err)
	}
	if _, err := store.GetRevision(ctx, old.ContentID, contractType, old.Revision); err != nil {
		t.Fatalf("operator history lost the retained revision: %v", err)
	}
}
