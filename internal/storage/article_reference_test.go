package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestChangedDraftReferenceTargets(t *testing.T) {
	outer, row, leaf, other := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	field, target := uuid.New(), uuid.New()
	values := []FieldValue{
		{ID: outer, RowID: &outer},
		{ID: row, RowID: &row, ParentID: &outer},
		{ID: leaf, FieldID: field, ParentID: &row, Reference: &target},
	}
	pickers := map[uuid.UUID]string{field: "article"}
	after := slices.Clone(values)
	after[0].Ordinal = 2
	if changed, _ := changedDraftReferenceTargets(pickers, values, after); len(changed) != 0 {
		t.Fatal("reordering an existing occurrence produced a new target")
	}
	after[0].RowID = &other
	if changed, _ := changedDraftReferenceTargets(pickers, values, after); !changed[target] {
		t.Fatal("moving the containing row preserved authorization for a new occurrence")
	}
	if changed, media := changedDraftReferenceTargets(nil, nil, after); len(changed)+len(media) != 0 {
		t.Fatal("generic references entered article target validation")
	}
	file := uuid.New()
	both := append(after, FieldValue{ID: uuid.New(), FieldID: file, Reference: &target})
	articles, media := changedDraftReferenceTargets(map[uuid.UUID]string{field: "image", file: "file"}, nil, both)
	if len(articles) != 0 || len(media) != 1 || !media[target] {
		t.Fatal("a target used by both media editors did not retain its image requirement")
	}
}

func TestArticleReferenceDraftContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	rows, picker, generic, copied := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "links", Label: "Links", Fields: []FieldDefinition{
		{ID: rows, Key: "rows", Kind: "container", Layout: "repeater"},
		{ID: picker, ParentID: rows, Key: "article", Kind: "reference", ReferenceEditor: "article"},
		{ID: generic, Key: "generic", Kind: "reference"},
		{ID: copied, Key: "copied", Kind: "reference", ReferenceEditor: "article", TranslationPolicy: TranslationCopyOnce},
	}}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	foreign := TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "contract", Key: "foreign", Label: "Foreign"}
	if err := store.ProvisionType(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	draft := func(site, typ, id uuid.UUID, locale string, values []FieldValue, scope *EditorialScope) CreateDraftInput {
		return CreateDraftInput{SiteID: site, TypeID: typ, ContentID: id, OwnerID: contractActor, EditorID: contractActor,
			Locale: locale, Title: "Links", Slug: "links", Body: []byte("[]"), Values: values, ReferenceScope: scope}
	}
	create := func(in CreateDraftInput) Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	ref := func(field, target uuid.UUID, ordinal int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, Ordinal: ordinal, State: "scalar", Kind: "reference", Reference: &target}
	}
	nested := func(target uuid.UUID) []FieldValue {
		row, rowID := uuid.New(), uuid.New()
		layout := "repeater"
		leaf := ref(picker, target, 0)
		leaf.ParentID = &row
		return []FieldValue{{ID: row, FieldID: rows, RowID: &rowID, State: "container", Kind: "container", Layout: &layout}, leaf}
	}
	en := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}
	local := create(draft(contractSite, contractType, uuid.New(), "en", nil, nil))
	uk := create(draft(contractSite, contractType, uuid.New(), "uk", nil, nil))
	other := create(draft(foreign.SiteID, foreign.TypeID, uuid.New(), "en", nil, nil))
	missing := uuid.New()
	for _, target := range []uuid.UUID{uk.ContentID, other.ContentID, missing} {
		if _, err := store.CreateDraft(ctx, draft(contractSite, contractType, uuid.New(), "en", nested(target), &en)); !errors.Is(err, ErrArticleReferenceUnavailable) {
			t.Fatalf("unavailable article reference accepted on create: %v", err)
		}
	}
	if _, err := store.CreateDraft(ctx, draft(contractSite, contractType, uuid.New(), "en", nested(other.ContentID), nil)); !errors.Is(err, ErrArticleReferenceUnavailable) {
		t.Fatalf("operator path allowed a cross-site article reference: %v", err)
	}
	self := uuid.New()
	create(draft(contractSite, contractType, self, "en", nested(self), &en))
	initial := append(nested(local.ContentID), ref(generic, other.ContentID, 1), ref(copied, uk.ContentID, 2))
	source := create(draft(contractSite, contractType, uuid.New(), "en", initial, nil))
	save := func(from Snapshot, values []FieldValue, scope *EditorialScope) SaveDraftInput {
		return SaveDraftInput{ContentID: from.ContentID, TypeID: from.TypeID, EditorID: contractActor,
			ExpectedVersion: from.Version, Title: from.Title, Slug: from.Slug, Body: from.Body, Values: values, ReferenceScope: scope}
	}
	item := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en"), ContentID: source.ContentID}
	if _, err := store.SaveDraft(ctx, save(source, nested(local.ContentID), &item)); !errors.Is(err, ErrArticleReferenceUnavailable) {
		t.Fatalf("object-scoped editor added a different object's reference: %v", err)
	}
	if _, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: local.ContentID, ActorID: contractActor,
		ExpectedVersion: local.Version}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveDraft(ctx, save(source, nested(local.ContentID), &en)); !errors.Is(err, ErrArticleReferenceUnavailable) {
		t.Fatalf("re-created occurrence accepted a trashed target: %v", err)
	}
	status, err := store.ContentStatus(ctx, contractSite, source.ContentID)
	if err != nil || status.Version != source.Version || status.DraftRevision != source.Revision {
		t.Fatalf("rejected writes changed the draft pointer: %v", err)
	}
	keep, err := store.SaveDraft(ctx, save(source, source.Values, &item))
	if err != nil || len(keep.Values) != len(source.Values) {
		t.Fatalf("could not retain existing inaccessible references: %v", err)
	}
	change := slices.Clone(keep.Values)
	for i := range change {
		if change[i].FieldID == picker {
			change[i].Reference = &uk.ContentID
		}
	}
	if _, err = store.SaveDraft(ctx, save(keep, change, &en)); !errors.Is(err, ErrArticleReferenceUnavailable) {
		t.Fatalf("locale-scoped replacement accepted an unavailable target: %v", err)
	}
	updated, err := store.SaveDraft(ctx, save(keep, nested(source.ContentID), &item))
	if err != nil {
		t.Fatalf("object-scoped self reference failed: %v", err)
	}
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: item, ContentID: source.ContentID,
		EditorID: contractActor, Revision: source.Revision, ExpectedVersion: updated.Version})
	if err != nil {
		t.Fatalf("immutable revision restore rejected historical references: %v", err)
	}
	translation := TranslationDraftInput{SiteID: contractSite, SourceContentID: source.ContentID, SourceRevision: restored.Revision,
		ExpectedSourceVersion: restored.Version, OwnerID: contractActor, EditorID: contractActor, Locale: "fr",
		Title: "Translation", Slug: "translation", Body: []byte("[]"), Values: nested(uk.ContentID), ReferenceScope: &en}
	if _, err := store.CreateTranslationDraft(ctx, translation); !errors.Is(err, ErrArticleReferenceUnavailable) {
		t.Fatalf("translation admitted a new out-of-scope reference: %v", err)
	}
	translation.Values = nested(source.ContentID)
	translated, err := store.CreateTranslationDraft(ctx, translation)
	if err != nil || !slices.ContainsFunc(translated.Values, func(v FieldValue) bool {
		return v.FieldID == copied && v.Reference != nil && *v.Reference == uk.ContentID
	}) {
		t.Fatalf("server-side translation seed lost its existing reference: %v", err)
	}
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	t.Run("shared target blocks trash and allows another save", func(t *testing.T) {
		first := create(draft(contractSite, contractType, uuid.New(), "en", nil, nil))
		next := create(draft(contractSite, contractType, uuid.New(), "en", nil, nil))
		target := create(draft(contractSite, contractType, uuid.New(), "en", nil, nil))
		tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		err = store.prepareDraftReferences(ctx, tx, draftReferenceWrite{source: first.ContentID,
			content: first.ContentID, typeID: first.TypeID, expectedVersion: first.Version, scope: &en, values: nested(target.ContentID)})
		if err != nil {
			t.Fatalf("first validation failed: %v", err)
		}
		saveCtx, cancelSave := context.WithTimeout(ctx, 5*time.Second)
		_, err = second.SaveDraft(saveCtx, save(next, nested(target.ContentID), &en))
		cancelSave()
		if err != nil {
			t.Fatalf("independent source could not save while first validation held the shared target: %v", err)
		}
		change := PublicationChange{SiteID: contractSite, ContentID: target.ContentID, ActorID: contractActor, ExpectedVersion: target.Version}
		trashCtx, cancelTrash := context.WithTimeout(ctx, time.Second)
		_, err = second.Trash(trashCtx, change)
		cancelTrash()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("trash did not wait for the open validation: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if trashed, err := second.Trash(ctx, change); err != nil || !trashed.Trashed {
			t.Fatalf("trash failed after the validation released the target: %v", err)
		}
	})
	left := create(draft(contractSite, contractType, uuid.New(), "en", nil, nil))
	right := create(draft(contractSite, contractType, uuid.New(), "en", nil, nil))
	start, result := make(chan struct{}), make(chan error, 2)
	for i, writer := range []*Store{store, second} {
		from, to := left, right
		if i == 1 {
			from, to = right, left
		}
		in := save(from, nested(to.ContentID), &en)
		go func() {
			<-start
			_, err := writer.SaveDraft(ctx, in)
			result <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-result; err != nil {
			t.Fatalf("concurrent mutual reference save failed: %v", err)
		}
	}
	// The save must use the version of the schema whose article targets it
	// checked, even when activation changes an existing generic reference.
	def.Fields[2].ReferenceEditor = "article"
	candidate := create(draft(contractSite, contractType, uuid.New(), "en", nil, nil))
	input := save(candidate, []FieldValue{ref(generic, missing, 0)}, &en)
	activation := make(chan error, 1)
	start = make(chan struct{})
	go func() {
		<-start
		_, err := second.UpdateTypeSchema(ctx, def, 1)
		activation <- err
	}()
	close(start)
	concurrent, saveErr := store.SaveDraft(ctx, input)
	if err := <-activation; err != nil {
		t.Fatalf("concurrent schema activation failed: %v", err)
	}
	switch {
	case saveErr == nil && concurrent.SchemaVersion == 1:
		candidate = concurrent
	case errors.Is(saveErr, ErrArticleReferenceUnavailable):
	default:
		t.Fatalf("save combined the new schema with old reference rules: version=%d error=%v", concurrent.SchemaVersion, saveErr)
	}
	if _, err := store.SaveDraft(ctx, save(candidate, []FieldValue{ref(generic, missing, 0)}, &en)); !errors.Is(err, ErrArticleReferenceUnavailable) {
		t.Fatalf("active article picker accepted a missing target: %v", err)
	}
}
