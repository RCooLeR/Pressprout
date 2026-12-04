package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
)

func TestMeasurementUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	owner := analyticsOperationSession(t, s, contractSite, "measurement-ack-admin", UserGrant{Role: "admin"}, true)
	var err error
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
	result, err := wrapped.WriteOperationMeasurement(ctx, OperationAuthority(owner), 0, true, "G-TEST")
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || result.Release.Committed() || commits.Load() != 1 {
		t.Fatalf("unexpected lost-ack result: %v commits=%d", err, commits.Load())
	}
	current, err := s.GetMeasurementSetting(ctx, contractSite)
	if err != nil || current.Version != 1 {
		t.Fatalf("lost-ack write was not committed once: %v", err)
	}
	policies, err := s.ConsentPolicies(ctx, contractSite)
	if err != nil || len(policies) != 1 {
		t.Fatalf("unexpected snapshots: %d %v", len(policies), err)
	}
	stale, err := s.WriteOperationMeasurement(ctx, OperationAuthority(owner), 0, true, "G-TEST")
	if err != nil || !stale.Conflict || stale.Setting.Version != 1 || stale.Release.Committed() {
		t.Fatalf("stale replay accepted: %v", err)
	}
	first, err := s.WriteOperationMeasurement(ctx, OperationAuthority(owner), 1, true, "G-FIRST")
	if err != nil || first.Conflict {
		t.Fatalf("first known write: %v", err)
	}
	second, err := s.WriteOperationMeasurement(ctx, OperationAuthority(owner), 2, false, "G-SECOND")
	if err != nil || second.Conflict {
		t.Fatalf("second known write: %v", err)
	}
	if first.Setting.Version != 2 || second.Setting.Version != 3 {
		t.Fatal("committed snapshot was replaced by later settings")
	}
	if err = s.FenceOperationRelease(ctx, first.Release); err != nil {
		t.Fatal(err)
	}
}
