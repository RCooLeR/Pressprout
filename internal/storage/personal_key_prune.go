package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// PrunePersonalKeyHistory is an explicit trusted worker operation. It only
// retires unusable credentials/removes aged metadata; it cannot issue a key.
func (s *Store) PrunePersonalKeyHistory(ctx context.Context, site uuid.UUID) (bool, error) {
	if site == uuid.Nil {
		return false, ErrInvalid
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		return false, err
	}
	more := false
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		more = false
		var initialized bool
		if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM site_api_key_admission WHERE site_id=? AND kind='issuance')"), s.id(site)).Scan(&initialized); err != nil {
			return err
		}
		if !initialized {
			return nil
		}
		if _, err := s.lockPersonalKeyAdmission(ctx, tx, site, "issuance"); err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		query := "SELECT k.key_id FROM site_api_keys k WHERE k.site_id=? AND ((k.revoked_at IS NOT NULL AND k.revoked_at<?) OR (k.revoked_at IS NULL AND (k.expires_at<=? OR EXISTS(SELECT 1 FROM site_users u WHERE u.site_id=k.site_id AND u.user_id=k.owner_id AND (u.username IS NULL OR u.erased_at IS NOT NULL OR u.credential_version<>k.credential_version))"
		args := []any{s.id(site), now.Add(-PersonalKeyRetention), now}
		if epoch == uuid.Nil {
			query += " OR k.restore_epoch IS NOT NULL"
		} else {
			query += " OR k.restore_epoch IS NULL OR k.restore_epoch<>?"
			args = append(args, s.id(epoch))
		}
		query += "))) ORDER BY k.key_id LIMIT 64"
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, 64)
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
		records := make([]personalKeyRecord, 0, len(ids))
		for _, id := range ids {
			record, err := s.readPersonalKey(ctx, tx, site, id, " FOR UPDATE")
			if err != nil {
				return err
			}
			records = append(records, record)
		}
		recovery, err := s.lockRuntimeRecovery(ctx, tx)
		if err != nil {
			return err
		}
		if recovery.epoch != epoch {
			return ErrRestoreMaintenance
		}
		events := []PersonalKeyEvent{}
		for _, record := range records {
			if record.metadata.RevokedAt != nil {
				if record.metadata.RevokedAt.Before(now.Add(-PersonalKeyRetention)) {
					if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM site_api_keys WHERE site_id=? AND key_id=?"), s.id(site), s.id(record.metadata.ID)); err != nil {
						return err
					}
				}
				continue
			}
			var generation int64
			var username sql.NullString
			var erased sql.NullTime
			err := tx.QueryRowContext(ctx, s.bind("SELECT credential_version,username,erased_at FROM site_users WHERE site_id=? AND user_id=?"), s.id(site), s.id(record.metadata.OwnerID)).Scan(&generation, &username, &erased)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInvalid
			}
			if err != nil {
				return err
			}
			reason := ""
			eraseName := false
			switch {
			case !username.Valid || erased.Valid:
				reason = "owner_erased"
				eraseName = true
			case generation != record.credentialVersion:
				reason = "owner_changed"
			case record.epoch != epoch:
				reason = "restore"
			case !now.Before(record.policy.expires):
				reason = "expired"
			}
			if reason == "" {
				continue
			}
			if err := s.retirePersonalKey(ctx, tx, site, &record, reason, now, eraseName); err != nil {
				return err
			}
			events = append(events, personalKeyLifecycleEvent(uuid.Nil, record, "retired", reason))
		}
		if err := s.writePersonalKeyEvents(ctx, tx, site, "lifecycle", events); err != nil {
			return err
		}
		// Empty append does not normally acquire audit admission. Explicitly prune
		// both pools even on idle sites, retaining a hard bound if workers stop.
		for _, pool := range []string{"lifecycle", "request"} {
			backlog, err := s.prunePersonalKeyEventsTx(ctx, tx, site, pool, now)
			if err != nil {
				return err
			}
			more = more || backlog
		}
		more = more || len(ids) == 64
		return nil
	})
	return more, err
}

func (s *Store) prunePersonalKeyEventsTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, pool string, now time.Time) (bool, error) {
	// Only a site that has actually issued keys needs persistent admission rows.
	var exists bool
	if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM site_api_key_admission WHERE site_id=? AND kind=?)"), s.id(site), pool).Scan(&exists); err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}
	state, err := s.lockPersonalKeyAdmission(ctx, tx, site, pool)
	if err != nil {
		return false, err
	}
	rows, err := tx.QueryContext(ctx, s.bind("SELECT event_id FROM site_api_key_events WHERE site_id=? AND pool=? AND created_at<? ORDER BY created_at,event_id LIMIT 256 FOR UPDATE"), s.id(site), pool, now.Add(-PersonalKeyRetention))
	if err != nil {
		return false, err
	}
	ids := make([]uuid.UUID, 0, 256)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return false, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	if state.count < int64(len(ids)) {
		return false, ErrInvalid
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM site_api_key_events WHERE site_id=? AND event_id=?"), s.id(site), s.id(id)); err != nil {
			return false, err
		}
	}
	_, err = tx.ExecContext(ctx, s.bind("UPDATE site_api_key_admission SET event_count=?,updated_at=? WHERE site_id=? AND kind=?"), state.count-int64(len(ids)), now, s.id(site), pool)
	return len(ids) == 256, err
}
