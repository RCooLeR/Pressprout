package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"github.com/google/uuid"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFormPromotionUnknownCommitAndReplayContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	site, typ, field := uuid.New(), uuid.New(), uuid.New()
	owner := analyticsOperationSession(t, s, site, "promotion-ack", UserGrant{Role: "admin"}, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "ack", Label: "ACK", Fields: []FieldDefinition{{ID: field, Key: "count", Kind: "integer", Required: true}}}))
	version, err := s.SaveForm(ctx, site, 0, FormDefinition{Key: "ack", Title: "ACK", Locale: "en", TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{field}})
	must(err)
	submit := func() uuid.UUID {
		id := uuid.New()
		_, e := s.SubmitForm(ctx, site, "ack", version, id, map[uuid.UUID]string{field: "7"})
		must(e)
		return id
	}
	id := submit()
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = db
	defer wrapped.Close()
	input := PromoteFormSubmissionInput{Title: "One durable draft", Slug: "one-durable-draft"}
	result, err := wrapped.PromoteOperationFormSubmission(ctx, OperationAuthority(owner), "ack", id, input)
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || commits.Load() != 1 || result.ContentID != uuid.Nil {
		t.Fatalf("lost ACK internally replayed or disclosed ID: commits=%d err=%v", commits.Load(), err)
	}
	rec, err := s.ReviewFormSubmission(ctx, site, owner.ActorID, "ack", id)
	must(err)
	if rec.ContentID == nil {
		t.Fatal("real COMMIT did not link receipt")
	}
	durable := *rec.ContentID
	var count int
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM content_items WHERE site_id=?"), s.id(site)).Scan(&count))
	if count != 1 {
		t.Fatal("lost ACK duplicated draft")
	}
	replay, err := s.PromoteOperationFormSubmission(ctx, OperationAuthority(owner), "ack", id, PromoteFormSubmissionInput{Title: "Must not replace", Slug: "must-not-replace"})
	must(err)
	if replay.Created || replay.ContentID != durable {
		t.Fatal("same-receipt retry did not reuse identity")
	}
	draft, err := s.GetRevision(ctx, durable, typ, 1)
	must(err)
	if draft.Title != input.Title || draft.EditorID != owner.ActorID {
		t.Fatal("replay changed first revision or actor")
	}
	status, err := s.ContentStatus(ctx, site, durable)
	must(err)
	if status.Version != 1 || status.DraftRevision != 1 || status.PublishedRevision != nil {
		t.Fatal("replay appended or published")
	}
	concurrent := submit()
	var results [2]OperationFormPromotion
	var errs [2]error
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = s.PromoteOperationFormSubmission(ctx, OperationAuthority(owner), "ack", concurrent, PromoteFormSubmissionInput{Title: "Concurrent", Slug: "concurrent"})
		}(i)
	}
	close(start)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || results[0].ContentID == uuid.Nil || results[0].ContentID != results[1].ContentID || results[0].Created == results[1].Created {
		t.Fatalf("receipt-lock race: %+v %v", results, errs)
	}
	must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM content_items WHERE site_id=?"), s.id(site)).Scan(&count))
	if count != 2 {
		t.Fatal("concurrency made extra content")
	}
}
