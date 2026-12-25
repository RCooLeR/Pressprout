package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/password"
)

func TestPasswordArticlePresentationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := store.CreateSiteUser(ctx, contractSite, "password-presentation-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	check(store.EnableReusableSections(ctx, contractSite))
	rows := FieldDefinition{ID: uuid.New(), Key: "rows", Kind: "container", Layout: "repeater", Public: true}
	gallery := FieldDefinition{ID: uuid.New(), ParentID: rows.ID, Key: "gallery", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true, MaxRows: 2}
	hidden := gallery
	hidden.ID, hidden.Key, hidden.Public = uuid.New(), "hidden", false
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "article", Label: "Article", Fields: []FieldDefinition{rows, gallery, hidden}}))
	register := func() uuid.UUID {
		t.Helper()
		version := registerEditorialTestMedia(t, ctx, store, contractSite, uuid.Nil, "protected image fixture", "image/jpeg")
		check(store.SetMediaEditorial(ctx, contractSite, version.ID, true))
		return version.ID
	}
	cover, inline, galleryImage, draftImage := register(), register(), register(), register()
	sectionImage, editorOnly, unapproved := register(), register(), register()
	rendition := FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 32, Width: 8, Height: 4, MediaType: "image/jpeg"}
	check(store.SetFeaturedRendition(ctx, contractSite, cover, &rendition))
	_, err = store.SetMediaTexts(ctx, contractSite, cover, "en", 0, "Members at the door", "The first members' evening")
	check(err)
	tag, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "tag", Locale: "en", Label: "Members", Slug: "members"})
	check(err)
	for _, version := range []uuid.UUID{inline, galleryImage, draftImage, sectionImage, editorOnly} {
		check(store.SetInlineRendition(ctx, contractSite, version, &rendition))
	}
	foreignSite := uuid.New()
	foreign := registerEditorialTestMedia(t, ctx, store, foreignSite, uuid.Nil, "foreign image fixture", "image/jpeg")
	check(store.SetInlineRendition(ctx, foreignSite, foreign.ID, &rendition))
	scope := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}
	section := func(title string, image uuid.UUID, approve bool) Snapshot {
		t.Helper()
		created, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: SectionTypeID(contractSite),
			OwnerID: actor, EditorID: actor, Locale: "en", Title: title, ReferenceScope: &scope, Body: inlineImageBody(image)})
		check(err)
		if approve {
			check(store.ApproveReusableSection(ctx, PublicationChange{SiteID: contractSite, ContentID: created.ContentID,
				ActorID: actor, ExpectedVersion: created.Version}, created.Revision))
		}
		return created
	}
	approvedSection := section("Approved section", sectionImage, true)
	privateSection := section("Editor-only section", editorOnly, false)
	var doc map[string]any
	check(json.Unmarshal(inlineImageBody(inline, unapproved), &doc))
	blocks := doc["blocks"].([]any)
	for _, fragment := range []Snapshot{approvedSection, privateSection} {
		blocks = append(blocks, map[string]any{"id": uuid.New(), "type": "core.section", "version": 1,
			"attrs": map[string]any{"section_id": fragment.ContentID, "revision": fragment.Revision}})
	}
	doc["blocks"] = blocks
	body, err := json.Marshal(doc)
	check(err)
	row := FieldValue{ID: uuid.New(), FieldID: rows.ID, State: "container", Kind: "container", Layout: &rows.Layout, RowID: new(uuid.New())}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
		OwnerID: actor, EditorID: actor, Locale: "en", Title: "Selected revision", Slug: "protected", ReferenceScope: &scope,
		Body: body, FeaturedImageVersionID: &cover, TermIDs: []uuid.UUID{tag.ID}, Values: []FieldValue{row,
			{ID: uuid.New(), FieldID: gallery.ID, ParentID: &row.ID, State: "scalar", Kind: "reference", Reference: &galleryImage},
			{ID: uuid.New(), FieldID: hidden.ID, ParentID: &row.ID, Ordinal: 1, State: "scalar", Kind: "reference", Reference: &draftImage},
		}})
	check(err)
	const path = "/en/protected"
	change := PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
	_, err = store.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Path: path, Revision: draft.Revision, Visibility: "private"})
	check(err)
	change.ExpectedVersion++
	verifier, err := password.NewVerifier("fixture password")
	check(err)
	check(store.SetArticlePassword(ctx, change, verifier))
	change.ExpectedVersion++
	gate, err := store.ArticlePasswordPolicy(ctx, contractSite, contractHost, path)
	check(err)
	newer, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: draft.TypeID, EditorID: actor, ExpectedVersion: change.ExpectedVersion,
		Title: "Unpublished draft", Slug: draft.Slug, Body: inlineImageBody(draftImage), ReferenceScope: &scope})
	check(err)
	profile := SiteProfile{SiteTitle: "Protected articles & resources", Tagline: "Members only"}
	settings := defaultReadingSettings()
	settings.Locales[0].SiteProfile = profile
	_, err = store.SetReadingSettings(ctx, contractSite, contractHost, 0, settings)
	check(err)
	renderGate, page, err := store.ReadPasswordArticle(ctx, gate, nil)
	check(err)
	if page.SiteProfile != profile || renderGate.SiteProfile != profile ||
		page.Title != draft.Title || page.Revision != draft.Revision || !page.NoIndex || page.FeaturedImageVersionID == nil || *page.FeaturedImageVersionID != cover ||
		len(page.InlineImages) != 2 || page.InlineImages[inline] != rendition || page.InlineImages[sectionImage] != rendition ||
		strings.Contains(string(page.Body), editorOnly.String()) ||
		!hasPasswordArticleGalleryImage(page.Fields, content.GalleryImagePath(draft.ContentID, galleryImage, content.JPEGRendition)) ||
		hasPasswordArticleGalleryImage(page.Fields, content.GalleryImagePath(draft.ContentID, draftImage, content.JPEGRendition)) {
		t.Fatalf("incorrect protected presentation: %+v", page)
	}
	if page.FeaturedImageAlt != "Members at the door" || page.FeaturedImageCaption != "The first members' evening" ||
		len(page.Tags) != 1 || page.Tags[0] != (content.TermLink{Label: "Members", Slug: "members", URL: content.TaxonomyArchivePath("en", "tag", "members")}) {
		t.Fatalf("protected cover texts %q, %q and tags %+v", page.FeaturedImageAlt, page.FeaturedImageCaption, page.Tags)
	}
	for _, tc := range []struct {
		placement string
		version   uuid.UUID
		allowed   bool
	}{
		{"featured", cover, true}, {"inline", inline, true}, {"gallery", galleryImage, true}, {"inline", sectionImage, true},
		{"gallery", draftImage, false}, {"inline", draftImage, false}, {"inline", galleryImage, false}, {"gallery", inline, false},
		{"inline", editorOnly, false}, {"inline", unapproved, false}, {"inline", foreign.ID, false},
	} {
		got, err := store.PasswordArticleRendition(ctx, gate, tc.placement, tc.version)
		if (tc.allowed && (err != nil || got != rendition)) || (!tc.allowed && !errors.Is(err, ErrNotFound)) {
			t.Fatalf("rendition %s %s: got %+v, %v", tc.placement, tc.version, got, err)
		}
	}
	change.ExpectedVersion = newer.Version
	check(store.SetArticlePassword(ctx, change, verifier))
	if _, _, err := store.ReadPasswordArticle(ctx, gate, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale gate read the page: %v", err)
	}
	if _, err := store.PasswordArticleRendition(ctx, gate, "featured", cover); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale gate read media: %v", err)
	}
}
