package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
)

func TestRoleUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	owner := analyticsOperationSession(t, s, contractSite, "role-ack-admin", UserGrant{Role: "admin"}, true)
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var commits atomic.Int32
	wrapped, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err = wrapped.db.Close(); err != nil {
		t.Fatal(err)
	}
	wrapped.db = sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	defer wrapped.Close()
	result, err := wrapped.WriteOperationRole(ctx, OperationAuthority(owner), "createManagedUserRole", "custom:ack", "Acknowledged", []string{"content.read_draft"}, 0)
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || result.Release.Committed() || commits.Load() != 1 {
		t.Fatalf("unknown role commit changed classification or replayed: commits=%d err=%v", commits.Load(), err)
	}
	roles, err := s.SiteRoles(ctx, contractSite, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, r := range roles {
		if r.ID == "custom:ack" && r.Version == 1 {
			count++
		}
	}
	if count != 1 {
		t.Fatal("lost acknowledgement did not leave exactly one role")
	}
	var audits int
	err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM site_account_audit WHERE site_id=? AND role_id=? AND action=?"), s.id(contractSite), "custom:ack", AuditRoleCreated).Scan(&audits)
	if err != nil || audits != 1 {
		t.Fatalf("role audit count=%d err=%v", audits, err)
	}
}
