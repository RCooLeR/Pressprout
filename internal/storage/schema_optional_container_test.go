package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestSchemaNewOptionalContainerContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	listID := uuid.New()
	heroID := uuid.New()
	heroTextID := uuid.New()
	baseDef := TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "flex", Label: "Flex",
		Fields: []FieldDefinition{
			{ID: listID, Key: "blocks", Kind: "container", Layout: "flexible", OneLayout: true, Public: true},
			{ID: heroID, ParentID: listID, Key: "hero", Layout: "hero", Kind: "container", Public: true},
			{ID: heroTextID, ParentID: heroID, Key: "heading", Kind: "text", Public: true},
		},
	}
	must(store.ProvisionType(ctx, baseDef))

	// Create an article with an old revision, a published revision, and a newer draft.
	text := func(s string) *string { return &s }
	listValID, heroValID, headValID := uuid.New(), uuid.New(), uuid.New()
	listRowID, heroRowID := uuid.New(), uuid.New()
	r1, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "en", Title: "Rev 1", Slug: "flex-page", Body: []byte("[]"),
		Values: []FieldValue{
			{ID: listValID, FieldID: listID, RowID: &listRowID, State: "container", Kind: "container", Layout: text("flexible"), Ordinal: 0},
			{ID: heroValID, ParentID: &listValID, FieldID: heroID, RowID: &heroRowID, State: "container", Kind: "container", Layout: text("hero"), Ordinal: 0},
			{ID: headValID, ParentID: &heroValID, FieldID: heroTextID, State: "scalar", Kind: "text", Text: text("Old heading")},
		},
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: r1.ContentID, ActorID: contractActor, ExpectedVersion: r1.Version},
		HostID: contractHost, Revision: r1.Revision, Path: "/flex-page", Visibility: "public",
	})
	must(err)
	r2, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: r1.ContentID, TypeID: contractType, EditorID: contractActor, ExpectedVersion: 2,
		Title: "Rev 2", Slug: "flex-page", Body: []byte("[]"), Values: r1.Values,
	})
	must(err)

	// Add a new optional "quote" block with a required "words" field to the live type.
	quoteID := uuid.New()
	wordsID := uuid.New()
	updatedDef := baseDef
	updatedDef.Fields = append(append([]FieldDefinition(nil), baseDef.Fields...),
		FieldDefinition{ID: quoteID, ParentID: listID, Key: "quote", Layout: "quote", Kind: "container", Public: true},
		FieldDefinition{ID: wordsID, ParentID: quoteID, Key: "words", Kind: "text", Required: true, Public: true},
	)
	schemaVer, err := store.UpdateTypeSchema(ctx, updatedDef, 1)
	if err != nil || schemaVer != 2 {
		t.Fatalf("UpdateTypeSchema(new optional block with required child) = %d, %v", schemaVer, err)
	}

	// Re-save the existing draft unchanged and publish it cleanly.
	r3, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: r1.ContentID, TypeID: contractType, EditorID: contractActor, ExpectedVersion: r2.Version,
		Title: "Rev 3", Slug: "flex-page", Body: []byte("[]"), Values: r2.Values,
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: r1.ContentID, ActorID: contractActor, ExpectedVersion: r3.Version},
		HostID: contractHost, Revision: r3.Revision, Path: "/flex-page", Visibility: "public",
	})
	must(err)

	// Restore the old revision (saved under schema v1).
	st, err := store.ContentStatus(ctx, contractSite, r1.ContentID)
	must(err)
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{
		Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()}, ContentID: r1.ContentID, EditorID: contractActor, ExpectedVersion: st.Version, Revision: r1.Revision,
	})
	must(err)

	// Adding the new quote block WITHOUT its required "words" field is refused.
	list2ValID, list2RowID := uuid.New(), uuid.New()
	quoteValID, quoteRowID := uuid.New(), uuid.New()
	missingReqValues := append(append([]FieldValue(nil), restored.Values...),
		FieldValue{ID: list2ValID, FieldID: listID, RowID: &list2RowID, State: "container", Kind: "container", Layout: text("flexible"), Ordinal: 1},
		FieldValue{ID: quoteValID, ParentID: &list2ValID, FieldID: quoteID, RowID: &quoteRowID, State: "container", Kind: "container", Layout: text("quote"), Ordinal: 0},
	)
	if _, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: r1.ContentID, TypeID: contractType, EditorID: contractActor, ExpectedVersion: restored.Version,
		Title: "Missing required quote words", Slug: "flex-page", Body: []byte("[]"), Values: missingReqValues,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new quote block without required field returned %v, want ErrInvalid", err)
	}

	// Adding the new quote block WITH its required "words" field succeeds.
	wordsValID := uuid.New()
	validValues := append(missingReqValues,
		FieldValue{ID: wordsValID, ParentID: &quoteValID, FieldID: wordsID, State: "scalar", Kind: "text", Text: text("To grow")},
	)
	if _, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: r1.ContentID, TypeID: contractType, EditorID: contractActor, ExpectedVersion: restored.Version,
		Title: "With required quote words", Slug: "flex-page", Body: []byte("[]"), Values: validValues,
	}); err != nil {
		t.Fatalf("new quote block with required field failed: %v", err)
	}
}
