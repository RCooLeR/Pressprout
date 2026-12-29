package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"
)

const personalKeyColumns = "key_id,owner_id,name,secret_digest,key_version,credential_version,policy_version,restore_epoch,scope_locale,capabilities,created_at,updated_at,expires_at,revoked_at,revoked_reason,last_used_at"

type personalKeyRecord struct {
	metadata          PersonalKeyMetadata
	policy            personalKeyPolicy
	digest            []byte
	credentialVersion int64
	policyVersion     int
	epoch             uuid.UUID
	reason            string
}

type personalKeyProof struct {
	id, owner                  uuid.UUID
	version, credentialVersion int64
	policyVersion              int
	epoch                      uuid.UUID
	policy                     personalKeyPolicy
	digest                     [32]byte
}

func scanPersonalKey(row interface{ Scan(...any) error }) (personalKeyRecord, error) {
	var record personalKeyRecord
	var epoch uuid.NullUUID
	var locale sql.NullString
	var revoked, last sql.NullTime
	m := &record.metadata
	err := row.Scan(&m.ID, &m.OwnerID, &m.Name, &record.digest, &m.Version, &record.credentialVersion, &record.policyVersion, &epoch, &locale, &record.policy.capabilities, &m.CreatedAt, &m.UpdatedAt, &record.policy.expires, &revoked, &record.reason, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return personalKeyRecord{}, ErrNotFound
	}
	if err != nil {
		return personalKeyRecord{}, err
	}
	if epoch.Valid && epoch.UUID == uuid.Nil {
		return personalKeyRecord{}, ErrInvalid
	}
	record.epoch = epoch.UUID
	record.policy.locale = locale.String
	m.CreatedAt = m.CreatedAt.UTC()
	m.UpdatedAt = m.UpdatedAt.UTC()
	record.policy.expires = record.policy.expires.UTC()
	if revoked.Valid {
		value := revoked.Time.UTC()
		m.RevokedAt = &value
	}
	if last.Valid {
		value := last.Time.UTC()
		m.LastUsedAt = &value
	}
	return record, nil
}

func (s *Store) readPersonalKey(ctx context.Context, q revisionReader, site, id uuid.UUID, lock string) (personalKeyRecord, error) {
	record, err := scanPersonalKey(q.QueryRowContext(ctx, s.bind("SELECT "+personalKeyColumns+" FROM site_api_keys WHERE site_id=? AND key_id=?"+lock), s.id(site), s.id(id)))
	if err != nil {
		return personalKeyRecord{}, err
	}
	if err := record.validStored(); err != nil {
		return personalKeyRecord{}, err
	}
	return record, nil
}

func (r personalKeyRecord) validStored() error {
	m := r.metadata
	bits := r.policy.capabilities
	// Only a revoked key may hold no capabilities.
	if m.ID == uuid.Nil || m.OwnerID == uuid.Nil || m.Version < 1 || m.Version > PersonalKeyMaxVersion || r.credentialVersion < 1 || r.policyVersion != PersonalKeyPolicyVersion ||
		bits < 0 || bits&^areaCapabilities != 0 || bits == 0 && m.RevokedAt == nil {
		return ErrInvalid
	}
	if m.CreatedAt.IsZero() || m.UpdatedAt.Before(m.CreatedAt) || !r.policy.expires.After(m.CreatedAt) || r.policy.expires.After(m.CreatedAt.Add(PersonalKeyMaxConfigurableLifetime)) {
		return ErrInvalid
	}
	if r.policy.locale != "" {
		canonical, err := CanonicalLocale(r.policy.locale)
		if err != nil || canonical != r.policy.locale || bits&^(languageCapabilities|capMedia) != 0 {
			return ErrInvalid
		}
	}
	if m.RevokedAt == nil {
		if len(r.digest) != 32 || r.reason != "" || !validPersonalKeyName(m.Name) {
			return ErrInvalid
		}
	} else {
		if r.digest != nil || m.RevokedAt.Before(m.CreatedAt) || !oneOfPersonalKeyReason(r.reason) {
			return ErrInvalid
		}
		if m.Name != "" && !validPersonalKeyName(m.Name) {
			return ErrInvalid
		}
	}
	if m.LastUsedAt != nil && (m.LastUsedAt.Before(m.CreatedAt) || m.LastUsedAt.After(r.policy.expires)) {
		return ErrInvalid
	}
	return nil
}
func oneOfPersonalKeyReason(reason string) bool {
	switch reason {
	case "owner_revoked", "operator_revoked", "expired", "owner_changed", "restore", "owner_erased":
		return true
	}
	return false
}
func (r personalKeyRecord) public(now time.Time, ownerVersion int64, ownerActive bool, epoch uuid.UUID) PersonalKeyMetadata {
	m := r.metadata
	m.Policy = r.policy.public()
	switch {
	case m.RevokedAt != nil:
		switch r.reason {
		case "restore":
			m.Status = "restore_disarmed"
		case "owner_erased":
			m.Status = "owner_erased"
		case "expired":
			m.Status = "expired"
		case "owner_changed":
			m.Status = "owner_changed"
		default:
			m.Status = "revoked"
		}
	case !ownerActive:
		m.Status = "owner_erased"
	case r.epoch != epoch:
		m.Status = "restore_disarmed"
	case r.credentialVersion != ownerVersion:
		m.Status = "owner_changed"
	case !now.Before(r.policy.expires):
		m.Status = "expired"
	default:
		m.Status = "active"
	}
	return m
}
func (r personalKeyRecord) proof() personalKeyProof {
	result := personalKeyProof{id: r.metadata.ID, owner: r.metadata.OwnerID, version: r.metadata.Version, credentialVersion: r.credentialVersion, policyVersion: r.policyVersion, epoch: r.epoch, policy: r.policy}
	copy(result.digest[:], r.digest)
	return result
}

