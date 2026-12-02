package storage

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPersonalKeyRestoreTimeBounds(t *testing.T) {
	now := personalKeyClock
	for _, tc := range []struct {
		value time.Time
		want  bool
	}{
		{now, true}, {now.Add(personalKeyRestoreClockSkew), true}, {now.Add(personalKeyRestoreClockSkew + time.Nanosecond), false},
		{time.Time{}, false}, {time.Date(999, 12, 31, 23, 59, 59, 0, time.UTC), false}, {time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC), true},
	} {
		if pastPersonalKeyTime(tc.value, now) != tc.want {
			t.Fatal("restore metadata time bound changed")
		}
	}
	record := personalKeyRecord{metadata: PersonalKeyMetadata{CreatedAt: now, UpdatedAt: now}, policy: personalKeyPolicy{expires: now.Add(90 * 24 * time.Hour)}}
	if !record.validRestoreTimes(now) {
		t.Fatal("normal future expiry rejected")
	}
	for _, field := range []string{"created", "updated", "revoked", "used"} {
		changed := record
		future := now.Add(time.Hour)
		switch field {
		case "created":
			changed.metadata.CreatedAt = future
		case "updated":
			changed.metadata.UpdatedAt = future
		case "revoked":
			changed.metadata.RevokedAt = &future
		case "used":
			changed.metadata.LastUsedAt = &future
		}
		if changed.validRestoreTimes(now) {
			t.Fatal("future metadata accepted", field)
		}
	}
}

// Exercise malformed timestamps on the actual raw restored database before the
// restore scrub. Reject rather than repair; a DB rejecting a nonportable date
// itself is also a valid boundary, particularly MySQL's DATETIME lower limit.
func checkPersonalKeyRestoredTimeBounds(t *testing.T, store *Store) {
	t.Helper()
	ctx := t.Context()
	now := store.now().UTC()
	var site, key uuid.UUID
	if err := store.db.QueryRowContext(ctx, "SELECT site_id,key_id FROM site_api_keys WHERE secret_digest IS NOT NULL ORDER BY site_id,key_id LIMIT 1").Scan(&site, &key); err != nil {
		t.Fatal("missing restored time fixture")
	}
	original, err := store.readPersonalKey(ctx, store.db, site, key, "")
	if err != nil {
		t.Fatal("invalid original restored key")
	}
	update := func(record personalKeyRecord) error {
		_, err := store.db.ExecContext(ctx, store.bind("UPDATE site_api_keys SET created_at=?,updated_at=?,expires_at=?,revoked_at=?,last_used_at=?,secret_digest=?,revoked_reason=? WHERE site_id=? AND key_id=?"), record.metadata.CreatedAt, record.metadata.UpdatedAt, record.policy.expires, record.metadata.RevokedAt, record.metadata.LastUsedAt, record.digest, record.reason, store.id(site), store.id(key))
		return err
	}
	restore := func() {
		t.Helper()
		if update(original) != nil {
			t.Fatal("could not restore bounded key fixture")
		}
	}
	defer restore()
	for _, field := range []string{"created", "updated", "revoked", "used", "nonportable"} {
		changed := original
		future := now.Add(time.Hour)
		switch field {
		case "created":
			changed.metadata.LastUsedAt = nil
			changed.metadata.CreatedAt = future
			changed.metadata.UpdatedAt = future
			changed.policy.expires = future.Add(time.Hour)
		case "updated":
			changed.metadata.UpdatedAt = future
		case "revoked":
			changed.metadata.RevokedAt = &future
			changed.digest = nil
			changed.reason = "owner_revoked"
		case "used":
			changed.metadata.LastUsedAt = &future
			changed.policy.expires = future.Add(time.Hour)
		case "nonportable":
			past := time.Date(999, 1, 1, 0, 0, 0, 0, time.UTC)
			changed.metadata.LastUsedAt = nil
			changed.metadata.CreatedAt = past
			changed.metadata.UpdatedAt = past
			changed.policy.expires = past.Add(time.Hour)
		}
		if err := update(changed); err == nil {
			if store.VerifyPersonalKeys(ctx) == nil {
				t.Fatal("restored malformed key time accepted", field)
			}
		} else if field != "nonportable" {
			t.Fatal("could not prepare malformed key time fixture", field)
		}
		restore()
	}
	near := original
	near.metadata.LastUsedAt = nil
	near.metadata.CreatedAt = now.Add(personalKeyRestoreClockSkew - time.Second)
	near.metadata.UpdatedAt = near.metadata.CreatedAt
	near.policy.expires = near.metadata.CreatedAt.Add(time.Hour)
	if update(near) != nil {
		t.Fatal("could not prepare clock-skew fixture")
	}
	if err := store.VerifyPersonalKeys(ctx); err != nil {
		t.Fatal("near-skew key metadata refused")
	}
	restore()
	var event uuid.UUID
	var created time.Time
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT event_id,created_at FROM site_api_key_events WHERE site_id=? ORDER BY event_id LIMIT 1"), store.id(site)).Scan(&event, &created); err != nil {
		t.Fatal("missing event time fixture")
	}
	updateEvent := func(at time.Time) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, store.bind("UPDATE site_api_key_events SET created_at=? WHERE site_id=? AND event_id=?"), at, store.id(site), store.id(event)); err != nil {
			t.Fatal("could not prepare bounded event time fixture")
		}
	}
	defer updateEvent(created)
	updateEvent(now.Add(time.Hour))
	if store.VerifyPersonalKeys(ctx) == nil {
		t.Fatal("restored future event accepted")
	}
	updateEvent(now.Add(personalKeyRestoreClockSkew - time.Second))
	if store.VerifyPersonalKeys(ctx) != nil {
		t.Fatal("near-skew event refused")
	}
	updateEvent(created)
}
