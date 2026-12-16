package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestOutboxContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if err = store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "outboxarticle", Label: "Outbox article"}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
		ContentID: contractContent, OwnerID: contractActor, EditorID: contractActor, Locale: "en",
		Title: "Outbox fixture", Slug: "outbox", Body: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	input := PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: contractContent, ActorID: contractActor, ExpectedVersion: draft.Version},
		HostID:            contractHost, Revision: draft.Revision, Path: "/en/outbox", Visibility: "public",
	}
	published, eventID, err := store.PublishWithEvent(ctx, input)
	if err != nil || eventID == uuid.Nil {
		t.Fatalf("publish returned event %s, %v", eventID, err)
	}
	status, err := second.PublicationEventStatus(ctx, contractSite, eventID, "")
	if err != nil || status.EventID != eventID || status.EventName != "content.published" || status.ContentID != draft.ContentID ||
		status.Revision != published.Revision || status.PublicationGeneration != published.Generation ||
		!status.OccurredAt.Equal(published.UpdatedAt) || status.Deliveries == nil || len(status.Deliveries) != 0 || status.NextAfter != "" {
		t.Fatalf("new event status %+v, %v", status, err)
	}
	if _, err := store.PublicationEventStatus(ctx, uuid.New(), eventID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("event crossed site boundary: %v", err)
	}
	for _, after := range []string{"UPPER", "fixture..consumer", "fixture ", strings.Repeat("a", 65)} {
		if _, err := store.PublicationEventStatus(ctx, contractSite, eventID, after); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid cursor %q returned %v", after, err)
		}
	}
	if _, id, err := store.PublishWithEvent(ctx, input); !errors.Is(err, ErrConflict) || id != uuid.Nil {
		t.Fatalf("stale publish returned event %s, %v", id, err)
	}
	type result struct {
		claim OutboxDelivery
		err   error
	}
	start, results := make(chan struct{}), make(chan result, 2)
	for _, worker := range []*Store{store, second} {
		go func() {
			<-start
			claim, err := worker.ClaimOutboxDelivery(ctx, contractSite, uuid.New(), PublicationJournalConsumer)
			results <- result{claim, err}
		}()
	}
	close(start)
	var abandoned OutboxDelivery
	for range 2 {
		got := <-results
		if errors.Is(got.err, ErrNotFound) {
			continue
		}
		if got.err != nil || got.claim.State != "leased" || got.claim.Attempts != 1 || abandoned.EventID != uuid.Nil {
			t.Fatalf("initial lease result %+v, %v", got.claim, got.err)
		}
		abandoned = got.claim
	}
	if abandoned.EventID != eventID {
		t.Fatalf("worker claimed %s, want %s", abandoned.EventID, eventID)
	}
	if _, err = second.ClaimOutboxDelivery(ctx, contractSite, uuid.New(), PublicationJournalConsumer); !errors.Is(err, ErrNotFound) {
		t.Fatalf("worker claimed a live lease: %v", err)
	}
	if _, err = second.OutboxDeliveryStatus(ctx, uuid.New(), abandoned.EventID, PublicationJournalConsumer); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delivery crossed site boundary: %v", err)
	}
	expireOutboxFixture(t, ctx, store, abandoned)
	if _, err = store.JournalOutboxDelivery(ctx, abandoned); !errors.Is(err, ErrConflict) {
		t.Fatalf("an expired worker recorded an event: %v", err)
	}
	recovered, err := second.ClaimOutboxDelivery(ctx, contractSite, uuid.New(), PublicationJournalConsumer)
	if err != nil || recovered.EventID != abandoned.EventID || recovered.Attempts != 2 ||
		recovered.LeaseOwner == abandoned.LeaseOwner || recovered.LeaseToken == abandoned.LeaseToken {
		t.Fatalf("recovering expired lease returned %+v, %v", recovered, err)
	}
	if _, err = store.JournalOutboxDelivery(ctx, abandoned); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale worker completed a reclaimed lease: %v", err)
	}
	finished, err := second.JournalOutboxDelivery(ctx, recovered)
	if err != nil || finished.State != "completed" || finished.LeaseToken != uuid.Nil {
		t.Fatalf("journal completion returned %+v, %v", finished, err)
	}
	if _, err = second.JournalOutboxDelivery(ctx, recovered); !errors.Is(err, ErrConflict) {
		t.Fatalf("already-completed lease ran twice: %v", err)
	}
	journal, err := store.PublicationJournal(ctx, contractSite, 10)
	if err != nil || len(journal) != 1 || journal[0].EventID != abandoned.EventID || journal[0].Name != "content.published" ||
		journal[0].PublicationGeneration != published.Generation {
		t.Fatalf("unexpected journal: %+v, %v", journal, err)
	}
	if _, err = store.ReplayOutboxDelivery(ctx, contractSite, abandoned.EventID, PublicationJournalConsumer); !errors.Is(err, ErrConflict) {
		t.Fatalf("completed work should not be replayable: %v", err)
	}

	const independent = "secondary-fixture"
	workerID := uuid.New()
	for attempt := 1; attempt <= outboxMaxAttempts; attempt++ {
		claim, err := store.ClaimOutboxDelivery(ctx, contractSite, workerID, independent)
		if err != nil || claim.EventID != abandoned.EventID || claim.Attempts != attempt {
			t.Fatalf("independent consumer attempt %d returned %+v, %v", attempt, claim, err)
		}
		if attempt == outboxMaxAttempts {
			expireOutboxFixture(t, ctx, store, claim)
			break
		}
		retry, err := second.FailOutboxDelivery(ctx, claim, "fixture_failure")
		if err != nil || retry.State != "ready" || retry.LeaseToken != uuid.Nil || retry.FailureReason != "fixture_failure" {
			t.Fatalf("retry returned %+v, %v", retry, err)
		}
		if _, err = second.ClaimOutboxDelivery(ctx, contractSite, workerID, independent); !errors.Is(err, ErrNotFound) {
			t.Fatalf("worker bypassed durable backoff: %v", err)
		}
		expireOutboxFixture(t, ctx, store, retry)
	}
	failed, err := second.ClaimOutboxDelivery(ctx, contractSite, workerID, independent)
	if err != nil || failed.State != "failed" || failed.FailureReason != "lease_exhausted" || failed.Attempts != outboxMaxAttempts {
		t.Fatalf("exhausted delivery returned %+v, %v", failed, err)
	}
	status, err = store.PublicationEventStatus(ctx, contractSite, eventID, "")
	if err != nil || len(status.Deliveries) != 2 ||
		status.Deliveries[0] != (PublicationEventDelivery{Consumer: finished.Consumer, State: finished.State, Attempts: finished.Attempts, AvailableAt: finished.AvailableAt}) ||
		status.Deliveries[1] != (PublicationEventDelivery{Consumer: failed.Consumer, State: failed.State, Attempts: failed.Attempts, AvailableAt: failed.AvailableAt, FailureReason: failed.FailureReason}) {
		t.Fatalf("completed and failed event status %+v, %v", status, err)
	}
	replay, err := store.ReplayOutboxDelivery(ctx, contractSite, abandoned.EventID, independent)
	if err != nil || replay.State != "ready" || replay.Attempts != 0 || replay.FailureReason != "" {
		t.Fatalf("replay returned %+v, %v", replay, err)
	}
	claimedAgain, err := second.ClaimOutboxDelivery(ctx, contractSite, workerID, independent)
	if err != nil || claimedAgain.Attempts != 1 || claimedAgain.EventID != abandoned.EventID {
		t.Fatalf("replayed delivery could not be claimed: %+v, %v", claimedAgain, err)
	}
	checkPublicationEventPages(t, ctx, store, second, eventID)
	checkPublicationWithdrawalEvents(t, ctx, store, second, engine, dsn, input, published.Generation)
	checkPublicationJournalPages(t, ctx, store, journal[0])
}

