package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestReviewQueueCommentsAuthorityContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, target error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Fatalf("got%v want%v", err, target)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "queue-owner", UserGrant{Role: "admin"}, true)
	reviewer := analyticsOperationSession(t, s, contractSite, "queue-reviewer", UserGrant{Role: "publisher"}, false)
	other := analyticsOperationSession(t, s, contractSite, "queue-other", UserGrant{Role: "publisher"}, false)
	typeA, typeB := contractType, uuid.New()
	for _, typ := range []uuid.UUID{typeA, typeB} {
		must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: typ, Namespace: "queue", Key: "kind" + typ.String()[:8], Label: "Article"}))
	}
	draft := func(typ uuid.UUID, locale string, assignee uuid.UUID) Snapshot {
		t.Helper()
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: locale, Title: "Queue fixture", Body: []byte("[]")})
		must(err)
		_, err = s.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: contractSite, ContentID: item.ContentID, ActorID: owner.ActorID, ReviewerID: assignee, Revision: 1, ExpectedVersion: 1})
		must(err)
		return item
	}
	// Out-of-scope older rows must not consume a selected page's limit.
	_ = draft(typeB, "uk", reviewer.ActorID)
	_ = draft(typeA, "uk", reviewer.ActorID)
	first := draft(typeA, "en", reviewer.ActorID)
	second := draft(typeA, "en", uuid.Nil)
	operations := []string{"listEditorialReviews", "listEditorialReviewComments", "appendEditorialReviewComment"}
	deadline := now.Add(time.Hour)
	issued, err := s.CreatePersonalKey(ctx, reviewer, "Queue and comments", PersonalKeyPolicy{Capabilities: []string{"publish"}, Locale: "en", ExpiresAt: deadline})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: reviewer.ActorID, ExpectedEpoch: reviewer.ExpectedEpoch, KeyID: issued.Key.ID, KeyDigest: digest, KeyVersion: 1, Operation: "listEditorialReviews"}
	page, err := s.ReadReviewQueue(ctx, key, EditorialReviewQuery{Limit: 1})
	must(err)
	must(s.FenceReviewQueueRelease(ctx, page.Access))
	if len(page.Items) != 1 || page.Items[0].ContentID != first.ContentID || !page.Items[0].CanDecide {
		t.Fatal("selector filtering happened after LIMIT")
	}
	following, err := s.ReadReviewQueue(ctx, key, EditorialReviewQuery{After: page.Items[0].ID, Limit: 1})
	must(err)
	if len(following.Items) != 1 || following.Items[0].ContentID != second.ContentID {
		t.Fatal("queue ID cursor changed")
	}
	assigned, err := s.ReadReviewQueue(ctx, key, EditorialReviewQuery{AssignedToMe: true, PendingOnly: true, Limit: 101})
	must(err)
	if len(assigned.Items) != 1 || assigned.Items[0].ContentID != first.ContentID {
		t.Fatal("assigned-to-me included unassigned or foreign rows")
	}
	// Key-selected article still uses queue ID ordering, not revision history.
	selected, err := s.CreatePersonalKey(ctx, reviewer, "One article queue", PersonalKeyPolicy{Capabilities: []string{"publish"}, ExpiresAt: deadline})
	must(err)
	_, sd, err := ParsePersonalKeyCredential(selected.Credential)
	must(err)
	selectedAuthority := key
	selectedAuthority.KeyID = selected.Key.ID
	selectedAuthority.KeyDigest = sd
	next, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: first.ContentID, TypeID: typeA, EditorID: owner.ActorID, ExpectedVersion: 1, Title: "Later draft", Body: []byte("[]")})
	must(err)
	_, err = s.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: contractSite, ContentID: first.ContentID, ActorID: owner.ActorID, ReviewerID: reviewer.ActorID, Revision: next.Revision, ExpectedVersion: next.Version})
	must(err)
	one, err := s.ReadReviewQueue(ctx, selectedAuthority, EditorialReviewQuery{Limit: 1})
	must(err)
	if one.Items[0].Revision != 1 {
		t.Fatal("selected queue silently became reverse history")
	}
	want(s.FenceReviewQueueRelease(ctx, page.Access), ErrConflict)
	current, err := s.ReadReviewQueue(ctx, key, EditorialReviewQuery{PendingOnly: true, AssignedToMe: true, Limit: 101})
	must(err)
	if len(current.Items) != 1 || current.Items[0].Revision != 2 {
		t.Fatal("pending included historical revision")
	}
	// Publisher has no edit capability, but may comment on its historical/terminal review.
	_, err = s.DecideEditorialReview(ctx, EditorialReviewDecision{SiteID: contractSite, ContentID: first.ContentID, ActorID: reviewer.ActorID, Revision: 2, ExpectedVersion: 1, Decision: "approved"})
	must(err)
	key.Operation = "appendEditorialReviewComment"
	request := uuid.New()
	created, err := s.WriteReviewCommentOperation(ctx, key, first.ContentID, 1, request, "Historical context")
	must(err)
	must(s.FenceReviewCommentRelease(ctx, created.Access))
	replay, err := s.WriteReviewCommentOperation(ctx, key, first.ContentID, 1, request, "Historical context")
	must(err)
	if replay.Comment.ID != created.Comment.ID {
		t.Fatal("same request did not reuse receipt")
	}
	_, err = s.WriteReviewCommentOperation(ctx, key, first.ContentID, 1, request, "Changed body")
	want(err, ErrConflict)
	_, err = s.WriteReviewCommentOperation(ctx, key, second.ContentID, 1, request, "Historical context")
	want(err, ErrConflict)
	// Whoever reads the draft may comment, assigned or not; whoever does not read it may not.
	unassigned, err := s.WriteReviewCommentOperation(ctx, OperationAuthority(other), first.ContentID, 1, uuid.New(), "Unassigned actor")
	must(err)
	if unassigned.Comment.AuthorID != other.ActorID {
		t.Fatal("unassigned comment names another author")
	}
	localized := analyticsOperationSession(t, s, contractSite, "queue-localized", UserGrant{Role: "publisher", Locale: "uk"}, false)
	if _, err = s.WriteReviewCommentOperation(ctx, OperationAuthority(localized), first.ContentID, 1, uuid.New(), "Other language"); err == nil {
		t.Fatal("commented on a draft in another language")
	}
	terminal, err := s.WriteReviewCommentOperation(ctx, key, first.ContentID, 2, uuid.New(), "Approved context")
	must(err)
	must(s.FenceReviewCommentRelease(ctx, terminal.Access))
	status, err := s.ContentStatus(ctx, contractSite, first.ContentID)
	must(err)
	if status.Version != next.Version {
		t.Fatal("comment advanced article version")
	}
	// Comment input equality never bypasses current role or assigned identity.
	must(s.ChangeSiteUserGrant(ctx, contractSite, "queue-reviewer", UserGrant{Role: "translator", Locale: "en"}))
	_, err = s.WriteReviewCommentOperation(ctx, key, first.ContentID, 1, request, "Historical context")
	want(err, ErrEditorialCredentials)
	must(s.ChangeSiteUserGrant(ctx, contractSite, "queue-reviewer", UserGrant{Role: "publisher"}))
	// Role mutation invalidates the old session/key version; use a fresh actor session/key.
	fresh := analyticsOperationSession(t, s, contractSite, "queue-fresh", UserGrant{Role: "admin"}, false)
	freshKey, err := s.CreatePersonalKey(ctx, fresh, "Fresh comments", PersonalKeyPolicy{Capabilities: keyCapabilities(operations), ExpiresAt: deadline})
	must(err)
	_, fd, err := ParsePersonalKeyCredential(freshKey.Credential)
	must(err)
	active := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: fresh.ActorID, ExpectedEpoch: fresh.ExpectedEpoch, KeyID: freshKey.Key.ID, KeyDigest: fd, KeyVersion: 1, Operation: "appendEditorialReviewComment"}
	s.provisionHook = func(point string) error {
		if point == "review-comment-operation:before-commit" {
			now = deadline
		}
		return nil
	}
	rejected, err := s.WriteReviewCommentOperation(ctx, active, second.ContentID, 1, uuid.New(), "Expired comment")
	s.provisionHook = nil
	now = sharedMCPClock
	want(err, ErrEditorialCredentials)
	if rejected.Access.Target.Release.Committed() {
		t.Fatal("known rollback marked committed")
	}
	// A durable append loses its COMMIT acknowledgement, then a same-ID retry returns it.
	connector, err := openConnector(s.engine, dsn, false)
	must(err)
	var commits atomic.Int32
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	wrapped.now = s.now
	defer wrapped.Close()
	unknownID := uuid.New()
	unknown, err := wrapped.WriteReviewCommentOperation(ctx, active, second.ContentID, 1, unknownID, "One durable append")
	want(err, ErrWriteOutcomeUnknown)
	want(err, navigationCommitAckLost)
	if commits.Load() != 1 || unknown.Access.Target.Release.Committed() {
		t.Fatal("uncertain append replayed")
	}
	recovered, err := s.WriteReviewCommentOperation(ctx, active, second.ContentID, 1, unknownID, "One durable append")
	must(err)
	must(s.FenceReviewCommentRelease(ctx, recovered.Access))
	var count int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM editorial_review_comments WHERE site_id=? AND request_id=?"), s.id(contractSite), s.id(unknownID)).Scan(&count))
	if count != 1 {
		t.Fatal("lostack duplicated comment")
	}
	active.Operation = "listEditorialReviewComments"
	read, err := s.ReadReviewCommentsOperation(ctx, active, second.ContentID, 1, uuid.Nil, 101)
	must(err)
	_, err = s.RevokePersonalKey(ctx, fresh, freshKey.Key.ID, 1)
	must(err)
	want(s.FenceReviewCommentRelease(ctx, read.Access), ErrEditorialCredentials)
}
func TestReviewQueueReleaseConcurrencyContract(t *testing.T) {
	parent, s, _, _ := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "queue-lock-owner", UserGrant{Role: "admin"}, true)
	left := analyticsOperationSession(t, s, contractSite, "queue-comment-left", UserGrant{Role: "publisher"}, false)
	for _, typ := range []uuid.UUID{contractType, uuid.New()} {
		must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: typ, Namespace: "queue", Key: "kind" + typ.String()[:8], Label: "Article"}))
		item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Title: "Queue lock", Body: []byte("[]")})
		must(err)
		_, err = s.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: contractSite, ContentID: item.ContentID, ActorID: owner.ActorID, Revision: 1, ExpectedVersion: 1})
		must(err)
	}
	result, err := s.ReadReviewQueue(ctx, OperationAuthority(owner), EditorialReviewQuery{Limit: 101})
	must(err)
	reverse := result.Access
	reverse.targets = slices.Clone(reverse.targets)
	slices.Reverse(reverse.targets)
	ready := make(chan struct{}, 2)
	resume := make(chan struct{})
	s.provisionHook = func(point string) error {
		if point == "review-queue:types-locked" {
			ready <- struct{}{}
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	done := make(chan error, 2)
	go func() { done <- s.FenceReviewQueueRelease(ctx, result.Access) }()
	go func() { done <- s.FenceReviewQueueRelease(ctx, reverse) }()
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("queue lock barrier stalled")
		}
	}
	close(resume)
	for range 2 {
		select {
		case err := <-done:
			must(err)
		case <-ctx.Done():
			t.Fatal("queue target locks deadlocked")
		}
	}
	s.provisionHook = nil
	// Two distinct publishers can append without a shared-lock upgrade or retry.
	right := analyticsOperationSession(t, s, contractSite, "queue-comment-right", UserGrant{Role: "publisher"}, false)
	commentReady := make(chan struct{}, 2)
	commentResume := make(chan struct{})
	var attempts atomic.Int32
	s.provisionHook = func(point string) error {
		if point == "review-comment-operation:before-item-lock" {
			if attempts.Add(1) > 2 {
				return errors.New("concurrent append unexpectedly retried")
			}
			commentReady <- struct{}{}
			select {
			case <-commentResume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	appendDone := make(chan error, 2)
	for _, actor := range []EditorialAuthority{left, right} {
		go func(a EditorialAuthority) {
			_, err := s.WriteReviewCommentOperation(ctx, OperationAuthority(a), result.Items[0].ContentID, 1, uuid.New(), "Concurrent context")
			appendDone <- err
		}(actor)
	}
	for range 2 {
		select {
		case <-commentReady:
		case <-ctx.Done():
			t.Fatal("comment authority barrier stalled")
		}
	}
	close(commentResume)
	for range 2 {
		select {
		case err := <-appendDone:
			must(err)
		case <-ctx.Done():
			t.Fatal("concurrent comment item locks stalled")
		}
	}
	s.provisionHook = nil
	if attempts.Load() != 2 {
		t.Fatal("comment append depended on transaction retry")
	}
	var comments int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM editorial_review_comments WHERE site_id=?"), s.id(contractSite)).Scan(&comments))
	if comments != 2 {
		t.Fatal("concurrent comments were lost or duplicated")
	}

}
