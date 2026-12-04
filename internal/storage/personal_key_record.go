package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"
	"pressprout/internal/machineops"
)

const personalKeyColumns = "key_id,owner_id,name,secret_digest,key_version,credential_version,policy_version,restore_epoch,scope_locale,scope_type_id,scope_content_id,created_at,updated_at,expires_at,revoked_at,revoked_reason,last_used_at"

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
	var epoch, typ, item uuid.NullUUID
	var locale sql.NullString
	var revoked, last sql.NullTime
	m := &record.metadata
	err := row.Scan(&m.ID, &m.OwnerID, &m.Name, &record.digest, &m.Version, &record.credentialVersion, &record.policyVersion, &epoch, &locale, &typ, &item, &m.CreatedAt, &m.UpdatedAt, &record.policy.expires, &revoked, &record.reason, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return personalKeyRecord{}, ErrNotFound
	}
	if err != nil {
		return personalKeyRecord{}, err
	}
	if epoch.Valid && epoch.UUID == uuid.Nil || typ.Valid && typ.UUID == uuid.Nil || item.Valid && item.UUID == uuid.Nil {
		return personalKeyRecord{}, ErrInvalid
	}
	record.epoch = epoch.UUID
	record.policy.locale = locale.String
	record.policy.typ = typ.UUID
	record.policy.content = item.UUID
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
	rows, err := q.QueryContext(ctx, s.bind("SELECT operation_id,semantic_version FROM site_api_key_operations WHERE site_id=? AND key_id=? ORDER BY operation_id LIMIT ?"), s.id(site), s.id(id), machineops.MaxOperations+1)
	if err != nil {
		return personalKeyRecord{}, err
	}
	defer rows.Close()
	entries := []machineops.Entry{}
	for rows.Next() {
		var entry machineops.Entry
		if err := rows.Scan(&entry.ID, &entry.SemanticVersion); err != nil {
			return personalKeyRecord{}, err
		}
		entries = append(entries, entry)
		if len(entries) > machineops.MaxOperations {
			return personalKeyRecord{}, ErrInvalid
		}
	}
	if err := rows.Err(); err != nil {
		return personalKeyRecord{}, err
	}
	record.policy.operations, err = machineops.FromEntries(entries)
	if err != nil {
		return personalKeyRecord{}, ErrInvalid
	}
	if err := record.validStored(); err != nil {
		return personalKeyRecord{}, err
	}
	return record, nil
}

func (r personalKeyRecord) validStored() error {
	m := r.metadata
	if m.ID == uuid.Nil || m.OwnerID == uuid.Nil || m.Version < 1 || m.Version > PersonalKeyMaxVersion || r.credentialVersion < 1 || r.policyVersion != PersonalKeyPolicyVersion || r.policy.operations.Empty() || r.policy.operations.ContainsID(PersonalKeySave) && !r.policy.operations.ContainsID(PersonalKeyArticle) {
		return ErrInvalid
	}
	if m.CreatedAt.IsZero() || m.UpdatedAt.Before(m.CreatedAt) || !r.policy.expires.After(m.CreatedAt) || r.policy.expires.After(m.CreatedAt.Add(PersonalKeyMaxLifetime)) {
		return ErrInvalid
	}
	if r.policy.locale != "" {
		canonical, err := CanonicalLocale(r.policy.locale)
		if err != nil || canonical != r.policy.locale {
			return ErrInvalid
		}
	}
	if r.policy.operations.Has("createTranslation") && (r.policy.locale != "" || r.policy.content != uuid.Nil) {
		return ErrInvalid
	}
	if r.policy.operations.Has("listTaxonomyTerms") && (r.policy.typ != uuid.Nil || r.policy.content != uuid.Nil) {
		return ErrInvalid
	}
	if r.policy.operations.Has("createDraft") && r.policy.content != uuid.Nil {
		return ErrInvalid
	}
	for _, id := range r.policy.operations.IDs() {
		definition, _ := machineops.Lookup(id)
		if definition.ScopeKind == "site" && (r.policy.locale != "" || r.policy.typ != uuid.Nil || r.policy.content != uuid.Nil) {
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
	m.OperationVersions = r.policy.operations.Versions()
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
}

func (s *Store) LookupPersonalKey(ctx context.Context, site, key uuid.UUID) (PersonalKeyIdentity, error) {
	if site == uuid.Nil || key == uuid.Nil {
		return PersonalKeyIdentity{}, ErrEditorialCredentials
	}
	var result PersonalKeyIdentity
	err := s.db.QueryRowContext(ctx, s.bind("SELECT owner_id,key_version FROM site_api_keys WHERE site_id=? AND key_id=?"), s.id(site), s.id(key)).Scan(&result.OwnerID, &result.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return PersonalKeyIdentity{}, ErrEditorialCredentials
	}
	if err != nil {
		return PersonalKeyIdentity{}, err
	}
	if result.OwnerID == uuid.Nil || result.Version < 1 || result.Version > PersonalKeyMaxVersion {
		return PersonalKeyIdentity{}, ErrEditorialCredentials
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
	return grant, record.policy.expires, record.proof(), nil
}
