package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
)

func TestConsentUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	owner := analyticsOperationSession(t, s, contractSite, "consent-ack-admin", UserGrant{Role: "admin"}, true)
	setting, _, err := s.ConsentPolicy(ctx, contractSite)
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
	result, err := wrapped.WriteOperationConsent(ctx, OperationAuthority(owner), 0, setting)
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || result.Release.Committed() || commits.Load() != 1 {
		t.Fatalf("unexpected lost-ack result: %v commits=%d", err, commits.Load())
	}
	current, policy, err := s.ConsentPolicy(ctx, contractSite)
	if err != nil || current.Version != 1 || policy.Version != 3 {
		t.Fatalf("lost-ack write was not committed once: %v", err)
	}
	policies, err := s.ConsentPolicies(ctx, contractSite)
	if err != nil || len(policies) != 1 {
		t.Fatalf("unexpected snapshots: %d %v", len(policies), err)
	}
	stale, err := s.WriteOperationConsent(ctx, OperationAuthority(owner), 0, setting)
	if err != nil || !stale.Conflict || stale.Setting.Version != 1 || stale.Release.Committed() {
		t.Fatalf("stale replay accepted: %v", err)
	}
	first, err := s.WriteOperationConsent(ctx, OperationAuthority(owner), 1, setting)
	if err != nil || first.Conflict {
		t.Fatalf("first known write: %v", err)
	}
	second, err := s.WriteOperationConsent(ctx, OperationAuthority(owner), 2, setting)
	if err != nil || second.Conflict {
		t.Fatalf("second known write: %v", err)
	}
	if first.Setting.Version != 2 || first.Policy.Version != 4 || second.Setting.Version != 3 || second.Policy.Version != 5 {
		t.Fatal("committed snapshot was replaced by later settings")
	}
	if err = s.FenceOperationRelease(ctx, first.Release); err != nil {
		t.Fatal(err)
	}
}
