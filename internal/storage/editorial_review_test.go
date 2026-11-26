package storage

import (
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialReviewContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Unix(1_800_000_000, 0).UTC()
	store.now = func() time.Time { return now }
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
	site, kind, id := uuid.New(), uuid.New(), uuid.New()
	user := func(name, role, locale string, object uuid.UUID, first bool) uuid.UUID {
		t.Helper()
		userID, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role, Locale: locale, ObjectID: object}, first)
		must(err)
		return userID
	}
	owner := user("review-owner", "admin", "", uuid.Nil, true)
	reviewer := user("review-publisher", "publisher", "en", id, false)
	alternate := user("review-alternate", "publisher", "en", uuid.Nil, false)
	wrongLocale := user("review-localized", "publisher", "uk", uuid.Nil, false)
	unrelated := user("review-other-object", "publisher", "en", uuid.New(), false)
	foreign, err := store.CreateSiteUser(ctx, uuid.New(), "review-foreign", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "review", Label: "Review"}))
	first, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, ContentID: id, OwnerID: owner, EditorID: owner,
		Locale: "en", Title: "Before review", Body: []byte("[]")})
	must(err)
	publish := PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: id, ActorID: owner, ExpectedVersion: first.Version},
		Revision: first.Revision, HostID: contractHost, Path: "/en/review", Visibility: "public"}
	_, err = store.Publish(ctx, publish)
	must(err)
	// A populated predecessor keeps its existing selections through migration.
	migrateUpgradeFixture(t, ctx, engine, dsn, 121)
	must(Migrate(ctx, engine, dsn))
	previous, _, err := store.ResolvePublic(ctx, site, contractHost, publish.Path)
	must(err)
	if previous.Revision != first.Revision {
		t.Fatalf("upgrade changed pre-review public revision: %v", previous.Revision)
	}
	save := func(title string) Snapshot {
		t.Helper()
		current, err := store.ContentStatus(ctx, site, id)
		must(err)
		draft, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: id, TypeID: kind, EditorID: owner, ExpectedVersion: current.Version,
			Title: title, Body: []byte("[]")})
		must(err)
		publish.Revision, publish.ExpectedVersion = draft.Revision, draft.Version
		return draft
	}
	submit := func(draft Snapshot) EditorialReviewRequest {
		return EditorialReviewRequest{SiteID: site, ContentID: id, ActorID: owner, ReviewerID: reviewer,
			Revision: draft.Revision, ExpectedVersion: draft.Version, Note: "Please review.\nThank you."}
	}
	decide := func(in EditorialReviewRequest, actor uuid.UUID, decision string, version int64) (EditorialReview, error) {
		return store.DecideEditorialReview(ctx, EditorialReviewDecision{SiteID: site, ContentID: id, ActorID: actor,
			Revision: in.Revision, ExpectedVersion: version, Decision: decision, Note: "Editorial decision."})
	}
	second := save("Pending review")
	schedule := ScheduleInput{PublishInput: publish, DueAt: now.Add(time.Hour)}
	legacy, err := store.SchedulePublication(ctx, schedule)
	must(err)
	in := submit(second)
	for _, denied := range []uuid.UUID{owner, wrongLocale, unrelated, foreign} {
		blocked := in
		blocked.ReviewerID = denied
		_, err = store.SubmitEditorialReview(ctx, blocked)
		want(err, ErrReviewForbidden)
	}
	pending, err := store.SubmitEditorialReview(ctx, in)
	must(err)
	if pending.State != "pending" || pending.Version != 1 || pending.ReviewerID == nil || *pending.ReviewerID != reviewer ||
		pending.RequesterUsername != "review-owner" || pending.ReviewerUsername != "review-publisher" ||
		pending.RequestNote != in.Note || pending.CanDecide {
		t.Fatalf("wrong pending review: %+v", pending)
	}
	_, err = store.SubmitEditorialReview(ctx, in)
	want(err, ErrConflict)
	invalidDecision := EditorialReviewDecision{SiteID: site, ContentID: id, ActorID: reviewer,
		Revision: second.Revision, ExpectedVersion: 1, Decision: "changes_requested", Note: "\t \n"}
	_, err = store.DecideEditorialReview(ctx, invalidDecision)
	want(err, ErrInvalid)
	invalidDecision.Note = strings.Repeat("📝", MaxEditorialReviewNoteBytes/4+1)
	_, err = store.DecideEditorialReview(ctx, invalidDecision)
	want(err, ErrInvalid)
	commentInput := EditorialReviewCommentInput{SiteID: site, ContentID: id, ActorID: owner, Revision: second.Revision, RequestID: uuid.New(),
		Body: strings.Repeat("📝", MaxEditorialReviewNoteBytes/4)}
	comment, err := store.AppendEditorialReviewComment(ctx, commentInput)
	must(err)
	if comment.ID == uuid.Nil || comment.Body != commentInput.Body || comment.AuthorUsername != "review-owner" {
		t.Fatalf("incorrect initial comment identity: %v", comment.ID)
	}
	retried, err := store.AppendEditorialReviewComment(ctx, commentInput)
	must(err)
	if retried != comment {
		t.Fatal("comment retry changed its receipt")
	}
	invalidComment := commentInput
	invalidComment.Body = invalidDecision.Note
	_, err = store.AppendEditorialReviewComment(ctx, invalidComment)
	want(err, ErrInvalid)
	invalidComment.Body = "Conflicting retry"
	_, err = store.AppendEditorialReviewComment(ctx, invalidComment)
	want(err, ErrConflict)
	invalidComment.RequestID, invalidComment.ActorID = uuid.New(), alternate
	_, err = store.AppendEditorialReviewComment(ctx, invalidComment)
	want(err, ErrReviewForbidden)
	invalidComment.ActorID, invalidComment.Body = reviewer, "A reviewer's note"
	reply, err := store.AppendEditorialReviewComment(ctx, invalidComment)
	must(err)
	if reply.AuthorID != reviewer || reply.ID == comment.ID {
		t.Fatal("assigned reviewer could not append their own comment")
	}
	notes := EditorialReviewCommentQuery{SiteID: site, ContentID: id, ActorID: wrongLocale, Revision: second.Revision, Limit: 1}
	_, err = store.EditorialReviewComments(ctx, notes)
	want(err, ErrReviewForbidden)
	notes.ActorID = reviewer
	commentPage, err := store.EditorialReviewComments(ctx, notes)
	must(err)
	if len(commentPage) != 1 || commentPage[0].ID != comment.ID {
		t.Fatal("wrong first page of review comments")
	}
	notes.After = comment.ID
	commentPage, err = store.EditorialReviewComments(ctx, notes)
	must(err)
	if len(commentPage) != 1 || commentPage[0].ID != reply.ID {
		t.Fatal("wrong next page of review comments")
	}
	status, err := store.ContentStatus(ctx, site, id)
	must(err)
	if status.Version != second.Version {
		t.Fatal("comment changed the article version")
	}
	_, err = store.Publish(ctx, publish)
	want(err, ErrReviewRequired)
	schedule.ExpectedGeneration = legacy.Generation
	_, err = store.SchedulePublication(ctx, schedule)
	want(err, ErrReviewRequired)
	now = legacy.DueAt
	outcome, err := store.RunSchedule(ctx, site)
	must(err)
	if outcome.State != "failed" || outcome.FailureReason != "review_required" {
		t.Fatalf("worker bypassed review: %+v", outcome)
	}
	previous, _, err = store.ResolvePublic(ctx, site, contractHost, publish.Path)
	must(err)
	if previous.Revision != first.Revision {
		t.Fatalf("review changed public revision: %v", previous.Revision)
	}
	query := EditorialReviewQuery{SiteID: site, ActorID: reviewer, Limit: 1, PendingOnly: true, AssignedToMe: true}
	page, err := store.EditorialReviews(ctx, query)
	must(err)
	if len(page) != 1 || page[0].ID != pending.ID || !page[0].CanDecide || !page[0].CanComment || page[0].Version != 1 {
		t.Fatalf("wrong current queue: %+v", page)
	}
	query.ActorID, query.AssignedToMe = unrelated, false
	page, err = store.EditorialReviews(ctx, query)
	must(err)
	if len(page) != 0 {
		t.Fatal("object grant leaked the review queue")
	}
	reviewers, err := store.EditorialReviewers(ctx, site, owner, id, uuid.Nil, 3)
	must(err)
	if len(reviewers) != 2 || !slices.ContainsFunc(reviewers, func(r EditorialReviewer) bool { return r.ID == reviewer }) ||
		!slices.ContainsFunc(reviewers, func(r EditorialReviewer) bool { return r.ID == alternate }) {
		t.Fatalf("picker included ineligible actors or excluded publishers: %+v", reviewers)
	}
	_, err = decide(in, alternate, "approved", 1)
	want(err, ErrReviewForbidden)
	_, err = decide(in, owner, "approved", 1)
	want(err, ErrReviewForbidden)
	must(store.ChangeSiteUserGrant(ctx, site, "review-publisher", UserGrant{Role: "editor", Locale: "en", ObjectID: id}))
	_, err = decide(in, reviewer, "approved", 1)
	want(err, ErrReviewForbidden)
	must(store.ChangeSiteUserGrant(ctx, site, "review-publisher", UserGrant{Role: "publisher", Locale: "en", ObjectID: id}))
	changes, err := decide(in, reviewer, "changes_requested", 1)
	must(err)
	if changes.State != "changes_requested" || changes.DecisionNote != "Editorial decision." ||
		changes.Version != 2 || changes.DecidedAt == nil || changes.DecidedBy == nil || *changes.DecidedBy != reviewer || changes.CanDecide {
		t.Fatalf("wrong decision receipt: %+v", changes)
	}
	stale, err := decide(in, reviewer, "approved", 1)
	want(err, ErrReviewStale)
	if stale.Version != 2 || stale.State != changes.State {
		t.Fatalf("stale decision lost the current version: %+v", stale)
	}

	third := save("Individually approved")
	_, err = store.Publish(ctx, publish)
	want(err, ErrReviewRequired)
	thirdReview := submit(third)
	_, err = store.SubmitEditorialReview(ctx, thirdReview)
	must(err)
	_, err = decide(thirdReview, reviewer, "approved", 1)
	must(err)
	schedule.PublishInput, schedule.DueAt = publish, now.Add(time.Hour)
	approvedSchedule, err := store.SchedulePublication(ctx, schedule)
	must(err)

	fourth := submit(save("Superseded pending revision"))
	_, err = store.SubmitEditorialReview(ctx, fourth)
	must(err)
	fifth := save("Unreviewed replacement")
	_, err = store.Publish(ctx, publish)
	want(err, ErrReviewRequired)
	unapprovedSchedule := schedule
	unapprovedSchedule.PublishInput, unapprovedSchedule.ExpectedGeneration = publish, approvedSchedule.Generation
	_, err = store.SchedulePublication(ctx, unapprovedSchedule)
	want(err, ErrReviewRequired)
	_, err = decide(fourth, reviewer, "approved", 1)
	want(err, ErrConflict)
	query = EditorialReviewQuery{SiteID: site, ContentID: id, ActorID: reviewer, Limit: 1, PendingOnly: true, AssignedToMe: true}
	page, err = store.EditorialReviews(ctx, query)
	must(err)
	if len(page) != 0 {
		t.Fatal("superseded requests appeared as actionable")
	}
	query.PendingOnly = false
	for _, revision := range []int64{fourth.Revision, third.Revision, second.Revision} {
		page, err = store.EditorialReviews(ctx, query)
		must(err)
		if len(page) != 1 || page[0].Revision != revision || page[0].CurrentRevision != fifth.Revision || page[0].CanDecide {
			t.Fatalf("wrong scoped review history on revision %d: %+v", revision, page)
		}
		query.After = page[0].ID
	}
	page, err = store.EditorialReviews(ctx, query)
	must(err)
	if len(page) != 0 {
		t.Fatalf("review cursor repeated records: %+v", page)
	}
	now = approvedSchedule.DueAt
	completed, err := store.RunSchedule(ctx, site)
	must(err)
	if completed.State != "completed" || completed.Revision != third.Revision {
		t.Fatalf("later draft displaced an approved scheduled revision: %+v", completed)
	}

	imported := WordPressImportInput{SourceKey: "editorial-review-contract", ExternalID: 98, Fingerprint: sha256.Sum256([]byte("one")),
		Draft: CreateDraftInput{SiteID: site, TypeID: kind, EditorID: owner, OwnerID: owner, Locale: "en", Title: "Imported draft", Body: []byte("[]")}}
	created, err := store.ImportWordPressItem(ctx, imported)
	must(err)
	importReview := EditorialReviewRequest{SiteID: site, ContentID: created.ContentID, ActorID: owner, Revision: created.Revision, ExpectedVersion: created.Version}
	_, err = store.SubmitEditorialReview(ctx, importReview)
	must(err)
	imported.HostID, imported.PublishPath = contractHost, "/en/imported-review"
	_, err = store.ImportWordPressItem(ctx, imported)
	want(err, ErrReviewRequired)
	_, err = store.ImportWordPressGroup(ctx, []WordPressImportInput{imported})
	want(err, ErrReviewRequired)
	_, _, err = store.ResolvePublic(ctx, site, contractHost, imported.PublishPath)
	want(err, ErrNotFound)
	_, err = store.DecideEditorialReview(ctx, EditorialReviewDecision{SiteID: site, ContentID: created.ContentID, ActorID: alternate,
		Revision: created.Revision, ExpectedVersion: 1, Decision: "approved"})
	must(err)
	result, err := store.ImportWordPressItem(ctx, imported)
	must(err)
	if !result.Published || result.Revision != created.Revision {
		t.Fatalf("approved WordPress cutover did not publish the exact revision: %+v", result)
	}
}
