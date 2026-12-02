package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Restore permits five minutes of host-clock skew for past metadata. Expiry
// intentionally lies in the future and retains the separate lifetime contract.
const personalKeyRestoreClockSkew = 5 * time.Minute

func portablePersonalKeyTime(value time.Time) bool {
	year := value.UTC().Year()
	return !value.IsZero() && year >= 1000 && year <= 9999
}
func pastPersonalKeyTime(value, now time.Time) bool {
	return portablePersonalKeyTime(value) && !value.After(now.Add(personalKeyRestoreClockSkew))
}
func (r personalKeyRecord) validRestoreTimes(now time.Time) bool {
	if !pastPersonalKeyTime(r.metadata.CreatedAt, now) || !pastPersonalKeyTime(r.metadata.UpdatedAt, now) || !portablePersonalKeyTime(r.policy.expires) {
		return false
	}
	for _, value := range []*time.Time{r.metadata.RevokedAt, r.metadata.LastUsedAt} {
		if value != nil && !pastPersonalKeyTime(*value, now) {
			return false
		}
	}
	return true
}

// VerifyPersonalKeys reads bounded pages and closes every cursor before policy
// hydration. It runs before restore disarm, so scrubbing cannot hide corruption.
func (s *Store) VerifyPersonalKeys(ctx context.Context) error {
	verificationTime := s.now().UTC()
	var bad bool
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM site_api_keys WHERE site_id=? OR key_id=? OR owner_id=? OR created_by<>owner_id)"), s.id(uuid.Nil), s.id(uuid.Nil), s.id(uuid.Nil)).Scan(&bad); err != nil {
		return err
	}
	if bad {
		return ErrInvalid
	}
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM site_api_key_operations o WHERE NOT EXISTS(SELECT 1 FROM site_api_keys k WHERE k.site_id=o.site_id AND k.key_id=o.key_id))").Scan(&bad); err != nil {
		return err
	}
	if bad {
		return ErrInvalid
	}
	var afterSite, afterKey, currentSite uuid.UUID
	owners := map[uuid.UUID][2]int{}
	siteRows, siteActive := 0, 0
	for {
		rows, err := s.db.QueryContext(ctx, s.bind("SELECT site_id,key_id FROM site_api_keys WHERE site_id>? OR (site_id=? AND key_id>?) ORDER BY site_id,key_id LIMIT 64"), s.id(afterSite), s.id(afterSite), s.id(afterKey))
		if err != nil {
			return err
		}
		pairs := make([][2]uuid.UUID, 0, 64)
		for rows.Next() {
			var pair [2]uuid.UUID
			if err := rows.Scan(&pair[0], &pair[1]); err != nil {
				rows.Close()
				return err
			}
			pairs = append(pairs, pair)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(pairs) == 0 {
			break
		}
		for _, pair := range pairs {
			site, id := pair[0], pair[1]
			if site == uuid.Nil || id == uuid.Nil {
				return ErrInvalid
			}
			if currentSite != site {
				currentSite = site
				owners = map[uuid.UUID][2]int{}
				siteRows = 0
				siteActive = 0
			}
			record, err := s.readPersonalKey(ctx, s.db, site, id, "")
			if err != nil {
				return fmt.Errorf("invalid personal key state for site %s key %s", site, id)
			}
			if !record.validRestoreTimes(verificationTime) {
				return ErrInvalid
			}
			var username sql.NullString
			var erased sql.NullTime
			var generation int64
			err = s.db.QueryRowContext(ctx, s.bind("SELECT username,erased_at,credential_version FROM site_users WHERE site_id=? AND user_id=?"), s.id(site), s.id(record.metadata.OwnerID)).Scan(&username, &erased, &generation)
			if err != nil || generation < 1 {
				return ErrInvalid
			}
			if (!username.Valid || erased.Valid) && (record.metadata.Name != "" || record.metadata.RevokedAt == nil || record.reason != "owner_erased") {
				return ErrInvalid
			}
			owner := owners[record.metadata.OwnerID]
			owner[0]++
			siteRows++
			if record.metadata.RevokedAt == nil {
				owner[1]++
				siteActive++
			}
			if owner[0] > PersonalKeyOwnerRetainedLimit || owner[1] > PersonalKeyOwnerLimit || siteRows > PersonalKeySiteRetainedLimit || siteActive > PersonalKeySiteLimit {
				return ErrPersonalKeyQuota
			}
			owners[record.metadata.OwnerID] = owner
			var admitted bool
			if err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM site_api_key_admission WHERE site_id=? AND kind='issuance')"), s.id(site)).Scan(&admitted); err != nil {
				return err
			}
			if !admitted {
				return ErrInvalid
			}
		}
		last := pairs[len(pairs)-1]
		afterSite, afterKey = last[0], last[1]
	}
	return s.verifyPersonalKeyEvents(ctx)
}

