package storage

import (
	"testing"

	"github.com/google/uuid"
)

func TestPatternRedirectPublishedTarget(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}))
	actor, err := store.CreateSiteUser(ctx, site, "legacy-editor", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	const body = `{"format":"pressprout.blocks","version":1,"blocks":[]}`
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Legacy publication", Slug: "legacy-publication", Body: []byte(body)})
	check(err)
	state, err := store.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	change := PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: state.Version}
	const publishedPath = "/en/legacy-publication"
	_, err = store.Publish(ctx, PublishInput{PublicationChange: change, HostID: host, Revision: draft.Revision, Path: publishedPath, Visibility: "public"})
	check(err)

	check(store.VerifyPatternRedirects(ctx))
	delivered, _, err := store.ResolvePublic(ctx, site, host, publishedPath)
	check(err)
	if delivered.ContentID != draft.ContentID {
		t.Fatal("the pattern redirect check changed a published route")
	}
	rule, err := store.SetPatternRedirect(ctx, site, host, 0, PatternRedirect{Source: "/en/earlier/*", Target: "/en/*", Status: 301})
	check(err)
	target, status, err := store.ResolvePatternRedirect(ctx, site, host, "/en/earlier/legacy-publication")
	check(err)
	if target != publishedPath || status != 301 {
		t.Fatalf("published target failed to resolve through the pattern redirect: %q, %d", target, status)
	}
	check(store.RemovePatternRedirect(ctx, site, host, rule.Source, rule.Version))
	state, err = store.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	change.ExpectedVersion = state.Version
	check(store.Unpublish(ctx, change))

	check(store.VerifyPatternRedirects(ctx))
	check(store.CheckSchema(ctx))
}
