package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestRetainedArticleRoutesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "retained", Label: "Retained routes"}))
	create := func(slug, title string) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
			Locale: "en", Title: title, Slug: slug, Body: []byte("[]"),
		})
		must(err)
		return draft
	}
	publish := func(id uuid.UUID, version, revision int64, path string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: id, ActorID: contractActor, ExpectedVersion: version},
			HostID: contractHost, Revision: revision, Path: path, Visibility: "public",
		})
		must(err)
	}
	expectRedirect := func(source, target string, status int) {
		t.Helper()
		gate, err := store.PublicGate(ctx, contractSite, contractHost, source)
		if err != nil || !gate.Redirect || gate.RedirectStatus != status || gate.Item.Path != target {
			t.Fatalf("route %s = %+v (%v), want redirect %d -> %s", source, gate, err, status, target)
		}
	}
	statusOf := func(id uuid.UUID) ContentStatus {
		t.Helper()
		st, err := store.ContentStatus(ctx, contractSite, id)
		must(err)
		return st
	}

	// 1. Offline and live again keeps last_path and restores incoming redirects.
	article := create("custom-story", "Custom story")
	publish(article.ContentID, article.Version, article.Revision, "/blog/custom-story")
	v, err := store.SetArticleRedirect(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: 2},
		contractHost, "/old-story", 301)
	must(err)
	must(store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: v}))

	offline := statusOf(article.ContentID)
	if offline.Path != nil || offline.LastPath != "/blog/custom-story" || offline.LastPathTaken {
		t.Fatalf("offline status = %+v, want last_path=/blog/custom-story taken=false", offline)
	}
	lib, err := store.ContentLibrary(ctx, ContentLibraryQuery{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()}, Limit: 20})
	must(err)
	if len(lib.Items) != 1 || lib.Items[0].LastPath != "/blog/custom-story" || lib.Items[0].LastPathTaken {
		t.Fatalf("library offline item = %+v, want last_path=/blog/custom-story taken=false", lib.Items)
	}
	if _, err := store.PublicGate(ctx, contractSite, contractHost, "/blog/custom-story"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("offline canonical path still resolved: %v", err)
	}
	if _, err := store.PublicGate(ctx, contractSite, contractHost, "/old-story"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("offline redirect still resolved: %v", err)
	}
	must(store.VerifyContentSelections(ctx))

	publish(article.ContentID, offline.Version, article.Revision, "/blog/custom-story")
	live := statusOf(article.ContentID)
	if live.Path == nil || *live.Path != "/blog/custom-story" || live.LastPath != "" || live.LastPathTaken {
		t.Fatalf("republished status = %+v, want path=/blog/custom-story and no last_path", live)
	}
	expectRedirect("/old-story", "/blog/custom-story", 301)
	must(store.VerifyContentSelections(ctx))

	// 2. Republishing an offline article at a new path turns its previous canonical path into a 308 redirect.
	must(store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: live.Version}))
	offline = statusOf(article.ContentID)
	publish(article.ContentID, offline.Version, article.Revision, "/blog/moved-story")
	expectRedirect("/blog/custom-story", "/blog/moved-story", 308)
	expectRedirect("/old-story", "/blog/moved-story", 301)

	// 3. Previous path taken by another article while offline marks last_path_taken=true and skips the taken route on republish.
	live = statusOf(article.ContentID)
	must(store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: live.Version}))
	offline = statusOf(article.ContentID)
	claimant := create("claimant", "Claimant")
	publish(claimant.ContentID, claimant.Version, claimant.Revision, "/blog/moved-story")

	taken := statusOf(article.ContentID)
	if taken.LastPath != "/blog/moved-story" || !taken.LastPathTaken {
		t.Fatalf("taken status = %+v, want last_path=/blog/moved-story taken=true", taken)
	}
	lib, err = store.ContentLibrary(ctx, ContentLibraryQuery{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach(), ContentID: article.ContentID}, Limit: 5})
	must(err)
	if len(lib.Items) != 1 || !lib.Items[0].LastPathTaken {
		t.Fatalf("library taken status = %+v, want last_path_taken=true", lib.Items)
	}
	if _, err := store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: taken.Version},
		HostID: contractHost, Revision: article.Revision, Path: "/blog/moved-story", Visibility: "public",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("publishing at taken path returned %v, want ErrConflict", err)
	}
	publish(article.ContentID, taken.Version, article.Revision, "/blog/relocated-story")
	gate, err := store.PublicGate(ctx, contractSite, contractHost, "/blog/moved-story")
	if err != nil || gate.Redirect || gate.Item.ContentID != claimant.ContentID {
		t.Fatalf("claimant route was disturbed: %+v (%v)", gate, err)
	}
	expectRedirect("/blog/custom-story", "/blog/relocated-story", 308)
	expectRedirect("/old-story", "/blog/relocated-story", 301)

	// 4. Trash directly from live -> restore -> republish retains path and redirects.
	live = statusOf(article.ContentID)
	trashed, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: live.Version})
	must(err)
	if trashed.LastPath != "/blog/relocated-story" || trashed.LastPathTaken {
		t.Fatalf("trashed receipt = %+v, want last_path=/blog/relocated-story", trashed)
	}
	restored, err := store.RestoreTrash(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: trashed.Version})
	must(err)
	if restored.LastPath != "/blog/relocated-story" || restored.LastPathTaken {
		t.Fatalf("restored receipt = %+v, want last_path=/blog/relocated-story", restored)
	}
	publish(article.ContentID, restored.Version, article.Revision, "/blog/relocated-story")
	expectRedirect("/old-story", "/blog/relocated-story", 301)

	// 5. Unpublish then trash (already offline) preserves retained routes through restore, and permanent purge deletes them cleanly.
	live = statusOf(article.ContentID)
	must(store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: live.Version}))
	offline = statusOf(article.ContentID)
	trashed, err = store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: offline.Version})
	must(err)
	if trashed.LastPath != "/blog/relocated-story" {
		t.Fatalf("trash after unpublish lost last_path: %+v", trashed)
	}
	restored, err = store.RestoreTrash(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: trashed.Version})
	must(err)
	if restored.LastPath != "/blog/relocated-story" {
		t.Fatalf("restore after unpublish+trash lost last_path: %+v", restored)
	}
	trashed, err = store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: restored.Version})
	must(err)
	_, err = store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: contractSite, ContentID: article.ContentID, ActorID: contractActor, ExpectedVersion: trashed.Version})
	must(err)
	must(store.VerifyContentSelections(ctx))
}
