package storage

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

func TestFlexibleLayoutProjectionContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	group := FieldDefinition{ID: uuid.New(), Key: "group", Kind: "container", Layout: "group", Public: true}
	flex := FieldDefinition{ID: uuid.New(), ParentID: group.ID, Key: "sections", Kind: "container", Layout: "flexible", OneLayout: true, Public: true}
	card := FieldDefinition{ID: uuid.New(), ParentID: flex.ID, Key: "card", Label: "Card", Kind: "container", Layout: "layout", Public: true}
	private := FieldDefinition{ID: uuid.New(), ParentID: flex.ID, Key: "private", Kind: "container", Layout: "layout"}
	textField := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "copy", Kind: "text", Public: true}
	secret := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "secret", Kind: "text"}
	gallery := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "gallery", Kind: "reference", ReferenceList: true, ReferenceEditor: "image", Public: true}
	staffGallery := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "staff_gallery", Kind: "reference",
		ReferenceList: true, ReferenceEditor: "image", Public: true, EditRoles: `["editor"]`, HideWhenRestricted: true}
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "flex", Label: "Flexible",
		Fields: []FieldDefinition{group, flex, card, private, textField, secret, gallery, staffGallery}}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	row := func(def FieldDefinition, parent *uuid.UUID, ordinal int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: def.ID, ParentID: parent, RowID: new(uuid.New()), Ordinal: ordinal, State: "container", Kind: "container", Layout: &def.Layout}
	}
	fieldText := func(def FieldDefinition, parent uuid.UUID, value string, ordinal int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: def.ID, ParentID: &parent, Ordinal: ordinal, State: "scalar", Kind: "text", Text: &value}
	}
	rendition := FeaturedRendition{Checksum: strings.Repeat("d", 64), Size: 128, Width: 16, Height: 8}
	approvedImage := func(name string) uuid.UUID {
		t.Helper()
		version := registerEditorialTestMedia(t, ctx, store, contractSite, uuid.Nil, name, "image/png")
		if err := store.SetInlineRendition(ctx, contractSite, version.ID, &rendition); err != nil {
			t.Fatal(err)
		}
		return version.ID
	}
	image := func(parent uuid.UUID, name string, ordinal int64) FieldValue {
		t.Helper()
		version := approvedImage(name)
		return FieldValue{ID: uuid.New(), FieldID: gallery.ID, ParentID: &parent, Ordinal: ordinal, State: "scalar", Kind: "reference", Reference: &version}
	}
	outer := row(group, nil, 0)
	first, second, hidden := row(flex, &outer.ID, 0), row(flex, &outer.ID, 1), row(flex, &outer.ID, 2)
	firstCard, secondCard, hiddenLayout := row(card, &first.ID, 0), row(card, &second.ID, 0), row(private, &hidden.ID, 0)
	firstImage, secondImage := image(firstCard.ID, "first.png", 2), image(secondCard.ID, "second.png", 1)
	restrictedImage := image(firstCard.ID, "staff.png", 3)
	restrictedImage.FieldID = staffGallery.ID
	sharedImage := FieldValue{ID: uuid.New(), FieldID: staffGallery.ID, ParentID: &secondCard.ID,
		Ordinal: 2, State: "scalar", Kind: "reference", Reference: firstImage.Reference}
	cover := approvedImage("cover.png")
	if err := store.SetFeaturedRendition(ctx, contractSite, cover, &rendition); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
		OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Article title", Slug: "flex",
		Body: inlineImageBody(cover), FeaturedImageVersionID: &cover, CanSelectPrivateMedia: true,
		Values: []FieldValue{outer, first, second, hidden, firstCard, secondCard, hiddenLayout,
			fieldText(textField, firstCard.ID, "Selected", 0), fieldText(secret, firstCard.ID, "Private", 1), firstImage, restrictedImage,
			fieldText(textField, secondCard.ID, "Sibling", 0), secondImage, sharedImage}})
	if err != nil {
		t.Fatal(err)
	}
	item := PublishedItem{ContentID: draft.ContentID, TypeID: draft.TypeID, Revision: draft.Revision, SiteID: contractSite, HostID: contractHost, Locale: "en"}
	now := time.Now().UTC().Truncate(time.Microsecond)
	user, err := store.CreateSiteUser(ctx, contractSite, "flex-reviewer", "flex-fixture", UserGrant{
		Role: "translator", Locale: item.Locale, ObjectID: item.ContentID,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	session := [32]byte{1}
	if err := store.CreateUserSession(ctx, contractSite, user, 1, session, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	grant := PreviewGrant{ID: uuid.New(), SiteID: contractSite, ContentID: item.ContentID, SessionDigest: session, TokenDigest: [32]byte{2},
		Revision: item.Revision, ExpiresAt: now.Add(time.Minute), FlexibleRowID: first.RowID}
	if err := store.CreatePreview(ctx, grant, now); err != nil {
		t.Fatal(err)
	}
	checkFlexiblePreviewDowngrade(t, store)
	full := grant
	full.ID, full.TokenDigest, full.FlexibleRowID = uuid.New(), [32]byte{3}, nil
	if err := store.CreatePreview(ctx, full, now); err != nil {
		t.Fatal(err)
	}
	sibling := grant
	sibling.ID, sibling.TokenDigest, sibling.FlexibleRowID = uuid.New(), [32]byte{4}, second.RowID
	if err := store.CreatePreview(ctx, sibling, now); err != nil {
		t.Fatal(err)
	}
	page, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now)
	if err != nil || page.FlexibleRow == nil || page.Title != "" || len(page.Body) != 0 ||
		len(page.Fields) != 0 || page.FeaturedImage != nil || len(page.InlineImages) != 0 {
		t.Fatalf("row grant page leaked article data: %+v, %v", page, err)
	}
	asset, err := store.PreviewGalleryRendition(ctx, contractSite, grant.TokenDigest, *firstImage.Reference, now)
	if err != nil || asset.Rendition != rendition {
		t.Fatalf("selected gallery rendition = %+v, %v", asset, err)
	}
	if _, err := store.PreviewGalleryRendition(ctx, contractSite, grant.TokenDigest, *secondImage.Reference, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sibling gallery rendition = %v", err)
	}
	for _, token := range [][32]byte{grant.TokenDigest, full.TokenDigest} {
		if _, err := store.PreviewGalleryRendition(ctx, contractSite, token, *restrictedImage.Reference, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("role-restricted gallery rendition = %v", err)
		}
		if _, err := store.PreviewGalleryRendition(ctx, contractSite, token, *firstImage.Reference, now); err != nil {
			t.Fatalf("shared rendition in a visible gallery = %v", err)
		}
	}
	if _, err := store.PreviewGalleryRendition(ctx, contractSite, sibling.TokenDigest, *firstImage.Reference, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("version only in a hidden gallery within the selected row = %v", err)
	}
	if _, err := store.PreviewFeaturedRendition(ctx, contractSite, grant.TokenDigest, cover, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("row grant cover rendition = %v", err)
	}
	if _, err := store.PreviewInlineRendition(ctx, contractSite, grant.TokenDigest, cover, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("row grant body image rendition = %v", err)
	}
	check := func(run func(*sql.Tx)) {
		t.Helper()
		tx, err := store.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		run(tx)
	}
	check(func(tx *sql.Tx) {
		got, err := store.loadFlexiblePreviewRow(ctx, tx, item, 1, 1, *first.RowID, "translator")
		if err != nil {
			t.Fatal(err)
		}
		if got.Key != "card" || got.Label != "Card" || len(got.Fields) != 2 || got.Fields["copy"] == nil || got.Fields["copy"].Value != "Selected" {
			t.Fatalf("selected layout = %+v", got)
		}
		if gallery := got.Fields["gallery"]; gallery == nil || !reflect.DeepEqual(gallery.Value, []content.BlockImage{
			{URL: content.GalleryImagePath(item.ContentID, *firstImage.Reference), Width: 16, Height: 8},
		}) {
			t.Fatalf("selected gallery = %+v", gallery)
		}
		for _, test := range []struct {
			version uuid.UUID
			want    bool
		}{{*firstImage.Reference, true}, {*secondImage.Reference, false}, {*restrictedImage.Reference, false}} {
			ok, err := store.flexiblePreviewGalleryMember(ctx, tx, item, 1, 1, *first.RowID, test.version, "translator")
			if err != nil || ok != test.want {
				t.Fatalf("gallery membership for %s = %t, %v", test.version, ok, err)
			}
		}
		if allowed, err := store.previewGalleryFieldAllowed(ctx, tx, item, 1, 1, *firstImage.Reference, staffGallery.ID, "translator"); err != nil || !allowed {
			t.Fatalf("visible alternative to a restricted gallery membership = %t, %v", allowed, err)
		}
		for _, id := range []uuid.UUID{outer.ID, *outer.RowID, *firstCard.RowID, *hidden.RowID, uuid.New()} {
			if err := store.validateFlexiblePreviewRow(ctx, tx, item, 1, 1, id, "translator"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("unexpected valid selection for %s: %v", id, err)
			}
		}
		all, err := store.PreviewPage(ctx, contractSite, contractHost, full.TokenDigest, now)
		if err != nil {
			t.Fatal(err)
		}
		rows := all.Fields["group"].Value.([]content.ThemeRow)[0].Fields["sections"].Value.([]content.ThemeRow)
		if len(rows) != 3 || !reflect.DeepEqual(rows[0].Flexible, got) || !reflect.DeepEqual(page.FlexibleRow, got) || rows[2].Flexible != nil {
			t.Fatalf("article flexible rows differ from selected projection: %+v", rows)
		}
		public, err := store.loadRevisionThemeFields(ctx, tx, item, 1, 1, "flexible_projection_test", "")
		if err != nil || public["group"].Value.([]content.ThemeRow)[0].Fields["sections"].Value.([]content.ThemeRow)[0].Flexible.Fields[staffGallery.Key] == nil {
			t.Fatalf("role policy changed the approved public projection: %v", err)
		}
	})
	def.Fields[5].Public = true
	if _, err := store.UpdateTypeSchema(ctx, def, 1); err != nil {
		t.Fatal(err)
	}
	check(func(tx *sql.Tx) {
		got, err := store.loadFlexiblePreviewRow(ctx, tx, item, 1, 2, *first.RowID, "translator")
		if err != nil || got.Fields["secret"] != nil {
			t.Fatalf("historically private field exposed after schema update: %+v, %v", got, err)
		}
	})
	def.Fields[2].EditRoles, def.Fields[2].HideWhenRestricted = `["editor"]`, true
	if _, err := store.UpdateTypeSchema(ctx, def, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("issued row grant with a newly hidden layout = %v", err)
	}
	newGrant := grant
	newGrant.ID, newGrant.TokenDigest = uuid.New(), [32]byte{5}
	if err := store.CreatePreview(ctx, newGrant, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("new row grant with a hidden layout = %v", err)
	}
	if _, err := store.PreviewGalleryRendition(ctx, contractSite, full.TokenDigest, *firstImage.Reference, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("whole preview gallery under a newly hidden layout = %v", err)
	}
	fullPage, err := store.PreviewPage(ctx, contractSite, contractHost, full.TokenDigest, now)
	if err != nil {
		t.Fatal(err)
	}
	if rows := fullPage.Fields["group"].Value.([]content.ThemeRow)[0].Fields["sections"].Value.([]content.ThemeRow); len(rows) != 1 {
		t.Fatalf("whole preview retained hidden layout rows: %+v", rows)
	}
	def.Fields[0].Public = false
	if _, err := store.UpdateTypeSchema(ctx, def, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("row grant page with a newly private ancestor = %v", err)
	}
	check(func(tx *sql.Tx) {
		if err := store.validateFlexiblePreviewRow(ctx, tx, item, 1, 4, *first.RowID, "admin"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("preview with a newly private ancestor = %v", err)
		}
	})
}
