package storage

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDiscussionSubmissionContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })

	now := time.Now().UTC()
	store.now = func() time.Time { return now }
	second.now = store.now
	site, typ, actor, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "article", Label: "Article"}))
	item := WordPressImportInput{SourceKey: "visitor-submission", ExternalID: 42, GroupKey: "article",
		Fingerprint: sha256.Sum256([]byte("article")), Draft: CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor,
			EditorID: actor, Locale: "en", Title: "Article", Body: []byte("[]")}}
	article, err := store.ImportWordPressItem(ctx, item)
	must(err)
	translation := item
	translation.ExternalID, translation.Draft.Locale = 43, "fr"
	other, err := store.ImportWordPressItem(ctx, translation)
	must(err)
	publication := PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: article.ContentID,
		ActorID: actor, ExpectedVersion: article.Version}, HostID: host, Revision: article.Revision, Path: "/en/article", Visibility: "public"}
	_, err = store.Publish(ctx, publication)
	must(err)
	otherPublication := PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: other.ContentID,
		ActorID: actor, ExpectedVersion: other.Version}, HostID: host, Revision: other.Revision, Path: "/fr/article", Visibility: "private"}
	_, err = store.Publish(ctx, otherPublication)
	must(err)
	parent := DiscussionSourceComment{ExternalID: 10, Status: DiscussionApproved, Kind: DiscussionCommentKind,
		AuthorName: "Source parent", Body: "Source text", CreatedAt: now.Add(-time.Hour)}
	snapshot := DiscussionSnapshot{SiteID: site, SourceKey: item.SourceKey, ExternalID: item.ExternalID,
		CommentStatus: "open", Comments: []DiscussionSourceComment{parent}}
	_, err = store.ImportDiscussion(ctx, snapshot)
	must(err)
	otherSnapshot := snapshot
	otherSnapshot.ExternalID = translation.ExternalID
	otherParent := parent
	otherParent.ExternalID++
	otherSnapshot.Comments = []DiscussionSourceComment{otherParent}
	_, err = store.ImportDiscussion(ctx, otherSnapshot)
	must(err)
	policy := DiscussionPolicyChange{SiteID: site, ContentID: article.ContentID, ActorID: actor, CommentsOpen: true, ExpectedVersion: 1}
	_, err = store.SetDiscussionPolicy(ctx, policy)
	must(err)
	input := DiscussionSubmission{SiteID: site, HostID: host, ContentID: article.ContentID, RequestID: uuid.New(),
		ParentID: discussionCommentID(article.ContentID, parent.ExternalID), AuthorName: " Visitor ",
		Body: " First line\r\nSecond line ", ClientIP: netip.MustParseAddr("192.0.2.10")}

	// Multiple database pools contend for the very first submission as well as
	// later rate slots. Each result is observed before inspecting stored state.
	concurrent := func(inputs []DiscussionSubmission) <-chan error {
		start := make(chan struct{})
		results := make(chan error, len(inputs))
		for i, in := range inputs {
			writer := []*Store{store, second}[i%2]
			go func() {
				<-start
				results <- writer.SubmitDiscussion(ctx, in)
			}()
		}
		close(start)
		return results
	}
	results := concurrent([]DiscussionSubmission{input, input})
	must(<-results)
	must(<-results)

	assertSubmit := func(in DiscussionSubmission, want error) {
		t.Helper()
		if err := store.SubmitDiscussion(ctx, in); !errors.Is(err, want) {
			t.Fatalf("submission returned %v, want %v", err, want)
		}
	}
	changed := input
	changed.Body = "Edited retry"
	assertSubmit(changed, ErrConflict)
	duplicate := input
	duplicate.RequestID = uuid.New()
	duplicate.AuthorName, duplicate.Body = "Visitor", "First line\nSecond line"
	assertSubmit(duplicate, ErrDiscussionDuplicate)
	wrongHost := changed
	wrongHost.HostID = uuid.New()
	assertSubmit(wrongHost, ErrNotFound)
	private := changed
	private.ContentID, private.RequestID, private.ParentID = other.ContentID, uuid.New(), uuid.Nil
	assertSubmit(private, ErrNotFound)
	otherPublication.ExpectedVersion++
	otherPublication.Visibility = "public"
	_, err = second.Publish(ctx, otherPublication)
	must(err)
	reused := private
	reused.RequestID = input.RequestID
	assertSubmit(reused, ErrConflict)
	crossEdition := changed
	crossEdition.RequestID = uuid.New()
	crossEdition.ParentID = discussionCommentID(other.ContentID, otherParent.ExternalID)
	assertSubmit(crossEdition, ErrDiscussionParentUnavailable)

	pendingQuery := DiscussionQuery{SiteID: site, ContentID: article.ContentID, Status: DiscussionPending}
	pending, err := store.ListDiscussion(ctx, pendingQuery)
	must(err)
	if len(pending.Comments) != 1 || pending.Comments[0].Body != duplicate.Body ||
		pending.Comments[0].AuthorName != "Visitor" || pending.Comments[0].ParentID != input.ParentID ||
		pending.Comments[0].Kind != DiscussionCommentKind || pending.Comments[0].Version != 1 {
		t.Fatalf("unexpected pending comments: %+v", pending.Comments)
	}
	pendingParent := crossEdition
	pendingParent.ParentID = pending.Comments[0].ID
	assertSubmit(pendingParent, ErrDiscussionParentUnavailable)

	burst := make([]DiscussionSubmission, 8)
	for i := range burst {
		burst[i] = input
		burst[i].RequestID, burst[i].Body = uuid.New(), fmt.Sprintf("Burst %d", i)
	}
	results = concurrent(burst)
	accepted := 0
	for range burst {
		err := <-results
		if err == nil {
			accepted++
			continue
		}
		var limited *DiscussionRateLimitError
		if !errors.Is(err, ErrDiscussionRateLimited) || !errors.As(err, &limited) || limited.RetryAfter != discussionRateWindowSeconds {
			t.Fatalf("unexpected concurrent submission result: %v", err)
		}
	}
	if accepted != discussionRateClientLimit-1 {
		t.Fatalf("accepted %d concurrent submissions after first submission, want %d", accepted, discussionRateClientLimit-1)
	}
	assertSubmit(input, nil) // replay remains successful while rate-limited
	public, err := store.ReadPublicDiscussion(ctx, site, host, article.ContentID, nil, 20)
	must(err)
	if len(public.Comments) != 1 || public.Comments[0].ID != input.ParentID {
		t.Fatalf("public page exposed pending entries: %+v", public.Comments)
	}

	snapshot.CommentStatus = "closed"
	_, err = store.ImportDiscussion(ctx, snapshot)
	must(err)
	got, err := store.GetDiscussionPolicy(ctx, site, article.ContentID)
	must(err)
	if !got.CommentsOpen || got.Version != 2 {
		t.Fatalf("import changed local policy: %+v", got)
	}
	pending, err = store.ListDiscussion(ctx, pendingQuery)
	must(err)
	if len(pending.Comments) != discussionRateClientLimit {
		t.Fatalf("source retry changed native submissions: %+v", pending.Comments)
	}

	rates, err := second.GetDiscussionRatePolicy(ctx, site)
	must(err)
	if rates != (DiscussionRatePolicy{ClientLimit: discussionRateClientLimit, SiteLimit: discussionRateSiteLimit}) {
		t.Fatalf("first submission did not preserve default rate version: %+v", rates)
	}
	rates, err = second.SetDiscussionRatePolicy(ctx, site, 0, 6, 6)
	must(err)
	if rates != (DiscussionRatePolicy{ClientLimit: 6, SiteLimit: 6, Version: 1}) {
		t.Fatalf("operator rate edit was not saved: %+v", rates)
	}
	if _, err := store.SetDiscussionRatePolicy(ctx, site, 0, 7, 7); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale operator rate edit: %v", err)
	}
	last := input
	last.RequestID, last.Body = uuid.New(), "Last allowance after edit"
	assertSubmit(last, nil)
	anotherNetwork := last
	anotherNetwork.RequestID, anotherNetwork.Body, anotherNetwork.ClientIP = uuid.New(), "At site capacity", netip.MustParseAddr("198.51.100.19")
	anotherNetwork.ContentID, anotherNetwork.ParentID = other.ContentID, uuid.Nil
	assertSubmit(anotherNetwork, ErrDiscussionRateLimited)
	assertSubmit(last, nil)

	now = now.Add(discussionRateWindowSeconds * time.Second)
	next := input
	next.RequestID, next.Body = uuid.New(), "Next window"
	assertSubmit(next, nil)
	policy.ExpectedVersion, policy.CommentsOpen = 2, false
	_, err = store.SetDiscussionPolicy(ctx, policy)
	must(err)
	next.RequestID, next.Body = uuid.New(), "Closed discussion"
	assertSubmit(next, ErrNotFound)
}
