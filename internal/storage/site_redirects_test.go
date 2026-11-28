package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestSiteRedirectsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "site-redirects", Label: "Site redirects"}))
	article := func(locale, title, path string) PublicationChange {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
			OwnerID: contractActor, EditorID: contractActor, Locale: locale, Title: title, Body: []byte("[]")})
		must(err)
		change := PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: draft.Version}
		_, err = store.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: 1, Path: path, Visibility: "public"})
		must(err)
		change.ExpectedVersion++
		return change
	}
	garden := article("en", "Garden guide", "/en/garden")
	seeds := article("uk", "Насіння", "/uk/nasinnia")
	redirect := func(change *PublicationChange, path string, status int) {
		t.Helper()
		version, err := store.SetArticleRedirect(ctx, *change, contractHost, path, status)
		must(err)
		change.ExpectedVersion = version
	}
	redirect(&garden, "/old-garden", 301)
	redirect(&garden, "/en/2019/garden", 308)
	redirect(&seeds, "/uk/stare_nasinnia", 302)
	redirect(&seeds, "/legacy/seeds", 307)

	empty, err := store.SiteRedirects(ctx, contractSite, uuid.New(), "", "", 10)
	must(err)
	if len(empty.Items) != 0 || empty.Next != "" {
		t.Fatalf("another host listed redirects: %+v", empty)
	}
	all, err := store.SiteRedirects(ctx, contractSite, contractHost, "", "", 100)
	must(err)
	paths := make([]string, 0, len(all.Items))
	for _, item := range all.Items {
		paths = append(paths, item.Path)
	}
	// Byte order on every engine; canonical routes stay out of the list.
	if strings.Join(paths, " ") != "/en/2019/garden /legacy/seeds /old-garden /uk/stare_nasinnia" || all.Next != "" {
		t.Fatalf("unexpected listing %q next %q", paths, all.Next)
	}
	first := all.Items[0]
	if first.Status != 308 || first.ContentID != garden.ContentID || first.Locale != "en" || first.Title != "Garden guide" ||
		first.TargetPath != "/en/garden" || !first.Public || first.Version != garden.ExpectedVersion {
		t.Fatalf("unexpected first redirect: %+v", first)
	}
	page, err := store.SiteRedirects(ctx, contractSite, contractHost, "", "", 2)
	must(err)
	if len(page.Items) != 2 || page.Next != "/legacy/seeds" {
		t.Fatalf("unexpected first page: %+v", page)
	}
	rest, err := store.SiteRedirects(ctx, contractSite, contractHost, page.Next, "", 2)
	must(err)
	if len(rest.Items) != 2 || rest.Items[0].Path != "/old-garden" || rest.Next != "" {
		t.Fatalf("unexpected second page: %+v", rest)
	}
	// LIKE wildcards in the search are literal bytes.
	for search, want := range map[string]string{"_": "/uk/stare_nasinnia", "%": "", "garden": "/en/2019/garden /old-garden", "Garden": ""} {
		found, err := store.SiteRedirects(ctx, contractSite, contractHost, "", search, 10)
		must(err)
		got := make([]string, 0, len(found.Items))
		for _, item := range found.Items {
			got = append(got, item.Path)
		}
		if strings.Join(got, " ") != want {
			t.Fatalf("search %q found %q, want %q", search, got, want)
		}
	}
	// Moving an article keeps its former address as a 308 redirect to the new one.
	_, err = store.Publish(ctx, PublishInput{PublicationChange: garden, HostID: contractHost, Revision: 1, Path: "/en/garden-guide", Visibility: "public"})
	must(err)
	moved, err := store.SiteRedirects(ctx, contractSite, contractHost, "/en/2019/garden", "garden", 10)
	must(err)
	if len(moved.Items) != 2 || moved.Items[0].Path != "/en/garden" || moved.Items[0].Status != 308 ||
		moved.Items[0].TargetPath != "/en/garden-guide" || moved.Items[1].TargetPath != "/en/garden-guide" {
		t.Fatalf("unexpected listing after a move: %+v", moved)
	}
	// Withdrawing removes the article's routes, its aliases included.
	must(store.Unpublish(ctx, seeds))
	withdrawn, err := store.SiteRedirects(ctx, contractSite, contractHost, "", "seeds", 10)
	must(err)
	if len(withdrawn.Items) != 0 {
		t.Fatalf("unexpected withdrawn listing: %+v", withdrawn)
	}
	for _, tc := range []struct {
		after, search string
		limit         int
	}{
		{"", "", 0}, {"", "", 101}, {"old-garden", "", 10}, {"/old-garden/", "", 10},
		{"", strings.Repeat("a", MaxSiteRedirectSearchBytes+1), 10}, {"", "\x00", 10}, {"", "\xff", 10},
	} {
		if _, err := store.SiteRedirects(ctx, contractSite, contractHost, tc.after, tc.search, tc.limit); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v returned %v, want ErrInvalid", tc, err)
		}
	}
}
