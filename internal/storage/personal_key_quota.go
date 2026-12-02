package storage

import (
	"bytes"
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/google/uuid"
)

// The issuance mutex precedes the sorted union of candidate key locks.
// Cleanup never acquires another user, session or access-generation lock.
func (s *Store) cleanupPersonalKeysForAdmission(ctx context.Context, tx *sql.Tx, a EditorialAuthority, ownerVersion int64) ([]PersonalKeyEvent, error) {
	now := s.now().UTC().Truncate(time.Microsecond)
	ids := map[uuid.UUID]bool{}
	collect := func(query string, args ...any) error {
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids[id] = true
		}
		err = rows.Err()
		rows.Close()
		return err
	}
	if err := collect("SELECT key_id FROM site_api_keys WHERE site_id=? AND owner_id=? ORDER BY key_id LIMIT ?", s.id(a.SiteID), s.id(a.ActorID), PersonalKeyOwnerRetainedLimit+1); err != nil {
		return nil, err
	}
	if len(ids) > PersonalKeyOwnerRetainedLimit {
		return nil, ErrInvalid
	}
	if err := collect("SELECT key_id FROM site_api_keys WHERE site_id=? AND ((revoked_at IS NOT NULL AND revoked_at<?) OR (revoked_at IS NULL AND expires_at<=?)) ORDER BY key_id LIMIT 64", s.id(a.SiteID), now.Add(-PersonalKeyRetention), now); err != nil {
		return nil, err
	}
	ordered := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	slices.SortFunc(ordered, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	records := make([]personalKeyRecord, 0, len(ordered))
	for _, id := range ordered {
		record, err := s.readPersonalKey(ctx, tx, a.SiteID, id, " FOR UPDATE")
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	events := []PersonalKeyEvent{}
	for _, record := range records {
		if record.metadata.RevokedAt != nil {
			if record.metadata.RevokedAt.Before(now.Add(-PersonalKeyRetention)) {
				if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM site_api_keys WHERE site_id=? AND key_id=?"), s.id(a.SiteID), s.id(record.metadata.ID)); err != nil {
					return nil, err
				}
			}
			continue
		}
		reason := ""
		if !now.Before(record.policy.expires) {
			reason = "expired"
		} else if record.metadata.OwnerID == a.ActorID && record.credentialVersion != ownerVersion {
			reason = "owner_changed"
		} else if record.epoch != a.ExpectedEpoch {
			reason = "restore"
		}
		if reason == "" {
			continue
		}
		if err := s.retirePersonalKey(ctx, tx, a.SiteID, &record, reason, now, false); err != nil {
			return nil, err
		}
		events = append(events, personalKeyLifecycleEvent(uuid.Nil, record, "retired", reason))
	}
	return events, nil
}

func (s *Store) retirePersonalKey(ctx context.Context, tx *sql.Tx, site uuid.UUID, record *personalKeyRecord, reason string, now time.Time, eraseName bool) error {
	if !oneOfPersonalKeyReason(reason) {
		return ErrInvalid
	}
	if record.metadata.RevokedAt != nil && !eraseName {
		return nil
	}
	if now.Before(record.metadata.CreatedAt) {
		now = record.metadata.CreatedAt
	}
	version := record.metadata.Version
	if version < PersonalKeyMaxVersion {
		version++
	}
	name := record.metadata.Name
	if eraseName {
		name = ""
	}
	_, err := tx.ExecContext(ctx, s.bind("UPDATE site_api_keys SET secret_digest=NULL,key_version=?,name=?,updated_at=?,revoked_at=?,revoked_reason=? WHERE site_id=? AND key_id=?"), version, name, now, now, reason, s.id(site), s.id(record.metadata.ID))
	if err != nil {
		return err
	}
	record.digest = nil
	record.metadata.Version = version
	record.metadata.Name = name
	record.metadata.UpdatedAt = now
	record.metadata.RevokedAt = &now
	record.reason = reason
	return nil
}
