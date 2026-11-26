package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPublicDiscussionFeedStorageContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)

	site, host, actor := uuid.New(), uuid.New(), uuid.New()
	otherSite, otherHost := uuid.New(), uuid.New()
	typ, otherType := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		must(err)
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "feed", Label: "Feed"}))
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: otherSite, TypeID: otherType, Namespace: "contract", Key: "feed", Label: "Feed"}))
	createEdition := func(editionSite, editionType, editionHost uuid.UUID, locale, slug, visibility string) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: editionSite, TypeID: editionType,
			OwnerID: actor, EditorID: actor, Title: slug, Locale: locale, Slug: slug, Body: []byte("[]")})
		must(err)
		if visibility != "" {
			_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{
				SiteID: editionSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
				HostID: editionHost, Revision: draft.Revision, Path: "/" + locale + "/" + slug, Visibility: visibility})
			must(err)
		}
		return draft
	}
	english := createEdition(site, typ, host, "en", "english", "public")
	french := createEdition(site, typ, host, "fr", "french", "public")
	private := createEdition(site, typ, host, "en", "private", "private")
	unpublished := createEdition(site, typ, host, "en", "unpublished", "")
	elsewhere := createEdition(site, typ, otherHost, "en", "elsewhere", "public")
	otherTenant := createEdition(otherSite, otherType, host, "en", "other-tenant", "public")
	noCanonical := createEdition(site, typ, host, "en", "no-canonical", "public")
	_, err := store.SetDiscussionPolicy(ctx, DiscussionPolicyChange{
		SiteID: site, ContentID: english.ContentID, ActorID: actor, CommentsOpen: false,
	})
	must(err)
	exec("DELETE FROM routes WHERE site_id=? AND host_id=? AND content_id=?", store.id(site), store.id(host), store.id(noCanonical.ContentID))

	at := time.Date(2020, 3, 4, 5, 6, 7, 0, time.UTC)
	insert := func(editionSite, edition, comment uuid.UUID, status DiscussionStatus, createdAt time.Time, body string) {
		t.Helper()
		exec(`INSERT INTO discussion_comments (site_id,content_id,comment_id,status,kind,author_name,body,created_at,version)
			VALUES (?,?,?,?,?,?,?,?,1)`, store.id(editionSite), store.id(edition), store.id(comment), status,
			DiscussionCommentKind, "Reader", body, createdAt)
	}
	// The same comment ID can occur in different editions.
	tiedID, olderID := uuid.New(), uuid.New()
	insert(site, english.ContentID, tiedID, DiscussionApproved, at, "English comment")
	insert(site, french.ContentID, tiedID, DiscussionApproved, at, "French comment")
	insert(site, english.ContentID, olderID, DiscussionApproved, at.Add(-time.Hour), "Older comment")
	for _, draft := range []Snapshot{private, unpublished, elsewhere, noCanonical} {
		insert(site, draft.ContentID, uuid.New(), DiscussionApproved, at.Add(time.Hour), "Hidden comment")
	}
	insert(otherSite, otherTenant.ContentID, uuid.New(), DiscussionApproved, at.Add(time.Hour), "Other site's comment")
	for _, status := range []DiscussionStatus{DiscussionPending, DiscussionSpam, DiscussionTrash, DiscussionPostTrashed} {
		insert(site, english.ContentID, uuid.New(), status, at.Add(time.Hour), "Hidden status")
	}

	feed := func(locale string, limit int) []PublicDiscussionFeedItem {
		t.Helper()
		items, err := store.ListPublicDiscussionFeed(ctx, site, host, locale, limit)
		must(err)
		return items
	}
	all := feed("", 10)
	if len(all) != 3 || all[0].ID != tiedID || all[1].ID != tiedID || all[2].ID != olderID ||
		all[0].ContentID.String() <= all[1].ContentID.String() || all[0].CreatedAt != at {
		t.Fatalf("host visibility or deterministic ordering: %+v", all)
	}
	if first := feed("", 1); len(first) != 1 || first[0] != all[0] {
		t.Fatalf("row limit changed first item: %+v", first)
	}
	want := PublicDiscussionFeedItem{ContentID: french.ContentID, ID: tiedID, ArticleTitle: "french",
		AuthorName: "Reader", Body: "French comment", CreatedAt: at}
	if items := feed("FR", 10); len(items) != 1 || items[0] != want {
		t.Fatalf("locale scope or public fields: %+v", items)
	}
	if _, err := store.ListPublicDiscussionFeed(ctx, site, host, "fr/invalid", 10); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid locale: %v", err)
	}
	_, err = store.ModerateDiscussion(ctx, DiscussionModeration{SiteID: site, ContentID: french.ContentID,
		ID: tiedID, ActorID: actor, Status: DiscussionSpam, ExpectedVersion: 1})
	must(err)
	if items := feed("fr", 10); len(items) != 0 {
		t.Fatalf("moderated comment remains visible: %+v", items)
	}

	largeBody := strings.Repeat("é", maxDiscussionPageTextBytes/4)
	insert(site, english.ContentID, uuid.New(), DiscussionApproved, at.Add(2*time.Hour), largeBody)
	insert(site, english.ContentID, uuid.New(), DiscussionApproved, at.Add(time.Hour), largeBody)
	if items := feed("en", 10); len(items) != 1 || items[0].Body != largeBody {
		t.Fatalf("byte cap returned %d items", len(items))
	}
	exec("UPDATE content_types SET provisioning_state='failed' WHERE site_id=? AND type_id=?", store.id(site), store.id(typ))
	if items := feed("", 10); len(items) != 0 {
		t.Fatalf("inactive type remains visible: %d items", len(items))
	}
	exec("UPDATE content_types SET provisioning_state='active' WHERE site_id=? AND type_id=?", store.id(site), store.id(typ))
	must(store.Unpublish(ctx, PublicationChange{
		SiteID: site, ContentID: english.ContentID, ActorID: actor, ExpectedVersion: english.Version + 1,
	}))
	if items := feed("", 10); len(items) != 0 {
		t.Fatalf("unpublished comments remain visible: %d items", len(items))
	}
}
