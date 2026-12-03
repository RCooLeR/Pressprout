package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

func TestPublicationUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	owner := analyticsOperationSession(t, s, contractSite, "publication-ack-admin", UserGrant{Role: "admin"}, true)
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "publication", Key: "article", Label: "Article"}); err != nil {
		t.Fatal(err)
	}
	draft, err := s.CreateEditorialDraft(ctx, OperationAuthority(owner), EditorialDraftCreation{TypeID: contractType, Locale: "en", EditorialDraftChange: EditorialDraftChange{Title: "Uncertain publication", Body: []byte(`[]`)}})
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
	in := PublicationOperationInput{ContentID: draft.Status.ContentID, ExpectedVersion: 1, HostID: contractHost, Revision: 1, Path: "/en/uncertain-publication", Visibility: "private"}
	result, err := wrapped.WritePublicationOperation(ctx, OperationAuthority(owner), "publish", in)
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || commits.Load() != 1 || result.EventID != (uuid.UUID{}) {
		t.Fatalf("publication commit outcome or replay changed: commits=%d err=%v", commits.Load(), err)
	}
	state, err := s.ContentStatus(ctx, contractSite, draft.Status.ContentID)
	if err != nil || state.Version != 2 || state.PublishedRevision == nil {
		t.Fatal("ack loss did not retain committed publication", err)
	}
	var audits int
	err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM audit_entries WHERE site_id=? AND content_id=? AND action='content.published'"), s.id(contractSite), s.id(draft.Status.ContentID)).Scan(&audits)
	if err != nil || audits != 1 {
		t.Fatal("publication was replayed", err)
	}
	_, err = s.WritePublicationOperation(ctx, OperationAuthority(owner), "publish", in)
	if !errors.Is(err, ErrConflict) {
		t.Fatal("stale retry did not conflict", err)
	}
}
