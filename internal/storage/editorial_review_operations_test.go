package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialReviewOperationsAuthorityContract(t *testing.T) {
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
			t.Fatalf("got%v wanted%v", err, target)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "review-owner", UserGrant{Role: "admin"}, true)
	actor := analyticsOperationSession(t, s, contractSite, "review-publisher", UserGrant{Role: "publisher"}, false)
	other := analyticsOperationSession(t, s, contractSite, "review-alternate", UserGrant{Role: "publisher"}, false)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "review", Key: "article", Label: "Article"}))
	draft := func() Snapshot {
		t.Helper()
		v, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Title: "Review fixture", Body: []byte("[]")})
		must(err)
		return v
	}
	ops := []string{"listArticleEditorialReviews", "listEligibleEditorialReviewers", "requestEditorialReview", "decideEditorialReview"}
	deadline := now.Add(time.Hour)
	issued, err := s.CreatePersonalKey(ctx, owner, "Review exact", PersonalKeyPolicy{Operations: ops, Scope: PersonalKeyScope{Locale: "en", TypeID: &contractType}, ExpiresAt: deadline})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: issued.Key.ID, KeyDigest: digest, KeyVersion: 1, Operation: "requestEditorialReview"}
	first := draft()
	request, err := s.WriteReviewOperation(ctx, key, "requestEditorialReview", first.ContentID, 1, 1, actor.ActorID, "", "Please review")
	must(err)
	must(s.FenceReviewRelease(ctx, request.Access))
	if request.Review.RequesterID != owner.ActorID || request.Review.State != "pending" {
		t.Fatal("native requester changed")
	}
	_, err = s.WriteReviewOperation(ctx, OperationAuthority(owner), "decideEditorialReview", first.ContentID, 1, 1, uuid.Nil, "approved", "")
	want(err, ErrReviewForbidden)
	key.Operation = "listArticleEditorialReviews"
	history, err := s.ReadReviewOperation(ctx, key, "listArticleEditorialReviews", first.ContentID, uuid.Nil, 2)
	must(err)
	must(s.FenceReviewRelease(ctx, history.Access))
	decision, err := s.WriteReviewOperation(ctx, OperationAuthority(actor), "decideEditorialReview", first.ContentID, 1, 1, uuid.Nil, "approved", "")
	must(err)
	must(s.FenceReviewRelease(ctx, decision.Access))
	want(s.FenceReviewRelease(ctx, history.Access), ErrConflict)
	if decision.Review.DecidedBy == nil || *decision.Review.DecidedBy != actor.ActorID || decision.Review.Version != 2 {
		t.Fatal("native reviewer identity/CAS changed")
	}
	_, err = s.WriteReviewOperation(ctx, OperationAuthority(actor), "decideEditorialReview", first.ContentID, 1, 1, uuid.Nil, "approved", "")
	want(err, ErrReviewStale)
	// A prepared eligible picker cannot release candidates after demotion.
	key.Operation = "listEligibleEditorialReviewers"
	picker, err := s.ReadReviewOperation(ctx, key, "listEligibleEditorialReviewers", first.ContentID, uuid.Nil, 101)
	must(err)
	must(s.ChangeSiteUserGrant(ctx, contractSite, "review-alternate", UserGrant{Role: "editor"}))
	want(s.FenceReviewRelease(ctx, picker.Access), ErrConflict)
	must(s.ChangeSiteUserGrant(ctx, contractSite, "review-alternate", UserGrant{Role: "publisher"}))
	// Ownership changes alter self-review eligibility and invalidate old receipts.
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_items SET owner_id=? WHERE site_id=? AND content_id=?"), s.id(other.ActorID), s.id(contractSite), s.id(first.ContentID))
	must(err)
	want(s.FenceReviewRelease(ctx, decision.Access), ErrEditorialCredentials)
	// Known expiry rolls back both review and notification transaction.
	second := draft()
	key.Operation = "requestEditorialReview"
	s.provisionHook = func(point string) error {
		if point == "review-operation:before-commit" {
			now = deadline
		}
		return nil
	}
	expired, err := s.WriteReviewOperation(ctx, key, "requestEditorialReview", second.ContentID, 1, 1, actor.ActorID, "", "")
	s.provisionHook = nil
	now = sharedMCPClock
	want(err, ErrEditorialCredentials)
	if expired.Access.Release.Committed() {
		t.Fatal("expiry rollback marked committed")
	}
	var count int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM editorial_reviews WHERE site_id=? AND content_id=?"), s.id(contractSite), s.id(second.ContentID)).Scan(&count))
	if count != 0 {
		t.Fatal("expired request committed")
	}
	// An exact key restore epoch never inherits authority from the live runtime.
	wrong := key
	wrong.ExpectedEpoch = uuid.New()
	_, err = s.PrepareReviewOperation(ctx, wrong, "requestEditorialReview", second.ContentID)
	want(err, ErrEditorialCredentials)
	// Unknown commit is durable once and is never replayed, including its notice.
	_, err = s.SaveMailSettings(ctx, contractSite, owner.ActorID, 0, MailSettings{NotificationSender: "notices@example.test", DeskOrigin: "https://desk.example", Locale: "en"})
	must(err)
	_, err = s.SaveAccountNotifications(ctx, contractSite, actor.ActorID, 0, AccountNotifications{Email: "reviewer@example.test", Locale: "en"})
	must(err)
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = db
	wrapped.now = s.now
	defer wrapped.Close()
	uncertain, err := wrapped.WriteReviewOperation(ctx, key, "requestEditorialReview", second.ContentID, 1, 1, actor.ActorID, "", "Ack lost")
	want(err, ErrWriteOutcomeUnknown)
	want(err, navigationCommitAckLost)
	if commits.Load() != 1 || uncertain.Access.Release.Committed() {
		t.Fatal("uncertain request replayed")
	}
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM editorial_reviews WHERE site_id=? AND content_id=?"), s.id(contractSite), s.id(second.ContentID)).Scan(&count))
	if count != 1 {
		t.Fatal("lostack duplicated request")
	}
	var notices int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM mail_intents WHERE site_id=?"), s.id(contractSite)).Scan(&notices))
	if notices != 1 {
		t.Fatal("lostack duplicated or lost notification", notices)
	}
	// Same no-replay runner applies to a durable decision.
	commits.Store(0)
	_, err = wrapped.WriteReviewOperation(ctx, OperationAuthority(actor), "decideEditorialReview", second.ContentID, 1, 1, uuid.Nil, "approved", "")
	want(err, ErrWriteOutcomeUnknown)
	if commits.Load() != 1 {
		t.Fatal("uncertain decision replayed")
	}
	_, err = s.WriteReviewOperation(ctx, OperationAuthority(actor), "decideEditorialReview", second.ContentID, 1, 1, uuid.Nil, "approved", "")
	want(err, ErrReviewStale)
	key.Operation = "listArticleEditorialReviews"
	read, err := s.ReadReviewOperation(ctx, key, "listArticleEditorialReviews", second.ContentID, uuid.Nil, 2)
	must(err)
	_, err = s.RevokePersonalKey(ctx, owner, issued.Key.ID, 1)
	must(err)
	want(s.FenceReviewRelease(ctx, read.Access), ErrEditorialCredentials)
}

func TestEditorialReviewProofTimeEquality(t *testing.T) {
	when := time.Unix(1800000000, 0).UTC()
	zone := when.In(time.FixedZone("database offset", 3600))
	a := EditorialReview{RequestedAt: when, DecidedAt: &when}
	b := EditorialReview{RequestedAt: zone, DecidedAt: &zone}
	if !sameEditorialReviewProof(a, b) {
		t.Fatal("equal instants denied")
	}
	b.State = "approved"
	if sameEditorialReviewProof(a, b) {
		t.Fatal("changed review state accepted")
	}
}
