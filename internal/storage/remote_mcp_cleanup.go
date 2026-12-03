package storage

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
)

// A single oldest-first budget covers pending, article and operation grants.
// Small cleanup calls cannot permanently starve a later table.
func (s *Store) cleanupRemoteMCPExpirations(ctx context.Context, tx *sql.Tx, site uuid.UUID, limit int) (int, error) {
	if err := s.verifyRemoteMCPCrossShapes(ctx, tx, &site); err != nil {
		return 0, err
	}
	now := s.now().UTC()
	rows, err := tx.QueryContext(ctx, s.bind("SELECT 0 AS kind,pending_id AS item_id,expires_at FROM remote_mcp_pending WHERE site_id=? AND expires_at<=? UNION ALL SELECT 1 AS kind,grant_id AS item_id,expires_at FROM remote_mcp_grants WHERE site_id=? AND expires_at<=? UNION ALL SELECT 4 AS kind,grant_id AS item_id,expires_at FROM remote_mcp_site_grants WHERE site_id=? AND expires_at<=? ORDER BY expires_at,kind,item_id LIMIT ?"), s.id(site), now, s.id(site), now, s.id(site), now, limit)
	if err != nil {
		return 0, err
	}
	type target struct {
		kind   int
		id     uuid.UUID
		expiry sql.NullTime
	}
	targets := []target{}
	for rows.Next() {
		var item target
		if err := rows.Scan(&item.kind, &item.id, &item.expiry); err != nil {
			rows.Close()
			return 0, err
		}
		targets = append(targets, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, item := range targets {
		table, column := "", ""
		switch item.kind {
		case 0:
			table, column = "remote_mcp_pending", "pending_id"
		case 1:
			table, column = "remote_mcp_grants", "grant_id"
		case 4:
			table, column = "remote_mcp_site_grants", "grant_id"
		default:
			return 0, ErrInvalid
		}
		result, err := tx.ExecContext(ctx, s.bind("DELETE FROM "+table+" WHERE site_id=? AND "+column+"=? AND expires_at<=?"), s.id(site), s.id(item.id), now)
		if err != nil {
			return 0, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		removed += int(n)
	}
	return removed, nil
}
