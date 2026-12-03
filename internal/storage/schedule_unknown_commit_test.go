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

func TestScheduleUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	owner := analyticsOperationSession(t, s, contractSite, "schedule-ack-owner", UserGrant{Role: "admin"}, true)
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "schedule", Key: "article", Label: "Article"}); err != nil {
		t.Fatal(err)
	}
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: uuid.New(), OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Title: "Ack", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	wrapped, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err = wrapped.db.Close(); err != nil {
		t.Fatal(err)
	}
	wrapped.db = db
	defer wrapped.Close()
	input := ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{ExpectedVersion: draft.Version}, HostID: contractHost, Revision: draft.Revision, Path: "/en/schedule-ack", Visibility: "private"}, DueAt: time.Now().Add(time.Hour), Timezone: "UTC"}
	result, err := wrapped.WriteScheduleOperation(ctx, OperationAuthority(owner), "schedule", draft.ContentID, input, 0)
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || commits.Load() != 1 || result.Schedule.ID != uuid.Nil {
		t.Fatalf("unknown commit replayed or leaked receipt: %v", err)
	}
	persisted, err := s.PublicationSchedule(ctx, contractSite, draft.ContentID)
	if err != nil || persisted.Generation != 1 {
		t.Fatal("durable schedule missing", err)
	}
	if _, err = s.WriteScheduleOperation(ctx, OperationAuthority(owner), "schedule", draft.ContentID, input, 0); !errors.Is(err, ErrConflict) {
		t.Fatal("stale retry did not conflict", err)
	}
}
