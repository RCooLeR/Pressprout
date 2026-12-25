package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestEditorialSEODraftContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site, typ, anotherType, otherSite, otherSiteType := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sharedField := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "fixture", Key: "article", Label: "Article",
		Fields: []FieldDefinition{{ID: sharedField, Key: "shared", Kind: "text", TranslationPolicy: TranslationShared}}}))
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: anotherType, Namespace: "fixture", Key: "page", Label: "Page"}))
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: otherSite, TypeID: otherSiteType, Namespace: "fixture", Key: "article", Label: "Article"}))
	must(store.EnableReusableSections(ctx, site))
	user := func(name string, grant UserGrant) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", grant, grant.Role == "admin")
		must(err)
		return id
	}
	admin := user("seo-admin", UserGrant{Role: "admin"})
	publisher := user("seo-publisher", UserGrant{Role: "publisher"})
	translator := user("seo-translator", UserGrant{Role: "translator", Locale: "uk"})
	image := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "SEO fixture image", "image/png")
	must(store.SetMediaEditorial(ctx, site, image.ID, true))
	term, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "Fixture", Slug: "fixture"})
	must(err)
	raw := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.image","version":1,
		"attrs":{"version_id":%q,"alt":"Fixture image","caption":"Previously retained media"}}],"seo":{"title":"Before","noarchive":true}}`,
		uuid.New(), image.ID)
	attribution := WordPressAttribution{AuthorID: admin, PublishedAt: time.Date(2025, 8, 7, 10, 15, 0, 0, time.UTC)}
	article, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: admin, EditorID: admin,
		Locale: "en", Title: "Article", Slug: "seo-article", LayoutKey: "editorial",
		Body: raw, FeaturedImageVersionID: &image.ID, TermIDs: []uuid.UUID{term.ID}, attribution: attribution,
		Values: []FieldValue{{ID: uuid.New(), FieldID: sharedField, Kind: "text", State: "scalar", Text: new("shared value")}}})
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE article_revisions SET module_overrides=? WHERE content_id=? AND revision=?`),
		`{"fixture.priority":7}`, store.id(article.ContentID), article.Revision)
	must(err)
	create := func(siteID, typeID uuid.UUID, locale, body string) Snapshot {
		t.Helper()
		item, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: siteID, TypeID: typeID, OwnerID: admin, EditorID: admin,
			Locale: locale, Title: "Another item", Body: []byte(body)})
		must(err)
		return item
	}
	const native = `{"format":"pressprout.blocks","version":1,"blocks":[]}`
	legacy := create(site, typ, "en", `[]`)
	create(site, typ, "uk", native)
	create(site, anotherType, "en", native)
	foreign := create(otherSite, otherSiteType, "en", native)
	section := create(site, SectionTypeID(site), "en", native)
	trashed := create(site, typ, "en", native)
	_, err = store.Trash(ctx, PublicationChange{SiteID: site, ContentID: trashed.ContentID, ActorID: admin, ExpectedVersion: trashed.Version})
	must(err)
	scope := EditorialScope{SiteID: site, Reach: LocaleReach("en"), TypeKey: "article"}
	first, err := store.EditorialSEODrafts(ctx, scope, uuid.Nil, 1)
	must(err)
	if len(first) != 1 {
		t.Fatalf("first page: %+v", first)
	}
	next, err := store.EditorialSEODrafts(ctx, scope, first[0].ContentID, 2)
	must(err)
	if len(next) != 1 || first[0].ContentID == next[0].ContentID {
		t.Fatalf("second page: %+v", next)
	}
	for _, row := range []EditorialSEODraft{first[0], next[0]} {
		switch row.ContentID {
		case article.ContentID:
			if !row.Editable || row.SEO.Title != "Before" || !row.SEO.NoArchive {
				t.Fatalf("native draft metadata: %+v", row)
			}
		case legacy.ContentID:
			if row.Editable {
				t.Fatal("legacy draft offered for editing")
			}
		default:
			t.Fatalf("unexpected scoped draft: %+v", row)
		}
	}
	scope.ContentID = foreign.ContentID
	invisible, err := store.EditorialSEODrafts(ctx, scope, uuid.Nil, 100)
	must(err)
	if len(invisible) != 0 {
		t.Fatalf("foreign site appeared: %+v", invisible)
	}

	publicBefore, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{
		SiteID: site, ContentID: article.ContentID, ActorID: admin, ExpectedVersion: article.Version},
		HostID: contractHost, Revision: article.Revision, Path: "/en/seo-article", Visibility: "public"})
	must(err)
	scope.ContentID = article.ContentID
	scoped, err := store.EditorialSEODrafts(ctx, scope, uuid.Nil, 100)
	must(err)
	if len(scoped) != 1 {
		t.Fatalf("object scope: %+v", scoped)
	}
	version := scoped[0].Version
	patch := content.EditorialSEOPatch{Title: new("After"), NoIndex: new(true)}
	_, err = store.SaveEditorialSEO(ctx, site, publisher, article.ContentID, version, patch)
	want(err, ErrForbidden)
	for _, denied := range []struct{ actor, id uuid.UUID }{
		{translator, article.ContentID}, {admin, foreign.ContentID}, {admin, section.ContentID}, {admin, trashed.ContentID},
	} {
		_, err = store.SaveEditorialSEO(ctx, site, denied.actor, denied.id, version, patch)
		want(err, ErrNotFound)
	}
	_, err = store.SaveEditorialSEO(ctx, site, admin, legacy.ContentID, legacy.Version, patch)
	want(err, ErrInvalid)
	updated, err := store.SaveEditorialSEO(ctx, site, admin, article.ContentID, version, patch)
	must(err)
	if updated.Version != version+1 || updated.DraftRevision != article.Revision+1 || updated.SEO.Title != "After" ||
		!updated.SEO.NoIndex || !updated.SEO.NoArchive {
		t.Fatalf("saved draft: %+v", updated)
	}
	stale, err := store.SaveEditorialSEO(ctx, site, admin, article.ContentID, version, patch)
	want(err, ErrConflict)
	same, err := store.SaveEditorialSEO(ctx, site, admin, article.ContentID, updated.Version, patch)
	must(err)
	if !reflect.DeepEqual(stale, updated) || !reflect.DeepEqual(same, updated) {
		t.Fatalf("stale or unchanged save diverged from latest draft: %+v %+v", stale, same)
	}
	previous, err := store.GetRevision(ctx, article.ContentID, typ, article.Revision)
	must(err)
	revision, err := store.GetRevision(ctx, article.ContentID, typ, updated.DraftRevision)
	must(err)
	if content.ReadSEO(previous.Body).Title != "Before" || revision.LayoutKey != previous.LayoutKey ||
		revision.SharedEditionID == uuid.Nil || revision.SharedEditionID != previous.SharedEditionID ||
		revision.Slug != previous.Slug || !reflect.DeepEqual(revision.Values, previous.Values) ||
		revision.FeaturedImageVersionID == nil || *revision.FeaturedImageVersionID != image.ID ||
		!reflect.DeepEqual(revision.TermIDs, []uuid.UUID{term.ID}) || revision.ModuleOverrides["fixture.priority"] != 7 ||
		!reflect.DeepEqual(revision.Attribution, previous.Attribution) {
		t.Fatalf("retained snapshot differed after save")
	}
	var beforeBody, afterBody map[string]json.RawMessage
	must(json.Unmarshal(previous.Body, &beforeBody))
	must(json.Unmarshal(revision.Body, &afterBody))
	delete(beforeBody, "seo")
	delete(afterBody, "seo")
	if !reflect.DeepEqual(beforeBody, afterBody) {
		t.Fatal("SEO save changed unrelated body bytes")
	}
	publicAfter, redirect, err := store.ResolvePublic(ctx, site, contractHost, "/en/seo-article")
	must(err)
	if redirect || publicAfter.Revision != publicBefore.Revision || publicAfter.Generation != publicBefore.Generation {
		t.Fatalf("SEO save changed the public selection: %+v", publicAfter)
	}
	quality, err := store.ContentQualityWorkStatus(ctx, site, admin, article.ContentID)
	must(err)
	if quality == nil || quality.Revision != updated.DraftRevision {
		t.Fatalf("SEO save missed normal quality work: %+v", quality)
	}
	uses, err := store.ReferenceUsage(ctx, ReferenceUsageQuery{Scope: scope, Kind: "media", Stage: "draft", TargetID: image.ID, Limit: 10})
	must(err)
	if len(uses) != 2 || uses[0].Revision != revision.Revision || uses[1].Revision != revision.Revision || uses[0].Location != "featured" {
		t.Fatalf("SEO save lost retained media references: %+v", uses)
	}
	var claims int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT count(*) FROM revision_inline_images WHERE content_id=? AND revision=? AND version_id=? AND direct_reference=TRUE`),
		store.id(article.ContentID), revision.Revision, store.id(image.ID)).Scan(&claims))
	if claims != 1 {
		t.Fatalf("SEO save lost inline image claim")
	}
	matches, err := store.SearchEditorial(ctx, scope, uuid.Nil, 10, "Article")
	must(err)
	if len(matches) != 1 || matches[0].DraftRevision != revision.Revision {
		t.Fatalf("SEO save missed draft search projection: %+v", matches)
	}

	// A retained draft can predate the usage index. A save while its site
	// awaits a rebuild must remain eligible for indexing on the new revision.
	must(store.RestartReferenceUsageRebuild(ctx, site))
	_, err = store.db.ExecContext(ctx, store.bind(`DELETE FROM revision_usage_sets WHERE site_id=? AND content_id=? AND revision=?`),
		store.id(site), store.id(article.ContentID), updated.DraftRevision)
	must(err)
	unindexed, err := store.SaveEditorialSEO(ctx, site, admin, article.ContentID, updated.Version,
		content.EditorialSEOPatch{Description: new("Saved during the rebuild")})
	must(err)
	for ready := false; !ready; {
		_, ready, err = store.ReindexReferenceUsageBatch(ctx, site)
		must(err)
	}
	uses, err = store.ReferenceUsage(ctx, ReferenceUsageQuery{Scope: scope, Kind: "media", Stage: "draft", TargetID: image.ID, Limit: 10})
	must(err)
	if len(uses) != 2 || uses[0].Revision != unindexed.DraftRevision || uses[1].Revision != unindexed.DraftRevision {
		t.Fatalf("reference rebuild missed the SEO revision: %+v", uses)
	}

	// Older opaque bodies can carry a legal JSON escape SQL text extraction
	// does not support. Project the metadata without changing its stored bytes.
	const historical = `{"format":"pressprout.blocks","version":1,"blocks":[],"extra":"A\u0000B","seo":{"description":"Literal \\u0000"}}`
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE article_revisions SET body=? WHERE content_id=? AND revision=?`),
		historical, store.id(legacy.ContentID), legacy.Revision)
	must(err)
	scope.ContentID = legacy.ContentID
	opaque, err := store.EditorialSEODrafts(ctx, scope, uuid.Nil, 1)
	must(err)
	if len(opaque) != 1 || !opaque[0].Editable || opaque[0].SEO.Description != `Literal \u0000` {
		t.Fatalf("unsafe projection of historical metadata: %+v", opaque)
	}
	edited, err := store.SaveEditorialSEO(ctx, site, admin, legacy.ContentID, legacy.Version, patch)
	must(err)
	opaqueRevision, err := store.GetRevision(ctx, legacy.ContentID, typ, edited.DraftRevision)
	must(err)
	afterBody = nil
	must(json.Unmarshal(opaqueRevision.Body, &afterBody))
	if string(afterBody["extra"]) != `"A\u0000B"` {
		t.Fatal("SEO save changed an opaque historical escape")
	}
}
