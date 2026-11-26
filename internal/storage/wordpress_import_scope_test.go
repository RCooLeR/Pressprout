package storage

import (
	"crypto/sha256"
	"errors"
	"maps"
	"testing"

	"github.com/google/uuid"
)

func TestWordPressImportItemTypesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, foreignSite, draftType, trashType, foreignType, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, definition := range []TypeDefinition{
		{SiteID: site, TypeID: draftType, Namespace: "import", Key: "draft", Label: "Draft"},
		{SiteID: site, TypeID: trashType, Namespace: "import", Key: "trash", Label: "Trash"},
		{SiteID: foreignSite, TypeID: foreignType, Namespace: "import", Key: "foreign", Label: "Foreign"},
	} {
		if err := store.ProvisionType(ctx, definition); err != nil {
			t.Fatal(err)
		}
	}
	const source = "shared-history"
	insert := func(site, kind uuid.UUID, source string, id int64) WordPressImportResult {
		t.Helper()
		result, err := store.ImportWordPressItem(ctx, WordPressImportInput{
			SourceKey: source, ExternalID: id, Fingerprint: sha256.Sum256([]byte("fixture")),
			Draft: CreateDraftInput{SiteID: site, TypeID: kind, EditorID: actor, OwnerID: actor,
				Locale: "en", Title: "Fixture", Body: []byte(`[]`)},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	insert(site, draftType, source, 1)
	trashed := insert(site, trashType, source, 2)
	if _, err := store.Trash(ctx, PublicationChange{SiteID: site, ContentID: trashed.ContentID, ActorID: actor, ExpectedVersion: trashed.Version}); err != nil {
		t.Fatal(err)
	}
	insert(foreignSite, foreignType, source, 1)
	insert(foreignSite, foreignType, source, 3)
	insert(site, trashType, "other-source", 1)
	insert(site, trashType, "other-source", 4)
	ids := make([]int64, WordPressImportLookupBatch)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	ids[len(ids)-1] = 1
	found, err := store.WordPressImportItemTypes(ctx, site, source, ids)
	if err != nil || !maps.Equal(found, map[int64]uuid.UUID{1: draftType, 2: trashType}) {
		t.Fatalf("unexpected batch lookup: %v, %v", found, err)
	}
	if empty, err := store.WordPressImportItemTypes(ctx, site, source, nil); err != nil || len(empty) != 0 {
		t.Fatalf("empty lookup: %v, %v", empty, err)
	}
	for _, invalid := range []struct {
		site   uuid.UUID
		source string
		ids    []int64
	}{
		{uuid.Nil, source, nil},
		{site, "invalid/source", nil},
		{site, source, []int64{1, 0}},
		{site, source, []int64{-1}},
		{site, source, append(ids, 1)},
	} {
		if _, err := store.WordPressImportItemTypes(ctx, invalid.site, invalid.source, invalid.ids); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid lookup returned %v", err)
		}
	}
}