func (s *Store) verifyPersonalKeyEvents(ctx context.Context) error {
	var invalid bool
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM site_api_key_admission WHERE site_id=?)"), s.id(uuid.Nil)).Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return ErrInvalid
	}
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM site_api_key_events WHERE site_id=? OR event_id=? OR correlation_id=? OR key_id=? OR actor_id=? OR owner_id=? OR target_id=?)"), s.id(uuid.Nil), s.id(uuid.Nil), s.id(uuid.Nil), s.id(uuid.Nil), s.id(uuid.Nil), s.id(uuid.Nil), s.id(uuid.Nil)).Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return ErrInvalid
	}
	var afterSite uuid.UUID
	afterKind := ""
	for {
		rows, err := s.db.QueryContext(ctx, s.bind("SELECT site_id,kind,event_count,dropped_count FROM site_api_key_admission WHERE site_id>? OR (site_id=? AND kind>?) ORDER BY site_id,kind LIMIT 64"), s.id(afterSite), s.id(afterSite), afterKind)
		if err != nil {
			return err
		}
		type admission struct {
			site           uuid.UUID
			kind           string
			count, dropped int64
		}
		page := make([]admission, 0, 64)
		for rows.Next() {
			var entry admission
			if err := rows.Scan(&entry.site, &entry.kind, &entry.count, &entry.dropped); err != nil {
				rows.Close()
				return err
			}
			page = append(page, entry)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		for _, entry := range page {
			limit := int64(PersonalKeyRequestEventLimit)
			switch entry.kind {
			case "issuance":
				if entry.count != 0 || entry.dropped != 0 {
					return ErrInvalid
				}
				continue
			case "lifecycle":
				limit = PersonalKeyLifecycleEventLimit
			case "request":
			default:
				return ErrInvalid
			}
			if entry.site == uuid.Nil || entry.count < 0 || entry.count > limit || entry.dropped < 0 || entry.dropped > PersonalKeyMaxVersion {
				return ErrInvalid
			}
			var count int64
			if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM site_api_key_events WHERE site_id=? AND pool=?"), s.id(entry.site), entry.kind).Scan(&count); err != nil {
				return err
			}
			if count != entry.count {
				return ErrInvalid
			}
		}
		last := page[len(page)-1]
		afterSite, afterKind = last.site, last.kind
	}
	var orphan bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM site_api_key_events e WHERE NOT EXISTS(SELECT 1 FROM site_api_key_admission a WHERE a.site_id=e.site_id AND a.kind=e.pool))").Scan(&orphan); err != nil {
		return err
	}
	if orphan {
		return ErrInvalid
	}
	var site, id uuid.UUID
	for {
		rows, err := s.db.QueryContext(ctx, s.bind("SELECT site_id,event_id,pool,key_id,actor_id,owner_id,operation_id,action,outcome,reason,key_version,target_id,correlation_id,created_at FROM site_api_key_events WHERE site_id>? OR (site_id=? AND event_id>?) ORDER BY site_id,event_id LIMIT 64"), s.id(site), s.id(site), s.id(id))
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var event PersonalKeyEvent
			var key, actor, owner, target uuid.NullUUID
			err := rows.Scan(&site, &event.ID, &event.Pool, &key, &actor, &owner, &event.Operation, &event.Action, &event.Outcome, &event.Reason, &event.Version, &target, &event.CorrelationID, &event.CreatedAt)
			if err != nil {
				rows.Close()
				return err
			}
			event.KeyID = key.UUID
			event.ActorID = actor.UUID
			event.OwnerID = owner.UUID
			event.TargetID = target.UUID
			if site == uuid.Nil || event.ID == uuid.Nil || event.CorrelationID == uuid.Nil || !pastPersonalKeyTime(event.CreatedAt, s.now().UTC()) || !validPersonalKeyEvent(event) {
				rows.Close()
				return ErrInvalid
			}
			id = event.ID
			count++
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if count == 0 {
			break
		}
	}
	return nil
}