func checkPublicationJournalPages(t *testing.T, ctx context.Context, store *Store, original JournalEntry) {
	t.Helper()
	copyEvent := store.bind(`INSERT INTO outbox (event_id,event_name,event_version,site_id,content_id,revision,publication_generation,payload,created_at)
		SELECT ?,event_name,?,site_id,content_id,revision,publication_generation,payload,created_at FROM outbox WHERE event_id=?`)
	record := store.bind("INSERT INTO publication_event_journal(site_id,event_id,recorded_at) VALUES (?,?,?)")
	insert := func(version int, at time.Time) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if _, err := store.db.ExecContext(ctx, copyEvent, store.id(id), version, store.id(original.EventID)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.ExecContext(ctx, record, store.id(contractSite), store.id(id), at); err != nil {
			t.Fatal(err)
		}
		return id
	}
	want := map[uuid.UUID]bool{original.EventID: true}
	for i := range 100 {
		want[insert(i+2, original.RecordedAt)] = true
	}
	first, err := store.PublicationJournal(ctx, contractSite, 100)
	if err != nil || len(first) != 100 {
		t.Fatalf("first journal page has %d entries, %v", len(first), err)
	}
	insert(102, original.RecordedAt.Add(time.Second))
	last := first[len(first)-1]
	after := last.RecordedAt.Format(time.RFC3339Nano) + "," + last.EventID.String()
	second, err := store.PublicationJournalAfter(ctx, contractSite, after, 100)
	if err != nil || len(second) != 1 {
		t.Fatalf("second journal page has %d entries, %v", len(second), err)
	}
	for _, entry := range append(first, second...) {
		if !want[entry.EventID] {
			t.Fatalf("unexpected or repeated journal event %s", entry.EventID)
		}
		delete(want, entry.EventID)
	}
}

