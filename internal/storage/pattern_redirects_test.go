package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPatternRedirectSyntax(t *testing.T) {
	for _, input := range []string{"/en/news", "//*", "/en/news//*", "/en/*/2026/*", "/en/%2A/*", "/en/%2F/*",
		"/en/../news/*", "/_pressprout/en/*", "/admin/*", "//external.example/*", "https://external.example/en/*",
		"/en" + strings.Repeat("/p", maxPatternPrefixSegments) + "/*"} {
		if _, err := NormalizePatternRedirectSource(input); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid pattern %q: %v", input, err)
		}
	}
	// A prefix in the host's default language has no language code.
	if got, err := NormalizePatternRedirectSource("/old-news/*"); err != nil || got != "/old-news/*" {
		t.Fatalf("default-language pattern normalized to %q, %v", got, err)
	}
	if got, err := NormalizePatternRedirectSource("/uk/%D0%B0/*"); err != nil || got != "/uk/а/*" {
		t.Fatalf("localized pattern normalized to %q, %v", got, err)
	}
}

func TestPatternRedirectContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, otherHost, kind := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}))
	actor, err := store.CreateSiteUser(ctx, site, "pattern-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	const body = `{"format":"pressprout.blocks","version":1,"blocks":[]}`
	change := func(item Snapshot) PublicationChange {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, item.ContentID)
		check(err)
		return PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: status.Version}
	}
	publish := func(onHost uuid.UUID, path, visibility string) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: path, Slug: "fixture", Body: []byte(body)})
		check(err)
		_, err = store.Publish(ctx, PublishInput{PublicationChange: change(draft), HostID: onHost, Revision: draft.Revision, Path: path, Visibility: visibility})
		check(err)
		return draft
	}
	assert := func(site, host uuid.UUID, path, target string, status int) {
		t.Helper()
		got, code, err := store.ResolvePatternRedirect(ctx, site, host, path)
		if target == "" {
			if !errors.Is(err, ErrNotFound) || got != "" || code != 0 {
				t.Fatalf("expected no pattern resolution for %s, got %q %d %v", path, got, code, err)
			}
		} else if err != nil || got != target || code != status {
			t.Fatalf("pattern resolution for %s = %q %d %v, want %q %d", path, got, code, err, target, status)
		}
	}
	set := func(host uuid.UUID, source, target string, status int) PatternRedirect {
		t.Helper()
		rule, err := store.SetPatternRedirect(ctx, site, host, 0, PatternRedirect{Source: source, Target: target, Status: status})
		check(err)
		return rule
	}
	broad := set(host, "/en/old/*", "/en/new/*", 301)
	narrow := set(host, "/en/old/reports/*", "/en/archive/*", 307)
	broadArticle := publish(host, "/en/new/reports/edition", "public")
	narrowArticle := publish(host, "/en/archive/edition", "public")
	publish(host, "/en/new/%D0%B0", "public")
	publish(host, "/en/new/private", "private")
	publish(host, "/en/new/stale", "public")
	publish(otherHost, "/en/new/other-host-only", "public")
	_, err = store.SetArticleRedirect(ctx, change(broadArticle), host, "/en/new/alias", 301)
	check(err)
	for _, path := range []string{"/en/old", "/en/older/reports/edition", "/en/old/private", "/en/old/alias", "/en/old/other-host-only",
		"/fr/old/reports/edition", "/en/old/%2f", "/admin/en/old/reports/edition"} {
		assert(site, host, path, "", 0)
	}
	assert(uuid.New(), host, "/en/old/reports/edition", "", 0)
	assert(site, otherHost, "/en/old/reports/edition", "", 0)
	assert(site, host, "/en/old/reports/edition", "/en/archive/edition", 307)
	assert(site, host, "/en/old/%D0%B0", "/en/new/а", 301)
	check(store.Unpublish(ctx, change(narrowArticle)))
	assert(site, host, "/en/old/reports/edition", "", 0)
	check(store.RemovePatternRedirect(ctx, site, host, narrow.Source, narrow.Version))
	assert(site, host, "/en/old/reports/edition", "/en/new/reports/edition", 301)
	recreated := set(host, narrow.Source, narrow.Target, 308)
	if recreated.Version <= narrow.Version+1 {
		t.Fatalf("recreated rule reused a version: %+v", recreated)
	}
	if err := store.RemovePatternRedirect(ctx, site, host, narrow.Source, narrow.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale remove returned %v", err)
	}
	same, err := store.SetPatternRedirect(ctx, site, host, recreated.Version, recreated)
	check(err)
	if same != recreated {
		t.Fatal("an unchanged edit advanced the version")
	}
	list, err := store.ListPatternRedirects(ctx, site, host, broad.Source, 101)
	check(err)
	if len(list) != 1 || list[0] != recreated {
		t.Fatalf("unexpected list continuation: %+v", list)
	}

	// Exact current paths and every former alias remain protected after
	// unpublishing or trashing, even with live alternatives under the target.
	for _, leaf := range []string{"current", "former-alias", "trashed", "trashed-alias", "removed-alias"} {
		publish(host, "/en/new/"+leaf, "public")
	}
	current := publish(host, "/en/old/current", "public")
	_, err = store.SetArticleRedirect(ctx, change(current), host, "/en/old/former-alias", 301)
	check(err)
	_, err = store.SetArticleRedirect(ctx, change(current), host, "/en/old/removed-alias", 301)
	check(err)
	_, err = store.SetArticleRedirect(ctx, change(current), host, "/en/old/removed-alias", 0)
	check(err)
	for _, leaf := range []string{"current", "former-alias", "removed-alias"} {
		assert(site, host, "/en/old/"+leaf, "", 0)
	}
	check(store.Unpublish(ctx, change(current)))
	for _, leaf := range []string{"current", "former-alias", "removed-alias"} {
		assert(site, host, "/en/old/"+leaf, "", 0)
	}
	trashed := publish(host, "/en/old/trashed", "public")
	_, err = store.SetArticleRedirect(ctx, change(trashed), host, "/en/old/trashed-alias", 308)
	check(err)
	_, err = store.Trash(ctx, change(trashed))
	check(err)
	assert(site, host, "/en/old/trashed", "", 0)
	assert(site, host, "/en/old/trashed-alias", "", 0)
	// A later exact reuse and withdrawal retain the original suppression.
	check(store.Unpublish(ctx, change(publish(host, "/en/old/current", "private"))))
	assert(site, host, "/en/old/current", "", 0)
	publish(otherHost, "/en/new/current", "public")
	set(otherHost, broad.Source, broad.Target, broad.Status)
	assert(site, otherHost, "/en/old/current", "/en/new/current", 301)
	publish(host, "/en/old/stale", "private")
	assert(site, host, "/en/old/stale", "", 0)
	check(store.VerifyPatternRedirects(ctx))
	t.Run("ExternalRedirects", func(t *testing.T) {
		testExternalRedirectsContract(t, store, site, host)
	})
}