// Called only while the existing restore guard is exclusive/restoring, or by
// account erasure after its user row is exclusive. Audit retains bare identities
// after keys expire; it deliberately has no cascading key/user foreign key.
func (s *Store) disarmPersonalKeysTx(ctx context.Context, tx *sql.Tx, site, owner uuid.UUID, reason string, eraseName bool) error {
	var after uuid.UUID
	for {
		query := "SELECT DISTINCT site_id FROM site_api_keys WHERE site_id>?"
		args := []any{s.id(after)}
		if site != uuid.Nil {
			query += " AND site_id=?"
			args = append(args, s.id(site))
		}
		if owner != uuid.Nil {
			query += " AND owner_id=?"
			args = append(args, s.id(owner))
		}
		if !eraseName {
			query += " AND secret_digest IS NOT NULL"
		}
		query += " ORDER BY site_id LIMIT 64"
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		sites := make([]uuid.UUID, 0, 64)
		for rows.Next() {
			var current uuid.UUID
			if err := rows.Scan(&current); err != nil {
				rows.Close()
				return err
			}
			sites = append(sites, current)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(sites) == 0 {
			return nil
		}
		for _, current := range sites {
			bound := PersonalKeySiteLimit
			if eraseName {
				bound = PersonalKeyOwnerRetainedLimit
			}
			keyQuery := "SELECT key_id FROM site_api_keys WHERE site_id=?"
			keyArgs := []any{s.id(current)}
			if owner != uuid.Nil {
				keyQuery += " AND owner_id=?"
				keyArgs = append(keyArgs, s.id(owner))
			}
			if !eraseName {
				keyQuery += " AND secret_digest IS NOT NULL"
			}
			keyQuery += " ORDER BY key_id LIMIT ? FOR UPDATE"
			keyArgs = append(keyArgs, bound+1)
			rows, err := tx.QueryContext(ctx, s.bind(keyQuery), keyArgs...)
			if err != nil {
				return err
			}
			ids := make([]uuid.UUID, 0, bound+1)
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
			if len(ids) > bound {
				return ErrPersonalKeyQuota
			}
			// Hold the entire bounded site's/owner's key set before audit admission.
			// Subsequent sites have disjoint audit rows and are visited in UUID order.
			events := make([]PersonalKeyEvent, 0, len(ids))
			for _, id := range ids {
				record, err := s.readPersonalKey(ctx, tx, current, id, "")
				if err != nil {
					return err
				}
				if eraseName && record.reason == "owner_erased" && record.metadata.Name == "" {
					continue
				}
				if err := s.retirePersonalKey(ctx, tx, current, &record, reason, s.now().UTC().Truncate(time.Microsecond), eraseName); err != nil {
					return err
				}
				action := "restore_disarmed"
				if eraseName {
					action = "owner_erased"
				}
				events = append(events, personalKeyLifecycleEvent(uuid.Nil, record, action, reason))
			}
			for len(events) > 0 {
				count := min(len(events), 512)
				if err := s.writePersonalKeyEvents(ctx, tx, current, "lifecycle", events[:count]); err != nil {
					return err
				}
				events = events[count:]
			}
		}
		after = sites[len(sites)-1]
	}
}