func checkPublicationEventPages(t *testing.T, ctx context.Context, store, reader *Store, eventID uuid.UUID) {
	t.Helper()
	// Create two full pages followed by a partial page. Punctuation in
	// these names sorts differently under locale-dependent collations.
	consumers := []string{"page-fixture", "page.fixture", "page_fixture"}
	for i := range 64 {
		consumers = append(consumers, fmt.Sprintf("status.fixture%02d", i))
	}
	for _, consumer := range consumers {
		claim, err := store.ClaimPublicationOutboxDelivery(ctx, contractSite, uuid.New(), consumer)
		if err != nil || claim.EventID != eventID {
			t.Fatalf("claim for %q returned %+v, %v", consumer, claim, err)
		}
	}
	expected := append([]string{PublicationJournalConsumer, "secondary-fixture"}, consumers...)
	slices.Sort(expected)
	after := ""
	for offset := 0; offset < len(expected); offset += publicationEventDeliveryPageSize {
		status, err := reader.PublicationEventStatus(ctx, contractSite, eventID, after)
		end := min(offset+publicationEventDeliveryPageSize, len(expected))
		if err != nil || len(status.Deliveries) != end-offset {
			t.Fatalf("page after %q returned %+v, %v", after, status, err)
		}
		for i, delivery := range status.Deliveries {
			if delivery.Consumer != expected[offset+i] {
				t.Fatalf("delivery %d = %q, want %q", offset+i, delivery.Consumer, expected[offset+i])
			}
		}
		after = ""
		if end < len(expected) {
			after = expected[end-1]
		}
		if status.NextAfter != after {
			t.Fatalf("page after offset %d has cursor %q, want %q", offset, status.NextAfter, after)
		}
	}
}

