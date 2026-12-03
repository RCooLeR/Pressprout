package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

type outcomeDriver struct {
	commitErr, rollbackErr error
	commits, rollbacks     *int
}
type outcomeConn struct{ state outcomeDriver }
type outcomeTx struct{ state outcomeDriver }

func (d outcomeDriver) Open(string) (driver.Conn, error)                           { return outcomeConn{d}, nil }
func (c outcomeConn) Prepare(string) (driver.Stmt, error)                          { return nil, errors.New("unused") }
func (c outcomeConn) Close() error                                                 { return nil }
func (c outcomeConn) Begin() (driver.Tx, error)                                    { return outcomeTx{c.state}, nil }
func (c outcomeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) { return c.Begin() }
func (tx outcomeTx) Commit() error                                                 { *tx.state.commits++; return tx.state.commitErr }
func (tx outcomeTx) Rollback() error                                               { *tx.state.rollbacks++; return tx.state.rollbackErr }

func TestWriteOutcomeNoCommitRetry(t *testing.T) {
	network := errors.New("commit acknowledgement lost")
	rollback := errors.New("rollback acknowledgement lost")
	conflict := &pgconn.PgError{Code: "40001"}
	for _, tc := range []struct {
		name                   string
		body, commit, rollback error
		attempts, commits      int
		unknown                bool
	}{
		{name: "commit acknowledgement", commit: network, attempts: 1, commits: 1, unknown: true},
		{name: "commit SQL conflict", commit: conflict, attempts: 1, commits: 1, unknown: true},
		{name: "confirmed body conflict", body: conflict, attempts: 3},
		{name: "unconfirmed rollback", body: conflict, rollback: rollback, attempts: 1, unknown: true},
		{name: "credential rollback", body: ErrEditorialCredentials, attempts: 1},
		{name: "validation rollback", body: ErrInvalid, attempts: 1},
		{name: "success", attempts: 1, commits: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commits, rollbacks := 0, 0
			name := "write-outcome-" + uuid.NewString()
			sql.Register(name, outcomeDriver{tc.commit, tc.rollback, &commits, &rollbacks})
			db, err := sql.Open(name, "")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			s := &Store{db: db}
			applied := 0
			err = s.runWriteWithoutCommitRetry(t.Context(), func(*sql.Tx) error { applied++; return tc.body })
			if applied != tc.attempts || commits != tc.commits || errors.Is(err, ErrWriteOutcomeUnknown) != tc.unknown {
				t.Fatalf("calls=%d commits=%d unknown=%t err=%v", applied, commits, errors.Is(err, ErrWriteOutcomeUnknown), err)
			}
			for _, cause := range []error{tc.body, tc.commit, tc.rollback} {
				if cause != nil && !errors.Is(err, cause) {
					t.Fatal("write outcome lost cause", cause, err)
				}
			}
			if tc.body != nil && rollbacks != applied {
				t.Fatal("body error was not rolled back")
			}
		})
	}
}
