package app

import (
	"bytes"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Both generations of native restore must keep the public SEO and the newer
// working overrides attached to their original revisions.
func prepareDraftSEOBackup(t *testing.T, source *storage.Store, site, kind, host, actor uuid.UUID) func(*storage.Store) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const path = "/en/seo-recovery"
	oldBody := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"title":"Public head","noindex":true,"max_snippet":0}}`)
	draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Restore SEO", Slug: "seo-recovery", Body: oldBody,
	})
	check(err)
	_, err = source.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
		HostID:            host, Revision: draft.Revision, Path: path, Visibility: "public",
	})
	check(err)
	status, err := source.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	saved, err := source.SaveEditorialSEO(ctx, site, actor, draft.ContentID, status.Version,
		content.EditorialSEOPatch{Title: new("Draft head"), NoIndex: new(false), SocialDescription: new("Shared summary")})
	check(err)
	working, err := source.GetRevision(ctx, draft.ContentID, kind, saved.DraftRevision)
	check(err)
	// Focus phrases describe the editor's intent. Their independent version must
	// survive recovery without appearing in either revision or reader search.
	const privateTerm = "editorialfocusrecoveryneedle"
	phrases := []string{privateTerm, "Бібліотечна добірка"}
	related := [][]string{{"relatedrecoveryneedle", "related synonym"}, {"Окрема тема"}}
	focus, err := source.SetArticleSEOFocusGroups(ctx, site, draft.ContentID, actor, 0, storage.SEOFocusGroups{Phrases: phrases, Related: related})
	check(err)
	if focus.Version != 1 || !slices.Equal(focus.Phrases, phrases) {
		t.Fatal("source did not retain the editorial focus phrases")
	}
	// Compare the stored snapshot, including the CMS's normal JSON
	// normalization at draft creation, against each recovered copy.
	original, err := source.GetRevision(ctx, draft.ContentID, kind, draft.Revision)
	check(err)
	before := content.ReadSEO(original.Body)
	if before.Title != "Public head" || !before.NoIndex || before.MaxSnippet == nil || *before.MaxSnippet != 0 {
		t.Fatal("source fixture lost its original search metadata")
	}
	return func(restored *storage.Store) {
		t.Helper()
		recovered, err := restored.ArticleSEOFocus(ctx, site, draft.ContentID, actor)
		check(err)
		if recovered.Version != focus.Version || !slices.Equal(recovered.Phrases, phrases) || !slices.EqualFunc(recovered.Related, related, slices.Equal) {
			t.Fatal("native recovery changed the private focus phrase version or display order")
		}
		page, err := restored.EditorialSEODrafts(ctx, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach(), ContentID: draft.ContentID}, uuid.Nil, 1)
		check(err)
		if len(page) != 1 || !page[0].Editable || page[0].Version != saved.Version || page[0].DraftRevision != saved.DraftRevision ||
			page[0].SEO.Title != "Draft head" || page[0].SEO.NoIndex || page[0].SEO.SocialDescription != "Shared summary" ||
			page[0].SEO.MaxSnippet == nil || *page[0].SEO.MaxSnippet != 0 {
			t.Fatal("restored draft lost a patched or retained SEO override")
		}
		revision, err := restored.GetRevision(ctx, draft.ContentID, kind, saved.DraftRevision)
		check(err)
		public, _, err := restored.ResolvePublic(ctx, site, host, path)
		check(err)
		edition, err := restored.GetRevision(ctx, public.ContentID, kind, public.Revision)
		check(err)
		if !bytes.Equal(revision.Body, working.Body) {
			t.Fatal("native recovery changed the working SEO snapshot")
		}
		if public.Revision != draft.Revision || !bytes.Equal(edition.Body, original.Body) {
			t.Fatal("native recovery changed the published SEO snapshot")
		}
		if bytes.Contains(revision.Body, []byte(privateTerm)) || bytes.Contains(edition.Body, []byte(privateTerm)) {
			t.Fatal("private focus phrase appeared in a restored revision")
		}
		matches, err := restored.SearchPublished(ctx, storage.ArchiveQuery{
			SiteID: site, HostID: host, Locale: "en", Limit: 5,
		}, privateTerm)
		check(err)
		if len(matches) != 0 {
			t.Fatal("reader search returned a private focus phrase after recovery")
		}
	}
}
