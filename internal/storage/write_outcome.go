package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrWriteOutcomeUnknown means COMMIT or rollback was not acknowledged. A caller
// must reload state before retrying; this marker preserves the underlying cause.
var ErrWriteOutcomeUnknown = errors.New("write outcome unknown")

// runWriteWithoutCommitRetry retries only transaction-body conflicts after a
// confirmed rollback. It never replays a COMMIT error, even a retryable SQL code.
// Native callers of runWrite keep their existing behavior.
func (s *Store) runWriteWithoutCommitRetry(ctx context.Context, apply func(*sql.Tx) error) error {
	for attempt := 0; ; attempt++ {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return err
		}
		err = func() error {
			defer tx.Rollback()
			if hasIssuer(ctx) {
				defer s.clearIssuerProof(tx)
			}
			if applyErr := apply(tx); applyErr != nil {
				rollbackErr := tx.Rollback()
				if rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
					return fmt.Errorf("%w: %w", ErrWriteOutcomeUnknown, errors.Join(applyErr, rollbackErr))
				}
				return applyErr
			}
			if proofErr := s.proveIssuer(ctx, tx); proofErr != nil {
				rollbackErr := tx.Rollback()
				if rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
					return fmt.Errorf("%w: %w", ErrWriteOutcomeUnknown, errors.Join(proofErr, rollbackErr))
				}
				return proofErr
			}
			if commitErr := tx.Commit(); commitErr != nil {
				return fmt.Errorf("%w: %w", ErrWriteOutcomeUnknown, commitErr)
			}
			return nil
		}()
		if err == nil || errors.Is(err, ErrWriteOutcomeUnknown) {
			return err
		}
		if attempt < 2 && retryableConflict(err) && ctx.Err() == nil {
			continue
		}
		return err
	}
}
