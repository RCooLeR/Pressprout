package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

func (s *Store) RotatePersonalKey(ctx context.Context, a EditorialAuthority, id uuid.UUID, expected int64) (IssuedPersonalKey, error) {
	if a.Kind != EditorialSession || !a.valid() {
		return IssuedPersonalKey{}, ErrEditorialCredentials
	}
	if id == uuid.Nil {
		return IssuedPersonalKey{}, ErrInvalid
	}
	credential, digest, err := newPersonalKeyCredential(id)
	if err != nil {
		return IssuedPersonalKey{}, personalKeyError(err)
	}
	result, err := s.mutatePersonalKey(ctx, a, a.ActorID, id, false, expected, "rotate", PersonalKeyPolicy{}, digest)
	if err != nil {
		return IssuedPersonalKey{}, personalKeyError(err)
	}
	return IssuedPersonalKey{Key: result.Key, Credential: credential, Release: result.Release}, nil
}
func (s *Store) ReducePersonalKey(ctx context.Context, a EditorialAuthority, id uuid.UUID, expected int64, policy PersonalKeyPolicy) (PersonalKeyResult, error) {
	return s.mutatePersonalKey(ctx, a, a.ActorID, id, false, expected, "reduce", policy, nil)
}
func (s *Store) RevokePersonalKey(ctx context.Context, a EditorialAuthority, id uuid.UUID, expected int64) (PersonalKeyResult, error) {
	return s.mutatePersonalKey(ctx, a, a.ActorID, id, false, expected, "revoke", PersonalKeyPolicy{}, nil)
}
func (s *Store) RevokeManagedPersonalKey(ctx context.Context, a EditorialAuthority, owner, id uuid.UUID, expected int64) (PersonalKeyResult, error) {
	return s.mutatePersonalKey(ctx, a, owner, id, true, expected, "revoke", PersonalKeyPolicy{}, nil)
}

func (s *Store) mutatePersonalKey(ctx context.Context, a EditorialAuthority, owner, id uuid.UUID, administrative bool, expected int64, action string, input PersonalKeyPolicy, digest []byte) (PersonalKeyResult, error) {
	if a.Kind != EditorialSession || !a.valid() {
		return PersonalKeyResult{}, ErrEditorialCredentials
	}
	if id == uuid.Nil || expected < 1 || expected > PersonalKeyMaxVersion || (action != "rotate" && action != "reduce" && action != "revoke") || administrative && action != "revoke" {
		return PersonalKeyResult{}, ErrInvalid
	}
	var result PersonalKeyResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		manager, err := s.lockPersonalKeyManager(ctx, tx, a, owner, administrative)
		if err != nil {
			return err
		}
		record, readErr := s.readPersonalKey(ctx, tx, a.SiteID, id, " FOR UPDATE")
		if err := s.personalKeyManagerRecovery(ctx, tx, a); err != nil {
			return err
		}
		if readErr != nil {
			return readErr
		}
		if record.metadata.OwnerID != owner {
			return ErrNotFound
		}
		if action == "revoke" && record.metadata.RevokedAt != nil {
			if err := s.personalKeyManagerCurrent(manager); err != nil {
				return err
			}
			result = PersonalKeyResult{Key: record.public(s.now(), manager.ownerVersion, manager.ownerActive, a.ExpectedEpoch), Release: s.keyManagementRelease(a, manager, owner, administrative, &record, false)}
			return nil
		}
		if record.metadata.Version != expected {
			return ErrConflict
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		eventAction, eventReason := "", ""
		active := action != "revoke"
		switch action {
		case "revoke":
			eventAction = "revoked"
			eventReason = "owner_revoked"
			if administrative {
				eventReason = "operator_revoked"
			}
			if err := s.retirePersonalKey(ctx, tx, a.SiteID, &record, eventReason, now, false); err != nil {
				return err
			}
		case "rotate", "reduce":
			if record.public(now, manager.ownerVersion, manager.ownerActive, a.ExpectedEpoch).Status != "active" {
				return ErrPersonalKeyExpired
			}
			if record.metadata.Version == PersonalKeyMaxVersion {
				return ErrInvalid
			}
			if action == "reduce" {
				policy, err := normalizePersonalKeyPolicyWithMax(input, now, s.Limits().PersonalKeyMaxLifetime())
				if err != nil {
					return err
				}
				if !policy.reduces(record.policy) {
					return ErrForbidden
				}
				if policy.capabilities == record.policy.capabilities && policy.locale == record.policy.locale && policy.expires.Equal(record.policy.expires) {
					if err := validatePersonalKeyIssue(manager.grant, record.policy); err != nil {
						return err
					}
					if err := s.personalKeyManagerCurrent(manager); err != nil {
						return err
					}
					result = PersonalKeyResult{Key: record.public(s.now(), manager.ownerVersion, manager.ownerActive, a.ExpectedEpoch), Release: s.keyManagementRelease(a, manager, owner, administrative, &record, true)}
					return nil
				}
				record.policy = policy
				eventAction = "reduced"
			} else {
				if len(digest) != 32 {
					return ErrInvalid
				}
				record.digest = append([]byte(nil), digest...)
				eventAction = "rotated"
			}
			if err := validatePersonalKeyIssue(manager.grant, record.policy); err != nil {
				return err
			}
			record.metadata.Version++
			record.metadata.UpdatedAt = now
			_, err = tx.ExecContext(ctx, s.bind("UPDATE site_api_keys SET secret_digest=?,key_version=?,scope_locale=?,capabilities=?,updated_at=?,expires_at=?,last_used_at=CASE WHEN ? THEN NULL ELSE last_used_at END WHERE site_id=? AND key_id=?"), record.digest, record.metadata.Version, nullableKeyLocale(record.policy.locale), int64(record.policy.capabilities), now, record.policy.expires, action == "rotate", s.id(a.SiteID), s.id(id))
			if err != nil {
				return err
			}
			if action == "rotate" {
				record.metadata.LastUsedAt = nil
			}
		}
		if err := s.writePersonalKeyEvents(ctx, tx, a.SiteID, "lifecycle", []PersonalKeyEvent{personalKeyLifecycleEvent(a.ActorID, record, eventAction, eventReason)}); err != nil {
			return err
		}
		if err := s.provisionPoint("personal-key:mutation-before-commit"); err != nil {
			return err
		}
		if active && !s.now().Before(record.policy.expires) {
			return ErrPersonalKeyExpired
		}
		if err := s.personalKeyManagerCurrent(manager); err != nil {
			return err
		}
		result = PersonalKeyResult{Key: record.public(s.now(), manager.ownerVersion, manager.ownerActive, a.ExpectedEpoch), Release: s.keyManagementRelease(a, manager, owner, administrative, &record, active)}
		return nil
	})
	if err != nil {
		return PersonalKeyResult{}, personalKeyError(err)
	}
	return result, nil
}
