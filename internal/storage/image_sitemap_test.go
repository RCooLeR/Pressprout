package storage

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestImageSitemapContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	gallery := FieldDefinition{ID: uuid.New(), Key: "gallery", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true, MaxRows: 2}
	repeat, hidden := gallery, gallery
	repeat.ID, repeat.Key = uuid.New(), "repeat"
	hidden.ID, hidden.Key, hidden.Public = uuid.New(), "hidden", false
	definition := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "images", Label: "Images",
		Fields: []FieldDefinition{gallery, repeat, hidden}}
	check(store.ProvisionType(ctx, definition))
	register := func() uuid.UUID {
		t.Helper()
		version := registerEditorialTestMedia(t, ctx, store, contractSite, uuid.Nil, "image sitemap fixture", "image/jpeg")
		check(store.SetMediaEditorial(ctx, contractSite, version.ID, true))
		return version.ID
	}
	cover, galleryImage, draftImage, unapproved := register(), register(), register(), register()
	rendition := FeaturedRendition{Checksum: strings.Repeat("d", 64), Size: 32, Width: 8, Height: 4, MediaType: "image/jpeg"}
	check(store.SetFeaturedRendition(ctx, contractSite, cover, &rendition))
	for _, version := range []uuid.UUID{cover, galleryImage, draftImage} {
		check(store.SetInlineRendition(ctx, contractSite, version, &rendition))
	}
	value := func(field, version uuid.UUID) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, State: "scalar", Kind: "reference", Reference: &version}
	}
	scope := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}
	create := func(slug string, body []byte, featured *uuid.UUID, values ...FieldValue) Snapshot {
		t.Helper()
		for i := range values {
			values[i].Ordinal = int64(i)
		}
		snapshot, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
			OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: slug, Slug: slug, ReferenceScope: &scope,
			Body: body, FeaturedImageVersionID: featured, Values: values})
		check(err)
		return snapshot
	}
	publish := func(snapshot Snapshot, host uuid.UUID, visibility string) {
		t.Helper()
		publishSEOFixture(t, ctx, store, snapshot.ContentID, host, snapshot.Version, snapshot.Revision, "/en/"+snapshot.Slug, visibility)
	}
	article := create("illustrated", inlineImageBody(cover, cover, unapproved), &cover,
		value(gallery.ID, galleryImage), value(repeat.ID, galleryImage), value(hidden.ID, draftImage))
	publish(article, contractHost, "public")
	_, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: article.ContentID, TypeID: article.TypeID,
		EditorID: contractActor, ExpectedVersion: article.Version + 1, Title: article.Title, Slug: article.Slug,
		Body: inlineImageBody(draftImage), ReferenceScope: &scope})
	check(err)
	for _, fixture := range []struct {
		slug, visibility string
		host             uuid.UUID
		body             []byte
		featured         *uuid.UUID
	}{
		{"plain", "public", contractHost, []byte(`[]`), nil},
		{"unapproved", "public", contractHost, inlineImageBody(unapproved), &unapproved},
		{"private", "private", contractHost, []byte(`[]`), &cover},
		{"another-host", "public", uuid.New(), []byte(`[]`), &cover},
		{"noindex", "public", contractHost, []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`), &cover},
		{"noimageindex", "public", contractHost, []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noimageindex":true}}`), &cover},
	} {
		publish(create(fixture.slug, fixture.body, fixture.featured), fixture.host, fixture.visibility)
	}
	read := func(start, end uuid.UUID) []ImageSitemapEntry {
		t.Helper()
		entries, err := store.ImageSitemapEntries(ctx, contractSite, contractHost, start, end)
		check(err)
		return entries
	}
	anchors := func() []uuid.UUID {
		t.Helper()
		ids, err := store.ImageSitemapAnchors(ctx, contractSite, contractHost)
		check(err)
		return ids
	}
	assertArticle := func(want ...string) {
		t.Helper()
		entries := read(uuid.Nil, uuid.Nil)
		if len(entries) != 1 || entries[0].Path != "/en/illustrated" || !slices.Equal(entries[0].Images, want) {
			t.Fatalf("eligible entries = %v, want illustrated with %v", entries, want)
		}
		if got := anchors(); !slices.Equal(got, []uuid.UUID{article.ContentID}) {
			t.Fatalf("anchors = %v, want only illustrated", got)
		}
	}
	coverPath := content.FeaturedImagePath(article.ContentID, cover, content.JPEGRendition)
	inlinePath := content.InlineImagePath(article.ContentID, cover, content.JPEGRendition)
	galleryPath := content.GalleryImagePath(article.ContentID, galleryImage, content.JPEGRendition)
	assertArticle(coverPath, inlinePath, galleryPath)
	settings, err := store.SetSiteSEOSettings(ctx, contractSite, 0, content.SiteSEO{Types: map[string]content.TypeSEO{
		"images": {Robots: content.TypeRobots{NoImageIndex: true}},
	}})
	check(err)
	if len(anchors()) != 0 || len(read(uuid.Nil, uuid.Nil)) != 0 {
		t.Fatal("type-wide image exclusion left discoverable images")
	}
	urls, err := store.SitemapEntries(ctx, contractSite, contractHost, uuid.Nil, uuid.Nil)
	check(err)
	if !slices.ContainsFunc(urls, func(entry SitemapEntry) bool { return entry.Path == "/en/illustrated" }) {
		t.Fatal("image exclusion removed the article URL")
	}
	_, err = store.SetSiteSEOSettings(ctx, contractSite, settings.Version, content.SiteSEO{})
	check(err)
	assertArticle(coverPath, inlinePath, galleryPath)
	onlyGallery := create("gallery-only", []byte(`[]`), nil, value(gallery.ID, galleryImage))
	publish(onlyGallery, contractHost, "public")
	if entries := read(uuid.Nil, uuid.Nil); len(entries) != 2 || !slices.ContainsFunc(entries, func(entry ImageSitemapEntry) bool {
		return entry.Path == "/en/gallery-only" && slices.Equal(entry.Images, []string{content.GalleryImagePath(onlyGallery.ContentID, galleryImage, content.JPEGRendition)})
	}) {
		t.Fatalf("gallery-only article missing from sitemap: %v", entries)
	}
	definition.Fields[0].Public, definition.Fields[1].Public = false, false
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	check(err)
	assertArticle(coverPath, inlinePath)
	check(store.SetFeaturedRendition(ctx, contractSite, cover, nil))
	assertArticle(inlinePath)
	check(store.SetInlineRendition(ctx, contractSite, cover, nil))
	if entries, ids := read(uuid.Nil, uuid.Nil), anchors(); len(entries) != 0 || len(ids) != 0 {
		t.Fatalf("revoked renditions remained discoverable: %v, %v", entries, ids)
	}

	for i := range MaxImageSitemapRows + 1 {
		slug := fmt.Sprintf("keyset-%d", i)
		publish(create(slug, inlineImageBody(draftImage), nil), contractHost, "public")
	}
	ids := anchors()
	if len(ids) != 2 {
		t.Fatalf("anchors = %v, want two keyset ranges", ids)
	}
	first, last := read(uuid.Nil, ids[1]), read(ids[1], uuid.Nil)
	if len(first) != imageSitemapShardSize || len(last) != MaxImageSitemapRows+1-imageSitemapShardSize {
		t.Fatalf("shard lengths = %d and %d", len(first), len(last))
	}
	if all := read(uuid.Nil, uuid.Nil); !slices.EqualFunc(all, append(first, last...), func(a, b ImageSitemapEntry) bool {
		return a.Path == b.Path && slices.Equal(a.Images, b.Images)
	}) {
		t.Fatal("keyset ranges do not cover the same ordered entries as the overflow read")
	}
}
