package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

const FederatedAttemptLifetime = 5 * time.Minute

// BeginFederatedAttempt stores only a browser credential's digest. All serving
// replicas can finish the flow without access to its PKCE verifier or nonce.
func (s *Store) BeginFederatedAttempt(ctx context.Context, site uuid.UUID, digest [32]byte) error {
	if site == uuid.Nil || digest == ([32]byte{}) {
		return ErrInvalid
	}
	now := s.now().UTC()
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM federated_attempts WHERE site_id=? AND expires_at<=?"), s.id(site), now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.bind("INSERT INTO federated_attempts(site_id,attempt_digest,expires_at) VALUES (?,?,?)"),
			s.id(site), digest[:], now.Add(FederatedAttemptLifetime))
		return err
	})
}

// ConsumeFederatedAttempt admits one callback, including when two replicas
// receive the same browser credential at the same time.
func (s *Store) ConsumeFederatedAttempt(ctx context.Context, site uuid.UUID, digest [32]byte) (bool, error) {
	if site == uuid.Nil || digest == ([32]byte{}) {
		return false, ErrInvalid
	}
	res, err := s.db.ExecContext(ctx, s.bind("DELETE FROM federated_attempts WHERE site_id=? AND attempt_digest=? AND expires_at>?"), s.id(site), digest[:], s.now().UTC())
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	return count == 1, err
}
