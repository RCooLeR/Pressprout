package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
)

var navigationCommitAckLost = errors.New("navigation commit acknowledgement lost")

// The real engine commits first; only the acknowledgement presented to the
// caller is lost. This proves unknown output cannot cause an internal replay.
type navigationAckConnector struct {
	driver.Connector
	commits *atomic.Int32
}
type navigationAckConn struct {
	driver.Conn
	commits *atomic.Int32
}
type navigationAckTx struct {
	driver.Tx
	commits *atomic.Int32
}

func (c navigationAckConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return navigationAckConn{conn, c.commits}, nil
}
func (c navigationAckConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return navigationAckTx{tx, c.commits}, nil
}
func (tx navigationAckTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	tx.commits.Add(1)
	return navigationCommitAckLost
}

func TestNavigationUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	owner := analyticsOperationSession(t, s, contractSite, "navigation-ack-admin", UserGrant{Role: "admin"}, true)
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{connector, &commits})
	wrapped, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err = wrapped.db.Close(); err != nil {
		t.Fatal(err)
	}
	wrapped.db = db
	defer wrapped.Close()
	result, err := wrapped.WriteOperationNavigationMenu(ctx, OperationAuthority(owner), "en", "ack-lost", 0, []NavigationEntry{{Label: "Durable menu", URL: "/"}}, nil)
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || result.Release.Committed() || commits.Load() != 1 {
		t.Fatalf("uncertain menu commit changed classification or replayed: commits=%d err=%v", commits.Load(), err)
	}
	menu, err := s.NavigationMenu(ctx, contractSite, "en", "ack-lost")
	if err != nil {
		t.Fatal(err)
	}
	if menu.Version != 1 || len(menu.Entries) != 1 || menu.Entries[0].Label != "Durable menu" {
		t.Fatal("ack loss did not retain exactly one durable menu")
	}
	var audits int
	err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM navigation_menu_audit WHERE site_id=? AND locale=? AND menu_key=?"), s.id(contractSite), "en", "ack-lost").Scan(&audits)
	if err != nil || audits != 1 {
		t.Fatalf("lost ack duplicated native audit: count=%d err=%v", audits, err)
	}
	stale, err := s.WriteOperationNavigationMenu(ctx, OperationAuthority(owner), "en", "ack-lost", 0, []NavigationEntry{{Label: "Retry", URL: "/"}}, nil)
	if err != nil || !stale.Conflict || stale.Menu.Version != 1 || stale.Release.Committed() {
		t.Fatal("old precondition replayed unknown write", err)
	}
}
