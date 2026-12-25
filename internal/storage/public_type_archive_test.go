package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestPublicArchiveChoiceContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	choices, err := NewFieldChoices([]FieldChoice{{Value: "cat", Label: "Cat"}, {Value: "dog", Label: "Dog"}, {Value: "rabbit", Label: "Rabbit"}})
	check(err)
	statuses, err := NewFieldChoices([]FieldChoice{{Value: "open", Label: "Open"}, {Value: "closed", Label: "Closed"}})
	check(err)
	species := FieldDefinition{ID: uuid.New(), Key: "species", Kind: "text", Filterable: true, Public: true, Choices: choices}
	status := FieldDefinition{ID: uuid.New(), Key: "status", Kind: "text", Filterable: true, Public: true, Choices: statuses}
	editor := FieldDefinition{ID: uuid.New(), Key: "editor", Kind: "text", Filterable: true, Choices: choices}
	definition := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "pet", Label: "Pets",
		Fields: []FieldDefinition{species, status, editor}}
	check(store.ProvisionType(ctx, definition))
	q := ArchiveQuery{SiteID: contractSite, HostID: contractHost, Locale: "en"}
	read := func(q ArchiveQuery, wantLabel string, wantErr error) []PublishedItem {
		t.Helper()
		label, rows, err := store.ListPublishedType(ctx, q, "contract", "pet")
		if label != wantLabel || !errors.Is(err, wantErr) {
			t.Fatalf("archive %+v returned %q, %v, want %q, %v", q, label, err, wantLabel, wantErr)
		}
		return rows
	}
	read(q, "", ErrNotFound)
	empty := q
	empty.ArchiveSlug = "pets"
	read(empty, "", ErrNotFound)
	_, err = store.SaveTypeSettings(ctx, contractSite, contractType, 0, TypeSettings{ArchiveSlug: "pets"})
	check(err)
	empty.ChoiceFilters = map[string]string{"species": "cat"}
	if rows := read(empty, "Pets", nil); len(rows) != 0 {
		t.Fatalf("configured empty archive returned %+v", rows)
	}
	menu, err := store.ReadPublishedTypeCollection(ctx, empty, "contract", "pet")
	check(err)
	if menu.Policy != 1 || len(menu.Items) != 0 || len(menu.Choices) != 2 || menu.Choices[0].Key != "species" || len(menu.Choices[0].Options) != 3 || menu.Choices[1].Key != "status" {
		t.Fatalf("empty public archive choices leaked or disappeared: %+v", menu)
	}
	empty.ChoiceFilters = map[string]string{"editor": "cat"}
	read(empty, "", ErrInvalid)

	cover := registerEditorialTestMedia(t, ctx, store, contractSite, uuid.Nil, "archive choice fixture", "image/jpeg").ID
	check(store.SetMediaEditorial(ctx, contractSite, cover, true))
	check(store.SetFeaturedRendition(ctx, contractSite, cover, &FeaturedRendition{
		Checksum: strings.Repeat("a", 64), Size: 32, Width: 64, Height: 48, MediaType: "image/jpeg",
	}))
	scope := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}
	values := func(animal, state string) []FieldValue {
		return []FieldValue{
			{ID: uuid.New(), FieldID: species.ID, State: "scalar", Kind: "text", Text: &animal},
			{ID: uuid.New(), FieldID: status.ID, Ordinal: 1, State: "scalar", Kind: "text", Text: &state},
			{ID: uuid.New(), FieldID: editor.ID, Ordinal: 2, State: "scalar", Kind: "text", Text: new("rabbit")},
		}
	}
	publish := func(slug, animal, state, visibility string, featured *uuid.UUID) Snapshot {
		t.Helper()
		snapshot, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
			OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: slug, Slug: slug,
			Body: []byte("[]"), Values: values(animal, state), FeaturedImageVersionID: featured, ReferenceScope: &scope})
		check(err)
		publishSEOFixture(t, ctx, store, snapshot.ContentID, contractHost, snapshot.Version, snapshot.Revision, "/en/"+slug, visibility)
		return snapshot
	}
	cat := publish("open-cat", "cat", "open", "public", &cover)
	related := q
	related.RelatedTo, related.Limit = cat.ContentID, content.MaxArchivePageSize+1
	if rows := read(related, "Pets", nil); len(rows) != 0 {
		t.Fatal("sole source should leave an available, empty related collection")
	}
	publish("closed-cat", "cat", "closed", "public", nil)
	publish("open-dog", "dog", "open", "public", nil)
	publish("private-rabbit", "rabbit", "open", "private", nil)
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: cat.ContentID, TypeID: cat.TypeID,
		EditorID: contractActor, ExpectedVersion: cat.Version + 1, Title: cat.Title, Slug: cat.Slug,
		Body: []byte("[]"), Values: values("rabbit", "closed"), ReferenceScope: &scope})
	check(err)

	q.ChoiceFilters = map[string]string{"species": "cat", "status": "open"}
	// A related-card collection reads public items independently of whether
	// the operator offers a standalone archive page for their content type.
	_, err = store.SaveTypeSettings(ctx, contractSite, contractType, 1, TypeSettings{ArchiveDisabled: true})
	check(err)
	attached := q
	attached.AttachedPage = true
	read(attached, "", ErrNotFound)
	projection, err := store.ReadPublishedTypeCollection(ctx, q, "contract", "pet")
	check(err)
	if len(projection.Items) != 1 || projection.Items[0].ContentID != cat.ContentID || projection.Items[0].Fields["editor"] != nil || len(projection.Choices) != 2 {
		t.Fatalf("public projection drift: %+v", projection)
	}
	rows := read(q, "Pets", nil)
	if len(rows) != 1 || rows[0].ContentID != cat.ContentID {
		t.Fatalf("conjunction matched the wrong public rows: %+v", rows)
	}
	item := rows[0]
	if item.Fields["species"].Value != "cat" || item.Fields["status"].Value != "open" || item.Fields["editor"] != nil ||
		item.FeaturedImageURL != content.FeaturedImagePath(cat.ContentID, cover, content.JPEGRendition) || item.FeaturedImageWidth != 64 || item.FeaturedImageHeight != 48 {
		t.Fatalf("unexpected archive card for the selected revision: %+v", item.PublishedCard)
	}
	q.ChoiceFilters = map[string]string{"species": "rabbit"}
	if rows := read(q, "Pets", nil); len(rows) != 0 {
		t.Fatalf("filter matched draft or private entries: %+v", rows)
	}
	q.ChoiceFilters = map[string]string{"species": "CAT"}
	read(q, "", ErrInvalid)
	q.ChoiceFilters = map[string]string{"editor": "rabbit"}
	read(q, "", ErrInvalid)

	definition.Fields[1].Public = false
	definition.Fields[2].Public = true
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	check(err)
	if rows := read(q, "Pets", nil); len(rows) != 0 {
		t.Fatalf("newly public filter matched values captured under a private schema: %+v", rows)
	}
	q.ChoiceFilters = map[string]string{"status": "open"}
	read(q, "", ErrInvalid)
	q.ChoiceFilters = map[string]string{"species": "cat"}
	projection, err = store.ReadPublishedTypeCollection(ctx, q, "contract", "pet")
	check(err)
	if projection.Policy != 2 || len(projection.Choices) != 2 || projection.Choices[0].Key != "species" || projection.Choices[1].Key != "editor" {
		t.Fatalf("choice declaration did not follow current public schema: %+v", projection)
	}
	check(store.SetFeaturedRendition(ctx, contractSite, cover, nil))
	for _, row := range read(q, "Pets", nil) {
		if row.Fields["status"] != nil || row.Fields["editor"] != nil || row.FeaturedImageURL != "" {
			t.Fatalf("revoked card data remained public: %+v", row.PublishedCard)
		}
	}
}
