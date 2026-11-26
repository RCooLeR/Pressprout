package storage

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDiscussionStorageContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	site, typ, actor := uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "discussion", Label: "Discussion"}); err != nil {
		t.Fatal(err)
	}
	draft := CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Discussion", Body: []byte("[]")}
	item := WordPressImportInput{SourceKey: "discussion-contract", ExternalID: 42, GroupKey: "article",
		Fingerprint: sha256.Sum256([]byte("article")), Draft: draft}
	snapshot := DiscussionSnapshot{SiteID: site, SourceKey: item.SourceKey, ExternalID: item.ExternalID, CommentStatus: "open"}
	if _, err := store.ImportDiscussion(ctx, snapshot); !errors.Is(err, ErrNotFound) {
		t.Fatalf("discussion without article checkpoint: %v", err)
	}
	article, err := store.ImportWordPressItem(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	translation := item
	translation.ExternalID, translation.Draft.Locale = 43, "fr"
	otherEdition, err := store.ImportWordPressItem(ctx, translation)
	if err != nil {
		t.Fatal(err)
	}

	createdAt := time.Date(2012, 3, 4, 5, 6, 7, 0, time.UTC)
	child := DiscussionSourceComment{ExternalID: 11, ParentExternalID: 10, Status: DiscussionPending,
		Kind: DiscussionCommentKind, AuthorName: "Public name", Body: "<img src=x onerror=alert(1)>", CreatedAt: createdAt}
	parent := DiscussionSourceComment{ExternalID: 10, Status: DiscussionApproved,
		Kind: DiscussionPingback, AuthorName: "Other site", Body: "Pingback excerpt", CreatedAt: createdAt}
	snapshot.Comments = []DiscussionSourceComment{child, parent}
	if result, err := store.ImportDiscussion(ctx, snapshot); err != nil || result != (DiscussionImportResult{Created: 2}) {
		t.Fatalf("first discussion import: %+v, %v", result, err)
	}
	if open, err := store.DiscussionOpen(ctx, site, article.ContentID); err != nil || !open {
		t.Fatalf("imported policy: %v, %v", open, err)
	}
	if open, err := store.DiscussionOpen(ctx, site, otherEdition.ContentID); err != nil || open {
		t.Fatalf("translation inherited policy: %v, %v", open, err)
	}
	if result, err := store.ImportDiscussion(ctx, snapshot); err != nil || result != (DiscussionImportResult{Unchanged: 2}) {
		t.Fatalf("exact retry: %+v, %v", result, err)
	}

	query := DiscussionQuery{SiteID: site, ContentID: article.ContentID, Limit: 1}
	page, err := store.ListDiscussion(ctx, query)
	if err != nil || len(page.Comments) != 1 || page.Next == nil {
		t.Fatalf("first discussion page: %+v, %v", page, err)
	}
	query.After = page.Next
	next, err := store.ListDiscussion(ctx, query)
	if err != nil || len(next.Comments) != 1 || next.Next != nil || next.Comments[0].ID == page.Comments[0].ID {
		t.Fatalf("discussion cursor with tied timestamp: %+v, %v", next, err)
	}
	query.Limit, query.After, query.Status = 0, nil, DiscussionPending
	pending, err := store.ListDiscussion(ctx, query)
	parentID, childID := discussionCommentID(article.ContentID, parent.ExternalID), discussionCommentID(article.ContentID, child.ExternalID)
	if err != nil || len(pending.Comments) != 1 || pending.Comments[0].ID != childID || pending.Comments[0].ParentID != parentID ||
		pending.Comments[0].Body != child.Body || pending.Comments[0].AuthorName != child.AuthorName ||
		pending.Comments[0].ParentAuthorName != parent.AuthorName || !pending.Comments[0].CreatedAt.Equal(createdAt) {
		t.Fatalf("filtered original comment: %+v, %v", pending, err)
	}
	query.ContentID = otherEdition.ContentID
	if page, err := store.ListDiscussion(ctx, query); err != nil || len(page.Comments) != 0 {
		t.Fatalf("translation discussion: %+v, %v", page, err)
	}

	change := DiscussionModeration{SiteID: site, ContentID: article.ContentID, ID: childID, ActorID: actor,
		Status: DiscussionSpam, ExpectedVersion: 1}
	if saved, err := store.ModerateDiscussion(ctx, change); err != nil || saved.Status != DiscussionSpam || saved.Version != 2 {
		t.Fatalf("moderation: %+v, %v", saved, err)
	}
	if _, err := store.ModerateDiscussion(ctx, change); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale moderator command: %v", err)
	}
	wrongEdition := change
	wrongEdition.ContentID = otherEdition.ContentID
	if _, err := store.ModerateDiscussion(ctx, wrongEdition); !errors.Is(err, ErrNotFound) {
		t.Fatalf("moderation crossed editions: %v", err)
	}
	var auditedActor uuid.UUID
	var previous, status DiscussionStatus
	err = store.db.QueryRowContext(ctx, store.bind(`SELECT actor_id,previous_status,status FROM discussion_moderation_audit
		WHERE site_id=? AND content_id=? AND comment_id=? AND version=2`), store.id(site), store.id(article.ContentID), store.id(childID)).
		Scan(&auditedActor, &previous, &status)
	if err != nil || auditedActor != actor || previous != DiscussionPending || status != DiscussionSpam {
		t.Fatalf("moderation audit: %v, %q, %q, %v", auditedActor, previous, status, err)
	}
	edited := child
	edited.Body, edited.Status = "Source edit", DiscussionApproved
	snapshot.Comments = []DiscussionSourceComment{edited}
	snapshot.CommentStatus = ""
	if result, err := store.ImportDiscussion(ctx, snapshot); err != nil || result != (DiscussionImportResult{Preserved: 1}) {
		t.Fatalf("retry retained a local decision: %+v, %v", result, err)
	}
	if saved, err := store.GetDiscussionComment(ctx, site, article.ContentID, childID); err != nil || saved.Body != child.Body || saved.Status != DiscussionSpam || saved.Version != 2 {
		t.Fatalf("saved moderation: %+v, %v", saved, err)
	}
	parent.Body = "Updated source excerpt"
	snapshot.Comments = []DiscussionSourceComment{parent}
	if result, err := store.ImportDiscussion(ctx, snapshot); err != nil || result != (DiscussionImportResult{Updated: 1}) {
		t.Fatalf("edited source parent: %+v, %v", result, err)
	}
	if saved, err := store.GetDiscussionComment(ctx, site, article.ContentID, parentID); err != nil || saved.Body != parent.Body || saved.Version != 2 {
		t.Fatalf("saved source edit: %+v, %v", saved, err)
	}
	if open, err := store.DiscussionOpen(ctx, site, article.ContentID); err != nil || !open {
		t.Fatalf("omitted policy did not retain open: %v, %v", open, err)
	}

	parent.ParentExternalID = child.ExternalID
	snapshot.Comments, snapshot.CommentStatus = []DiscussionSourceComment{parent}, "closed"
	if _, err := store.ImportDiscussion(ctx, snapshot); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cycle across retained comments: %v", err)
	}
	if open, err := store.DiscussionOpen(ctx, site, article.ContentID); err != nil || !open {
		t.Fatalf("failed snapshot changed policy: %v, %v", open, err)
	}
	crossEdition := snapshot
	crossEdition.ExternalID = translation.ExternalID
	edited.ExternalID = 12
	crossEdition.Comments = []DiscussionSourceComment{edited}
	if _, err := store.ImportDiscussion(ctx, crossEdition); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross-edition parent accepted: %v", err)
	}
	// A deep, out-of-order chain crosses both insert and reply batches.
	bulk := crossEdition
	bulk.Comments = make([]DiscussionSourceComment, discussionBatchSize+2)
	for i := range bulk.Comments {
		externalID := int64(1000 + len(bulk.Comments) - i)
		bulk.Comments[i] = DiscussionSourceComment{ExternalID: externalID, ParentExternalID: externalID - 1,
			Status: DiscussionApproved, Kind: DiscussionCommentKind, Body: strings.Repeat("text", 1500), CreatedAt: createdAt}
	}
	bulk.Comments[len(bulk.Comments)-1].ParentExternalID = 0
	if result, err := store.ImportDiscussion(ctx, bulk); err != nil || result != (DiscussionImportResult{Created: len(bulk.Comments)}) {
		t.Fatalf("batched reply chain: %+v, %v", result, err)
	}
	first := bulk.Comments[0]
	storedFirst, err := store.GetDiscussionComment(ctx, site, otherEdition.ContentID, discussionCommentID(otherEdition.ContentID, first.ExternalID))
	if err != nil || storedFirst.ParentID != discussionCommentID(otherEdition.ContentID, first.ParentExternalID) || storedFirst.Body != first.Body {
		t.Fatalf("batched reply parent or body missing: %+v, %v", storedFirst, err)
	}
	t.Run("public_comment_lookup", func(t *testing.T) {
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		host := uuid.New()
		publish := func(edition WordPressImportResult, path string) {
			t.Helper()
			_, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: edition.ContentID,
				ActorID: actor, ExpectedVersion: edition.Version}, HostID: host, Revision: edition.Revision, Path: path, Visibility: "public"})
			must(err)
		}
		publish(article, "/en/discussion")
		publish(otherEdition, "/fr/discussion")
		reply := DiscussionSourceComment{ExternalID: 12, ParentExternalID: parent.ExternalID, Status: DiscussionApproved,
			Kind: DiscussionCommentKind, AuthorName: "Reader", Body: "An older reply", CreatedAt: createdAt.Add(-time.Hour)}
		snapshot.Comments, snapshot.CommentStatus = []DiscussionSourceComment{reply}, "closed"
		_, err := store.ImportDiscussion(ctx, snapshot)
		must(err)
		replyID := discussionCommentID(article.ContentID, reply.ExternalID)

		page, err := store.ReadPublicDiscussion(ctx, site, host, article.ContentID, nil, 1)
		must(err)
		if page.Open || page.Next == nil || len(page.Comments) != 1 || page.Comments[0].ID != parentID {
			t.Fatalf("closed page should show its newer approved parent first: %+v", page)
		}
		point, err := store.ReadPublicDiscussionComment(ctx, site, host, article.ContentID, replyID)
		must(err)
		if point.Open || point.Title != draft.Title || point.Locale != "en" || point.Path != "/en/discussion" ||
			point.Comment.ID != replyID || point.Comment.Body != reply.Body || point.Comment.ParentID != parentID ||
			point.Comment.ParentAuthor != parent.AuthorName || !point.Comment.CreatedAt.Equal(reply.CreatedAt) {
			t.Fatalf("permalink did not resolve older approved reply: %+v", point)
		}

		notFound := func(lookupHost, edition, comment uuid.UUID) {
			t.Helper()
			if _, err := store.ReadPublicDiscussionComment(ctx, site, lookupHost, edition, comment); !errors.Is(err, ErrNotFound) {
				t.Fatalf("unavailable permalink returned %v", err)
			}
		}
		notFound(uuid.New(), article.ContentID, replyID)
		notFound(host, otherEdition.ContentID, replyID)
		notFound(host, article.ContentID, childID)
		change.ID, change.Status, change.ExpectedVersion = parentID, DiscussionSpam, 2
		_, err = store.ModerateDiscussion(ctx, change)
		must(err)
		point, err = store.ReadPublicDiscussionComment(ctx, site, host, article.ContentID, replyID)
		must(err)
		if point.Comment.ParentID != uuid.Nil || point.Comment.ParentAuthor != "" {
			t.Fatalf("permalink revealed a moderated parent: %+v", point.Comment)
		}
		notFound(host, article.ContentID, parentID)
	})
	if err := store.VerifyContentSelections(ctx); err != nil {
		t.Fatal(err)
	}
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	pool, err := openPool(engine, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	down, _, err := source.ReadDown(109)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "retained discussion state requires a verified pre-update backup") {
		t.Fatalf("downgrade did not protect discussion state: %v", err)
	}
}
