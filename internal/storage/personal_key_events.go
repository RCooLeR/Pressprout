package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// PersonalKeyEvent is closed redacted metadata. There is intentionally no raw
// error, header, credential, digest, name or article body field.
type PersonalKeyEvent struct {
	ID            uuid.UUID `json:"id"`
	Pool          string    `json:"pool"`
	KeyID         uuid.UUID `json:"key_id,omitzero"`
	ActorID       uuid.UUID `json:"actor_id,omitzero"`
	OwnerID       uuid.UUID `json:"owner_id,omitzero"`
	Operation     string    `json:"operation"`
	Action        string    `json:"action"`
	Outcome       string    `json:"outcome"`
	Reason        string    `json:"reason,omitempty"`
	Version       int64     `json:"version"`
	TargetID      uuid.UUID `json:"target_id,omitzero"`
	CorrelationID uuid.UUID `json:"correlation_id"`
	CreatedAt     time.Time `json:"created_at"`
}

type personalKeyAdmission struct{ count, dropped int64 }

func (s *Store) lockPersonalKeyAdmission(ctx context.Context, tx *sql.Tx, site uuid.UUID, kind string) (personalKeyAdmission, error) {
	if site == uuid.Nil || (kind != "issuance" && kind != "lifecycle" && kind != "request") {
		return personalKeyAdmission{}, ErrInvalid
	}
	query := "INSERT INTO site_api_key_admission(site_id,kind,event_count,dropped_count,updated_at) VALUES(?,?,0,0,?)"
	if s.engine == PostgreSQL {
		query += " ON CONFLICT(site_id,kind) DO NOTHING"
	} else {
		query += " ON DUPLICATE KEY UPDATE kind=kind"
	}
	if _, err := tx.ExecContext(ctx, s.bind(query), s.id(site), kind, s.now().UTC().Truncate(time.Microsecond)); err != nil {
		return personalKeyAdmission{}, err
	}
	var state personalKeyAdmission
	err := tx.QueryRowContext(ctx, s.bind("SELECT event_count,dropped_count FROM site_api_key_admission WHERE site_id=? AND kind=? FOR UPDATE"), s.id(site), kind).Scan(&state.count, &state.dropped)
	return state, err
}
func validPersonalKeyEvent(e PersonalKeyEvent) bool {
	if e.Version < 0 || e.Version > PersonalKeyMaxVersion {
		return false
	}
	definition, known := machineops.Lookup(e.Operation)
	if e.Operation != "" && !known && e.Operation != "unsupported" {
		return false
	}
	switch e.Reason {
	case "", "expired", "owner_changed", "restore", "owner_erased", "owner_revoked", "operator_revoked", "scope", "credentials", "conflict", "unavailable", "unsupported", "origin", "transport", "ambiguous", "invalid":
	default:
		return false
	}
	if e.Pool == "lifecycle" {
		if e.KeyID == uuid.Nil || e.OwnerID == uuid.Nil || e.Version < 1 || e.Operation != "" || e.Outcome != "committed" {
			return false
		}
		switch e.Action {
		case "created", "rotated", "reduced", "revoked", "retired", "restore_disarmed", "owner_erased":
			return true
		}
		return false
	}
	if e.Pool != "request" {
		return false
	}
	if e.Action != "refused" && (e.KeyID == uuid.Nil || e.ActorID == uuid.Nil || e.ActorID != e.OwnerID || e.Version < 1 || !known) {
		return false
	}
	switch e.Action {
	case "operation_prepared":
		return known && definition.BindingKind == "per_call" && e.Outcome == "prepared"
	case "operation_committed":
		return known && definition.BindingKind == "per_call" && definition.Effect == "write" && e.Outcome == "committed"
	case "read_prepared":
		return (e.Operation == PersonalKeyArticle || e.Operation == PersonalKeySave || e.Operation == PersonalKeyHistory) && e.Outcome == "prepared"
	case "save_committed":
		return e.Operation == PersonalKeySave && e.Outcome == "committed"
	case "release_authorized":
		return e.Outcome == "authorized"
	case "refused":
		return e.Outcome == "refused"
	default:
		return false
	}
}