// PersonalKeyIdentity is a non-authoritative indexed lookup result. A caller
// must still use the typed native authority; this value grants no operation.
type PersonalKeyIdentity struct {
	OwnerID uuid.UUID
	Version int64
	Access  Access
}

func (s *Store) LookupPersonalKey(ctx context.Context, site, key uuid.UUID) (PersonalKeyIdentity, error) {
	if site == uuid.Nil || key == uuid.Nil {
		return PersonalKeyIdentity{}, ErrEditorialCredentials
	}
	var result PersonalKeyIdentity
	var keyLocale string
	var keyCaps RoleCapabilities
	var ownerActive bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT k.owner_id,k.key_version,COALESCE(k.scope_locale,''),k.capabilities,
		(u.user_id IS NOT NULL)
		FROM site_api_keys k
		LEFT JOIN site_users u ON u.site_id=k.site_id AND u.user_id=k.owner_id AND u.username IS NOT NULL AND u.erased_at IS NULL
		WHERE k.site_id=? AND k.key_id=?`), s.id(site), s.id(key)).
		Scan(&result.OwnerID, &result.Version, &keyLocale, &keyCaps, &ownerActive)
	if errors.Is(err, sql.ErrNoRows) {
		return PersonalKeyIdentity{}, ErrEditorialCredentials
	}
	if err != nil {
		return PersonalKeyIdentity{}, err
	}
	if result.OwnerID == uuid.Nil || result.Version < 1 || result.Version > PersonalKeyMaxVersion {
		return PersonalKeyIdentity{}, ErrEditorialCredentials
	}
	if ownerActive {
		grants, nextExp, err := s.loadUserGrants(ctx, s.db, site, result.OwnerID, true, s.now().UTC())
		if err != nil {
			return PersonalKeyIdentity{}, err
		}
		result.Access = narrowPersonalKeyAccess(buildUserGrant(result.OwnerID, grants, nextExp), personalKeyPolicy{locale: keyLocale, capabilities: keyCaps})
	}
	return result, nil
}

func (s *Store) lockPersonalKeyAuthority(ctx context.Context, tx *sql.Tx, a EditorialAuthority) (UserGrant, time.Time, personalKeyProof, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, a.SiteID, a.ActorID)
	if errors.Is(err, ErrNotFound) {
		return UserGrant{}, time.Time{}, personalKeyProof{}, ErrEditorialCredentials
	}
	if err != nil {
		return UserGrant{}, time.Time{}, personalKeyProof{}, err
	}
	var version int64
	err = tx.QueryRowContext(ctx, s.bind("SELECT credential_version FROM site_users WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL"), s.id(a.SiteID), s.id(a.ActorID)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return UserGrant{}, time.Time{}, personalKeyProof{}, ErrEditorialCredentials
	}
	if err != nil {
		return UserGrant{}, time.Time{}, personalKeyProof{}, err
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	record, err := s.readPersonalKey(ctx, tx, a.SiteID, a.KeyID, lock)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
		return UserGrant{}, time.Time{}, personalKeyProof{}, ErrEditorialCredentials
	}
	if err != nil {
		return UserGrant{}, time.Time{}, personalKeyProof{}, err
	}
	now := s.now().UTC()
	if record.metadata.OwnerID != a.ActorID || record.metadata.Version != a.KeyVersion || record.credentialVersion != version || record.epoch != a.ExpectedEpoch || record.metadata.RevokedAt != nil || now.Before(record.metadata.CreatedAt) || !now.Before(record.policy.expires) || !record.policy.allows(a.Operation) || !webauth.EqualHash(record.digest, a.KeyDigest[:]) {
		return UserGrant{}, time.Time{}, personalKeyProof{}, ErrEditorialCredentials
	}
	expiry := minExpiry(record.policy.expires, grant.NextExpiry)
	s.noteIssuerPersonalKeyProof(ctx, tx, a, narrowPersonalKeyAccess(grant, record.policy), expiry)
	return grant, expiry, record.proof(), nil
}
