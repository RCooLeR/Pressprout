package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestInlineImageUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 88)
	site := uuid.New()
	image := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "Original photo", "image/jpeg")
	rendition := FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 212, Width: 18, Height: 9}
	check(store.SetFeaturedRendition(ctx, site, image.ID, &rendition))
	expect := func(inline bool) {
		t.Helper()
		items, err := store.MediaVersions(ctx, site, image.FileID, uuid.Nil, 2)
		if err != nil || len(items) != 1 || !items[0].FeaturedRendition || items[0].InlineRendition != inline {
			t.Fatalf("wrong grant state after migration: %+v, %v", items, err)
		}
		inventory, err := store.InlineVerificationPage(ctx, site, uuid.Nil)
		check(err)
		if inline && (len(inventory) != 1 || inventory[0].Checksum != rendition.Checksum || inventory[0].Size != rendition.Size) {
			t.Fatal("an existing inline rendition was lost on upgrade")
		}
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 90)
	expect(false)
	migrateUpgradeFixture(t, ctx, engine, dsn, 88)
	migrateUpgradeFixture(t, ctx, engine, dsn, 89)
	// Some development databases created the approval table alongside the
	// projection in v89. The separately journaled step must keep their grants.
	source, err := newCoreMigrationSource(engine)
	check(err)
	defer source.Close()
	up, _, err := source.ReadUp(90)
	check(err)
	statement, err := io.ReadAll(up)
	check(err)
	check(up.Close())
	_, err = store.db.ExecContext(ctx, string(statement))
	check(err)
	check(store.SetInlineRendition(ctx, site, image.ID, &rendition))
	migrateUpgradeFixture(t, ctx, engine, dsn, 90)
	expect(true)
}

func inlineImageBody(versions ...uuid.UUID) json.RawMessage {
	blocks := make([]map[string]any, 0, len(versions))
	for _, version := range versions {
		blocks = append(blocks, map[string]any{
			"id": uuid.New(), "type": "core.image", "version": 1,
			"attrs": map[string]any{"version_id": version, "alt": "Alt", "caption": "Caption"},
		})
	}
	body, _ := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": blocks})
	return body
}

func TestInlineImageRevisionContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "inline", Key: "article", Label: "Article"}))
	register := func(site uuid.UUID, mime string) PrivateFileVersion {
		t.Helper()
		return registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "image fixture", mime)
	}
	firstImage := register(contractSite, "image/png")
	nextImage := register(contractSite, "image/jpeg")
	foreign := register(uuid.New(), "image/png")
	document := register(contractSite, "application/pdf")
	scope := EditorialScope{SiteID: contractSite, Locale: "en"}
	input := CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "en", Title: "Illustrated", Slug: "illustrated", ReferenceScope: &scope}
	for _, version := range []uuid.UUID{firstImage.ID, foreign.ID, document.ID, firstImage.FileID, uuid.New()} {
		input.Body = inlineImageBody(version)
		if _, err := store.CreateDraft(ctx, input); !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("ordinary editor selected unavailable version: %v", err)
		}
	}
	for _, version := range []uuid.UUID{foreign.ID, document.ID} {
		input.Body, input.CanSelectPrivateMedia = inlineImageBody(version), true
		if _, err := store.CreateDraft(ctx, input); !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("operator bypassed site or detected MIME: %v", err)
		}
	}
	check(store.SetMediaEditorial(ctx, contractSite, firstImage.ID, true))
	input.Body, input.CanSelectPrivateMedia = inlineImageBody(firstImage.ID, firstImage.ID), false
	input.FeaturedImageVersionID = &firstImage.ID
	draft, err := store.CreateDraft(ctx, input)
	check(err)
	assertProjection := func(revision int64, want int) {
		t.Helper()
		var count int
		err := store.db.QueryRowContext(ctx, store.bind(`SELECT count(*) FROM revision_inline_images WHERE content_id=? AND revision=?`),
			store.id(draft.ContentID), revision).Scan(&count)
		if err != nil || count != want {
			t.Fatalf("revision %d projected %d distinct images, want %d: %v", revision, count, want, err)
		}
	}
	assertProjection(draft.Revision, 1)
	input.Body, input.FeaturedImageVersionID = []byte("[]"), nil
	plain, err := store.CreateDraft(ctx, input)
	check(err)
	const featuredPath, plainPath = "/en/illustrated", "/en/plain"
	publish := func(article uuid.UUID, revision, version int64, path string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{
			SiteID: contractSite, ContentID: article, ActorID: contractActor, ExpectedVersion: version,
		}, HostID: contractHost, Revision: revision, Path: path, Visibility: "public"})
		check(err)
	}
	rendition := FeaturedRendition{Checksum: strings.Repeat("d", 64), Size: 128, Width: 16, Height: 8}
	check(store.SetFeaturedRendition(ctx, contractSite, firstImage.ID, &rendition))
	publish(draft.ContentID, draft.Revision, draft.Version, featuredPath)
	publish(plain.ContentID, plain.Revision, plain.Version, plainPath)
	plainGate, err := store.PublicGate(ctx, contractSite, contractHost, plainPath)
	check(err)
	fetchInline := func(version uuid.UUID) (FeaturedRendition, error) {
		return store.PublishedInlineRendition(ctx, contractSite, contractHost, draft.ContentID, version)
	}
	if _, err := fetchInline(firstImage.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cover consent authorized inline delivery: %v", err)
	}
	before, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, featuredPath)
	if err != nil || len(page.InlineImages) != 0 || page.FeaturedImageVersionID == nil {
		t.Fatalf("original public render inputs lost approval independence: %+v, %v", page, err)
	}
	check(store.SetInlineRendition(ctx, contractSite, firstImage.ID, &rendition))
	after, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, featuredPath)
	if err != nil || page.InlineImages[firstImage.ID] != rendition || after.InlineImagesGeneration <= before.InlineImagesGeneration {
		t.Fatalf("inline approval did not invalidate the selected public page: %+v, %v", page.InlineImages, err)
	}
	if unchanged, err := store.PublicGate(ctx, contractSite, contractHost, plainPath); err != nil || unchanged != plainGate {
		t.Fatalf("approval invalidated a page without inline images: %v", err)
	}
	if got, err := fetchInline(firstImage.ID); err != nil || got != rendition {
		t.Fatalf("approved inline delivery: %+v, %v", got, err)
	}
	management, err := store.MediaVersions(ctx, contractSite, firstImage.FileID, uuid.Nil, 2)
	if err != nil || len(management) != 1 || !management[0].InlineRendition || !management[0].FeaturedRendition {
		t.Fatalf("management flags omitted approval metadata: %+v, %v", management, err)
	}
	verification, err := store.InlineVerificationPage(ctx, contractSite, uuid.Nil)
	if err != nil || len(verification) != 1 || verification[0].ID != firstImage.ID || verification[0].Checksum != rendition.Checksum {
		t.Fatalf("inline restore inventory omitted the rendition: %+v, %v", verification, err)
	}

	check(store.SetMediaEditorial(ctx, contractSite, firstImage.ID, false))
	local := TranslationDraftInput{SiteID: contractSite, SourceContentID: draft.ContentID, SourceRevision: draft.Revision,
		OwnerID: contractActor, EditorID: contractActor, Locale: "fr", Body: draft.Body, ReferenceScope: &scope}
	status, err := store.ContentStatus(ctx, contractSite, draft.ContentID)
	check(err)
	local.ExpectedSourceVersion = status.Version
	if _, err := store.CreateTranslationDraft(ctx, local); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("translation inherited private selection rights: %v", err)
	}
	save := SaveDraftInput{ContentID: draft.ContentID, TypeID: contractType, EditorID: contractActor, ExpectedVersion: status.Version,
		Title: draft.Title, Slug: draft.Slug, Body: draft.Body, ReferenceScope: &scope}
	retained, err := store.SaveDraft(ctx, save)
	check(err)
	assertProjection(retained.Revision, 1)
	check(store.SetInlineRendition(ctx, contractSite, nextImage.ID, &rendition))
	save.ExpectedVersion, save.Body, save.CanSelectPrivateMedia = retained.Version, inlineImageBody(nextImage.ID), true
	save.FeaturedImageVersionID = &nextImage.ID
	replaced, err := store.SaveDraft(ctx, save)
	check(err)
	assertProjection(replaced.Revision, 1)
	if _, err := fetchInline(nextImage.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unpublished replacement was delivered: %v", err)
	}
	publish(replaced.ContentID, replaced.Revision, replaced.Version, featuredPath)
	if _, err := fetchInline(firstImage.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a historical inline selection was delivered: %v", err)
	}
	if _, err := fetchInline(nextImage.ID); err != nil {
		t.Fatalf("approved replacement was unavailable: %v", err)
	}
	if _, err := store.PublishedFeaturedRendition(ctx, contractSite, contractHost, draft.ContentID, nextImage.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inline approval granted cover delivery: %v", err)
	}
	status, err = store.ContentStatus(ctx, contractSite, draft.ContentID)
	check(err)
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: scope, ContentID: draft.ContentID,
		EditorID: contractActor, ExpectedVersion: status.Version, Revision: draft.Revision})
	check(err)
	assertProjection(restored.Revision, 1)
	publish(restored.ContentID, restored.Revision, restored.Version, featuredPath)
	check(store.SetInlineRendition(ctx, contractSite, firstImage.ID, nil))
	if _, err := fetchInline(firstImage.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inline revocation did not stop old URL delivery: %v", err)
	}
	if _, err := store.PublishedFeaturedRendition(ctx, contractSite, contractHost, draft.ContentID, firstImage.ID); err != nil {
		t.Fatalf("inline revocation changed cover approval: %v", err)
	}

	// A pre-v89 extension could have used the same name and JSON shape.
	// Its stored body and a historical replay confer no approval.
	legacyBody := inlineImageBody(nextImage.ID)
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE article_revisions SET body=? WHERE content_id=? AND revision=?"),
		string(legacyBody), store.id(plain.ContentID), plain.Revision)
	check(err)
	if _, err := store.PublishedInlineRendition(ctx, contractSite, contractHost, plain.ContentID, nextImage.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unprojected legacy block authorized inline delivery: %v", err)
	}
	legacyStatus, err := store.ContentStatus(ctx, contractSite, plain.ContentID)
	check(err)
	legacyRestored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: scope, ContentID: plain.ContentID,
		EditorID: contractActor, ExpectedVersion: legacyStatus.Version, Revision: plain.Revision})
	check(err)
	publish(legacyRestored.ContentID, legacyRestored.Revision, legacyRestored.Version, plainPath)
	if _, err := store.PublishedInlineRendition(ctx, contractSite, contractHost, plain.ContentID, nextImage.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restoring an unprojected legacy block authorized inline delivery: %v", err)
	}

	imported := WordPressImportInput{SourceKey: "image-source", ExternalID: 1, Fingerprint: [32]byte{1}, Draft: input,
		HostID: contractHost, PublishPath: "/en/imported"}
	imported.Draft.Body = inlineImageBody(document.ID)
	if _, err := store.ImportWordPressGroup(ctx, []WordPressImportInput{imported}); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("grouped import accepted a non-image version: %v", err)
	}
	imported.Draft.Body = inlineImageBody(nextImage.ID)
	items, err := store.ImportWordPressGroup(ctx, []WordPressImportInput{imported})
	check(err)
	if len(items) != 1 || !items[0].Published {
		t.Fatalf("grouped import did not publish: %+v", items)
	}
	if got, err := store.PublishedInlineRendition(ctx, contractSite, contractHost, items[0].ContentID, nextImage.ID); err != nil || got != rendition {
		t.Fatalf("grouped import did not project its private inline image: %+v, %v", got, err)
	}

	t.Run("retained opaque legacy image", func(t *testing.T) {
		check := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		opaqueID, paragraphID, imageID := uuid.New(), uuid.New(), uuid.New()
		doc := func(blocks ...string) json.RawMessage {
			return json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[` + strings.Join(blocks, ",") + `]}`)
		}
		original := fmt.Sprintf(`{"type":"core.image","id":"%s","version":7,"attrs":{"extra":{"b":2,"a":1},"version_id":"%s"},"vendor":"old"}`, opaqueID, firstImage.ID)
		reordered := fmt.Sprintf(`{"vendor":"old","attrs":{"version_id":"%s","extra":{"a":1,"b":2}},"version":7,"id":"%s","type":"core.image"}`, firstImage.ID, opaqueID)
		paragraph := fmt.Sprintf(`{"id":"%s","type":"core.paragraph","version":1,"attrs":{"text":"Unrelated edit"}}`, paragraphID)
		image := fmt.Sprintf(`{"id":"%s","type":"core.image","version":1,"attrs":{"version_id":"%s","alt":"Safe","caption":""}}`, imageID, nextImage.ID)
		_, err := store.db.ExecContext(ctx, store.bind("UPDATE article_revisions SET body=? WHERE content_id=? AND revision=?"),
			string(doc(original, strings.ReplaceAll(paragraph, "Unrelated edit", "Original text"))), store.id(plain.ContentID), legacyRestored.Revision)
		check(err)
		check(store.SetMediaEditorial(ctx, contractSite, nextImage.ID, true))

		status, err := store.ContentStatus(ctx, contractSite, plain.ContentID)
		check(err)
		edit := SaveDraftInput{ContentID: plain.ContentID, TypeID: contractType, EditorID: contractActor,
			ExpectedVersion: status.Version, Title: "Edited around an opaque block", Slug: plain.Slug,
			Body: doc(image, paragraph, reordered), ReferenceScope: &scope}
		firstSave, err := store.SaveDraft(ctx, edit)
		check(err)
		images, err := store.db.QueryContext(ctx, store.bind(`SELECT version_id FROM revision_inline_images
			WHERE content_id=? AND revision=?`), store.id(plain.ContentID), firstSave.Revision)
		check(err)
		defer images.Close()
		if !images.Next() {
			t.Fatal("new valid image did not enter the selection projection")
		}
		var selected uuid.UUID
		check(images.Scan(&selected))
		if selected != nextImage.ID || images.Next() {
			t.Fatal("the retained opaque image entered the selection projection")
		}
		check(images.Err())
		check(images.Close())
		if !strings.Contains(string(firstSave.Body), `"vendor":"old"`) {
			t.Fatal("opaque envelope's extension fields were lost")
		}
		if _, err := store.SaveDraft(ctx, edit); !errors.Is(err, ErrConflict) {
			t.Fatalf("opaque retention bypassed a stale save token: %v", err)
		}

		edit.ExpectedVersion = firstSave.Version
		for _, candidate := range []string{
			strings.ReplaceAll(reordered, opaqueID.String(), uuid.NewString()),
			strings.ReplaceAll(reordered, `"b":2`, `"b":3`),
			strings.ReplaceAll(reordered, `"vendor":"old"`, `"vendor":"changed"`),
		} {
			edit.Body = doc(image, paragraph, candidate)
			if _, err := store.SaveDraft(ctx, edit); !errors.Is(err, ErrInvalid) {
				t.Fatalf("a new or altered opaque image was accepted: %v", err)
			}
		}
		edit.Body = doc(paragraph, image)
		removed, err := store.SaveDraft(ctx, edit)
		check(err)
		edit.ExpectedVersion, edit.Body = removed.Version, doc(paragraph, reordered)
		if _, err := store.SaveDraft(ctx, edit); !errors.Is(err, ErrInvalid) {
			t.Fatalf("removed opaque image could be reintroduced: %v", err)
		}
		create := input
		create.Body = doc(reordered)
		if _, err := store.CreateDraft(ctx, create); !errors.Is(err, ErrInvalid) {
			t.Fatalf("a new draft accepted an opaque image: %v", err)
		}
		badImport := imported
		badImport.ExternalID, badImport.Draft.Body = 2, doc(reordered)
		if _, err := store.ImportWordPressItem(ctx, badImport); !errors.Is(err, ErrInvalid) {
			t.Fatalf("a new imported draft accepted an opaque image: %v", err)
		}
	})
}