// Event admission is always LAST, after credential/key/recovery/data locks.
// It never acquires the issuance mutex or any user/key row. The two pools have
// independent caps, so request floods cannot evict lifecycle history.
func (s *Store) writePersonalKeyEvents(ctx context.Context, tx *sql.Tx, site uuid.UUID, pool string, events []PersonalKeyEvent) error {
	if len(events) == 0 {
		return nil
	}
	limit := PersonalKeyRequestEventLimit
	if pool == "lifecycle" {
		limit = PersonalKeyLifecycleEventLimit
	} else if pool != "request" {
		return ErrInvalid
	}
	if len(events) > 512 {
		return ErrInvalid
	}
	for _, event := range events {
		if event.Pool != pool || !validPersonalKeyEvent(event) {
			return ErrInvalid
		}
	}
	state, err := s.lockPersonalKeyAdmission(ctx, tx, site, pool)
	if err != nil {
		return err
	}
	if state.count < 0 || state.count > int64(limit) || state.dropped < 0 {
		return ErrInvalid
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	remove := func(expired bool, count int) (int64, error) {
		query := "SELECT event_id FROM site_api_key_events WHERE site_id=? AND pool=?"
		args := []any{s.id(site), pool}
		if expired {
			query += " AND created_at<?"
			args = append(args, now.Add(-PersonalKeyRetention))
		}
		query += " ORDER BY created_at,event_id LIMIT ? FOR UPDATE"
		args = append(args, count)
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return 0, err
		}
		ids := make([]uuid.UUID, 0, count)
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return 0, err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return 0, err
		}
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM site_api_key_events WHERE site_id=? AND event_id=? AND pool=?"), s.id(site), s.id(id), pool); err != nil {
				return 0, err
			}
		}
		return int64(len(ids)), nil
	}
	expired, err := remove(true, 256)
	if err != nil {
		return err
	}
	state.count -= expired
	if state.count < 0 {
		return ErrInvalid
	}
	evict := state.count + int64(len(events)) - int64(limit)
	if evict > 0 {
		removed, err := remove(false, int(evict))
		if err != nil {
			return err
		}
		if removed != evict {
			return ErrInvalid
		}
		state.count -= removed
		state.dropped += removed
		if state.dropped > PersonalKeyMaxVersion {
			state.dropped = PersonalKeyMaxVersion
		}
	}
	for _, event := range events {
		id, err := s.newID()
		if err != nil {
			return err
		}
		correlation := event.CorrelationID
		if correlation == uuid.Nil {
			correlation, err = s.newID()
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO site_api_key_events(site_id,event_id,pool,key_id,actor_id,owner_id,operation_id,action,outcome,reason,key_version,target_id,correlation_id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)"), s.id(site), s.id(id), pool, s.nullableID(event.KeyID), s.nullableID(event.ActorID), s.nullableID(event.OwnerID), event.Operation, event.Action, event.Outcome, event.Reason, event.Version, s.nullableID(event.TargetID), s.id(correlation), now)
		if err != nil {
			return err
		}
	}
	state.count += int64(len(events))
	_, err = tx.ExecContext(ctx, s.bind("UPDATE site_api_key_admission SET event_count=?,dropped_count=?,updated_at=? WHERE site_id=? AND kind=?"), state.count, state.dropped, now, s.id(site), pool)
	return err
}

// RecordPersonalKeyRefusal is bounded best-effort audit after an auth transaction
// has ended. Unknown pre-issuance sites do not allocate persistent audit state.
func (s *Store) RecordPersonalKeyRefusal(ctx context.Context, site uuid.UUID, event PersonalKeyEvent) error {
	event.Pool = "request"
	event.Action = "refused"
	event.Outcome = "refused"
	// Recording a refusal of an invalid or revoked key must run without re-proving it.
	return s.runWrite(WithoutIssuer(ctx), func(tx *sql.Tx) error {
		var enabled bool
		err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM site_api_key_admission WHERE site_id=? AND kind='issuance')"), s.id(site)).Scan(&enabled)
		if err != nil {
			return err
		}
		if !enabled {
			return nil
		}
		return s.writePersonalKeyEvents(ctx, tx, site, "request", []PersonalKeyEvent{event})
	})
}

func personalKeyLifecycleEvent(actor uuid.UUID, record personalKeyRecord, action, reason string) PersonalKeyEvent {
	return PersonalKeyEvent{Pool: "lifecycle", KeyID: record.metadata.ID, ActorID: actor, OwnerID: record.metadata.OwnerID, Action: action, Outcome: "committed", Reason: reason, Version: record.metadata.Version}
}

// RecordPersonalKeyUse is observational. A conditional monotonic update cannot
// recreate a retired key, update a rotated revision, or extend its lifetime.
// RecordPersonalKeyUse updates last_used_at for an already-authorized operation.
// It runs directly outside runWrite so post-response bookkeeping is not re-proved.
func (s *Store) RecordPersonalKeyUse(ctx context.Context, token EditorialRelease) error {
	if token.store != s || token.key.id == uuid.Nil {
		return ErrInvalid
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	_, err := s.db.ExecContext(ctx, s.bind("UPDATE site_api_keys SET last_used_at=? WHERE site_id=? AND key_id=? AND key_version=? AND owner_id=? AND revoked_at IS NULL AND secret_digest=? AND expires_at>? AND created_at<=? AND (last_used_at IS NULL OR last_used_at<?) AND EXISTS (SELECT 1 FROM site_users u WHERE u.site_id=site_api_keys.site_id AND u.user_id=site_api_keys.owner_id AND u.username IS NOT NULL AND u.erased_at IS NULL AND u.credential_version=site_api_keys.credential_version)"), now, s.id(token.authority.SiteID), s.id(token.key.id), token.key.version, s.id(token.key.owner), token.key.digest[:], now, now, now.Add(-PersonalKeyLastUseInterval))
	return err
}
