package storage

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

// LookupRemoteMCPOperation prepares an agent connection's authority for one
// operation. It authorizes nothing: each operation locks the connection again.
func (s *Store) LookupRemoteMCPOperation(ctx context.Context, a RemoteMCPAuthority, operation string) (OperationAuthority, error) {
	set, err := s.RemoteMCPSitePermissions(ctx, a)
	if err != nil {
		return OperationAuthority{}, remoteMCPEditorialError(err)
	}
	if !set.Has(operation) {
		return OperationAuthority{}, ErrEditorialCredentials
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		return OperationAuthority{}, err
	}
	return OperationAuthority{Kind: EditorialOAuth, SiteID: a.SiteID, ExpectedEpoch: epoch, Operation: operation, OAuth: a}, nil
}

// remoteMCPGrantShape selects a shared-article grant only when exactly one row
// matches. Site is part of every identity; equal UUIDs in different sites do
// not alias.
func (s *Store) remoteMCPGrantShape(ctx context.Context, q revisionReader, site uuid.UUID, column string, value any) (int, error) {
	if column != "grant_id" && column != "code_digest" && column != "token_digest" {
		return 0, ErrInvalid
	}
	var count int
	if err := q.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM remote_mcp_grants WHERE site_id=? AND "+column+"=?"), s.id(site), value).Scan(&count); err != nil {
		return 0, err
	}
	if count != 1 {
		return 0, ErrNotFound
	}
	return remoteMCPLegacyGrantFormat, nil
}

// admitRemoteMCPGrant reclaims a bounded batch of expired shared-article
// grants, then applies the site quota.
func (s *Store) admitRemoteMCPGrant(ctx context.Context, tx *sql.Tx, site uuid.UUID, now time.Time) error {
	rows, err := tx.QueryContext(ctx, s.bind("SELECT grant_id FROM remote_mcp_grants WHERE site_id=? AND expires_at<=? ORDER BY expires_at,grant_id LIMIT 32"), s.id(site), now)
	if err != nil {
		return err
	}
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM remote_mcp_grants WHERE site_id=? AND grant_id=? AND expires_at<=?"), s.id(site), s.id(id), now); err != nil {
			return err
		}
	}
	var count int
	if err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM remote_mcp_grants WHERE site_id=?"), s.id(site)).Scan(&count); err != nil {
		return err
	}
	if count >= remoteMCPGrantLimit {
		return ErrConflict
	}
	return nil
}

func (s *Store) remoteMCPIdentityUnused(ctx context.Context, tx *sql.Tx, site, id uuid.UUID, code [32]byte) error {
	var used bool
	if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM remote_mcp_grants WHERE site_id=? AND (grant_id=? OR code_digest=?))"), s.id(site), s.id(id), code[:]).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrConflict
	}
	return nil
}

func (s *Store) remoteMCPTokenUnused(ctx context.Context, tx *sql.Tx, site uuid.UUID, token [32]byte) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM remote_mcp_grants WHERE site_id=? AND token_digest=?)"), s.id(site), token[:]).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrConflict
	}
	return nil
}

func minRemoteDeadline(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func sameRemoteMCPDigest(a, b []byte) bool {
	return len(a) == 32 && len(b) == 32 && subtle.ConstantTimeCompare(a, b) == 1
}

// remoteMCPSiteProof is the request-local proof of an agent connection behind
// a site operation.
type remoteMCPSiteProof struct{ grant agentGrant }