func checkPublicationWithdrawalEvents(t *testing.T, ctx context.Context, store, reader *Store, engine Engine, dsn string, input PublishInput, generation int64) {
	t.Helper()
	change := input.PublicationChange
	change.ExpectedVersion++
	eventID, err := store.UnpublishWithEvent(ctx, change)
	if err != nil || eventID == uuid.Nil {
		t.Fatalf("unpublish returned event %s, %v", eventID, err)
	}
	status, err := reader.PublicationEventStatus(ctx, contractSite, eventID, "")
	if err != nil || status.EventName != "content.unpublished" || status.Revision != input.Revision || status.PublicationGeneration != generation+1 ||
		status.Deliveries == nil || len(status.Deliveries) != 0 {
		t.Fatalf("unpublish event status %+v, %v", status, err)
	}
	const projection = "library.resource-tools.project"
	for _, consumer := range []string{projection, PublicationJournalConsumer} {
		if _, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO outbox_deliveries(site_id,event_id,consumer,state,attempts,available_at,failure_reason)
 VALUES (?,?,?,'failed',5,?,'fixture')`), store.id(contractSite), store.id(eventID), consumer, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	after := ""
	for _, consumer := range []string{projection, PublicationJournalConsumer} {
		page, err := reader.FailedOutboxDeliveries(ctx, contractSite, after, 1)
		if err != nil || len(page.Deliveries) != 1 || page.Deliveries[0] != (OutboxFailure{EventID: eventID, Consumer: consumer, Attempts: 5, FailureReason: "fixture"}) || (page.NextAfter != "") != (consumer == projection) {
			t.Fatalf("failure page %+v, %v", page, err)
		}
		failure := page.Deliveries[0]
		var replay OutboxDelivery
		if failure.Consumer == PublicationJournalConsumer {
			replay, err = store.ReplayOutboxDelivery(ctx, contractSite, failure.EventID, failure.Consumer)
		} else {
			replay, err = store.ReplayOwnedOutboxDelivery(ctx, "library.resource-tools", contractSite, failure.EventID, failure.Consumer)
		}
		if err != nil || replay.State != "ready" {
			t.Fatalf("failure replay %+v, %v", replay, err)
		}
		after = page.NextAfter
	}
	change.ExpectedVersion++
	if id, err := store.UnpublishWithEvent(ctx, change); !errors.Is(err, ErrNotFound) || id != uuid.Nil {
		t.Fatalf("unpublish without projection returned event %s, %v", id, err)
	}
	draftTrash, id, err := store.TrashWithEvent(ctx, change)
	if err != nil || !draftTrash.Trashed || id != uuid.Nil {
		t.Fatalf("trash without projection returned %+v, event %s, %v", draftTrash, id, err)
	}
	change.ExpectedVersion = draftTrash.Version
	restored, err := store.RestoreTrash(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	input.ExpectedVersion = restored.Version
	republished, _, err := store.PublishWithEvent(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	change.ExpectedVersion = restored.Version + 1

	// Trashing records the withdrawal event before writing its final audit.
	// Fail that audit ID to exercise a rollback after the outbox insert.
	rolledBackEventID := uuid.New()
	injected := errors.New("fixture failure after event insert")
	attemptIDs := 0
	failing, err := Open(ctx, engine, dsn, WithIDSource(func() (uuid.UUID, error) {
		attemptIDs++
		switch attemptIDs {
		case 2:
			return rolledBackEventID, nil
		case 3:
			return uuid.Nil, injected
		default:
			return uuid.NewV7()
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = failing.Close() })
	if _, id, err := failing.TrashWithEvent(ctx, change); !errors.Is(err, injected) || id != uuid.Nil {
		t.Fatalf("rolled-back trash returned event %s, %v", id, err)
	}
	if _, err = reader.PublicationEventStatus(ctx, contractSite, rolledBackEventID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rolled-back event is visible: %v", err)
	}
	retriedEventID := uuid.New()
	attemptIDs = 0
	// Inject one retryable rollback, then allow the subsequent transaction
	// to commit with a different event ID.
	failing.newID = func() (uuid.UUID, error) {
		attemptIDs++
		switch attemptIDs {
		case 2:
			return retriedEventID, nil
		case 3:
			if engine == PostgreSQL {
				return uuid.Nil, &pgconn.PgError{Code: "40001"}
			}
			return uuid.Nil, &mysql.MySQLError{Number: 1213}
		default:
			return uuid.NewV7()
		}
	}
	trashed, id, err := failing.TrashWithEvent(ctx, change)
	if err != nil || !trashed.Trashed || id == uuid.Nil || id == retriedEventID || attemptIDs != 6 {
		t.Fatalf("retried trash returned %+v, event %s after %d IDs, %v", trashed, id, attemptIDs, err)
	}
	status, err = reader.PublicationEventStatus(ctx, contractSite, id, "")
	if err != nil || status.EventName != "content.unpublished" || status.Revision != republished.Revision ||
		status.PublicationGeneration != trashed.Generation || status.ContentID != republished.ContentID {
		t.Fatalf("trash withdrawal event status %+v, %v", status, err)
	}
	if _, err = reader.PublicationEventStatus(ctx, contractSite, retriedEventID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("retried event is visible: %v", err)
	}
}

func expireOutboxFixture(t *testing.T, ctx context.Context, store *Store, d OutboxDelivery) {
	t.Helper()
	past := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE outbox_deliveries SET available_at=?
		WHERE site_id=? AND consumer=? AND event_id=?`), past, store.id(d.SiteID), d.Consumer, store.id(d.EventID)); err != nil {
		t.Fatal(err)
	}
}
