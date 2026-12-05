package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/machineops"
)

type PersonalKeyRelease struct {
	store          *Store
	authority      EditorialAuthority
	grant          UserGrant
	owner          uuid.UUID
	ownerVersion   int64
	ownerActive    bool
	administrative bool
	key            personalKeyProof
	requireActive  bool
}

type PersonalKeyResult struct {
	Key     PersonalKeyMetadata `json:"key"`
	Release PersonalKeyRelease  `json:"-"`
}

type PersonalKeyPage struct {
	Items            []PersonalKeyMetadata `json:"items"`
	Next             *uuid.UUID            `json:"next,omitempty"`
	CanCreateHistory bool                  `json:"can_create_history"`
	CanCreateRead    bool                  `json:"can_create_read"`
	CanCreateSave    bool                  `json:"can_create_save"`
	Release          PersonalKeyRelease    `json:"-"`
}

type personalKeyManager struct {
	grant        UserGrant
	ownerVersion int64
	ownerActive  bool
	expiry       time.Time
}

// User identities are shared in UUID order, then the actual issuing session.
// No key lifecycle path acquires the site's access-generation lock afterward.
func (s *Store) lockPersonalKeyManager(ctx context.Context, tx *sql.Tx, a EditorialAuthority, owner uuid.UUID, administrative bool) (personalKeyManager, error) {
	if a.Kind != EditorialSession || !a.valid() || owner == uuid.Nil || !administrative && owner != a.ActorID {
		return personalKeyManager{}, ErrEditorialCredentials
	}
	ids := []uuid.UUID{a.ActorID}
	if owner != a.ActorID {
		ids = append(ids, owner)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	share := " FOR SHARE"
	if s.engine != PostgreSQL {
		share = " LOCK IN SHARE MODE"
	}
	var result personalKeyManager
	for _, id := range ids {
		var version int64
		var username sql.NullString
		var erased sql.NullTime
		err := tx.QueryRowContext(ctx, s.bind("SELECT credential_version,username,erased_at FROM site_users WHERE site_id=? AND user_id=?"+share), s.id(a.SiteID), s.id(id)).Scan(&version, &username, &erased)
		if errors.Is(err, sql.ErrNoRows) {
			return personalKeyManager{}, ErrNotFound
		}
		if err != nil {
			return personalKeyManager{}, err
		}
		if id == owner {
			result.ownerVersion = version
			result.ownerActive = username.Valid && username.String != "" && !erased.Valid
		}
	}
	grant, expiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
	if errors.Is(err, ErrNotFound) {
		return personalKeyManager{}, ErrEditorialCredentials
	}
	if err != nil {
		return personalKeyManager{}, err
	}
	if administrative && !grant.Allows("users", "", uuid.Nil) {
		return personalKeyManager{}, ErrForbidden
	}
	result.grant = grant
	result.expiry = expiry
	return result, nil
}
func (s *Store) personalKeyManagerRecovery(ctx context.Context, tx *sql.Tx, a EditorialAuthority) error {
	state, err := s.lockRuntimeRecovery(ctx, tx)
	if err != nil {
		return err
	}
	if state.epoch != a.ExpectedEpoch {
		return ErrRestoreMaintenance
	}
	return nil
}
func (s *Store) personalKeyManagerCurrent(m personalKeyManager) error {
	if !s.now().Before(m.expiry) {
		return ErrEditorialCredentials
	}
	return nil
}
func (s *Store) keyManagementRelease(a EditorialAuthority, m personalKeyManager, owner uuid.UUID, administrative bool, record *personalKeyRecord, active bool) PersonalKeyRelease {
	token := PersonalKeyRelease{store: s, authority: a, grant: m.grant, owner: owner, ownerVersion: m.ownerVersion, ownerActive: m.ownerActive, administrative: administrative, requireActive: active}
	if record != nil {
		token.key = record.proof()
	}
	return token
}

func (s *Store) FencePersonalKeyRelease(ctx context.Context, token PersonalKeyRelease) error {
	if token.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		manager, err := s.lockPersonalKeyManager(ctx, tx, token.authority, token.owner, token.administrative)
		if err != nil {
			return err
		}
		if manager.grant != token.grant || manager.ownerVersion != token.ownerVersion || manager.ownerActive != token.ownerActive {
			return ErrEditorialCredentials
		}
		if token.key.id != uuid.Nil {
			share := " FOR SHARE"
			if s.engine != PostgreSQL {
				share = " LOCK IN SHARE MODE"
			}
			record, err := s.readPersonalKey(ctx, tx, token.authority.SiteID, token.key.id, share)
			if err != nil {
				return err
			}
			if record.metadata.OwnerID != token.owner || record.proof() != token.key {
				return ErrConflict
			}
			if token.requireActive && record.public(s.now(), manager.ownerVersion, manager.ownerActive, token.authority.ExpectedEpoch).Status != "active" {
				return ErrPersonalKeyExpired
			}
		}
		if err := s.provisionPoint("personal-key:release-before-recovery"); err != nil {
			return err
		}
		if err := s.personalKeyManagerRecovery(ctx, tx, token.authority); err != nil {
			return err
		}
		if token.requireActive && !s.now().Before(token.key.policy.expires) {
			return ErrPersonalKeyExpired
		}
		return s.personalKeyManagerCurrent(manager)
	})
}

func (s *Store) ListOwnPersonalKeys(ctx context.Context, a EditorialAuthority, after uuid.UUID, limit int) (PersonalKeyPage, error) {
	return s.listPersonalKeys(ctx, a, a.ActorID, false, after, limit)
}
func (s *Store) InspectPersonalKeys(ctx context.Context, a EditorialAuthority, owner, after uuid.UUID, limit int) (PersonalKeyPage, error) {
	return s.listPersonalKeys(ctx, a, owner, true, after, limit)
}
func (s *Store) listPersonalKeys(ctx context.Context, a EditorialAuthority, owner uuid.UUID, administrative bool, after uuid.UUID, limit int) (PersonalKeyPage, error) {
	if limit < 1 || limit > 100 {
		return PersonalKeyPage{}, ErrInvalid
	}
	var result PersonalKeyPage
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		manager, err := s.lockPersonalKeyManager(ctx, tx, a, owner, administrative)
		if err != nil {
			return err
		}
		share := " FOR SHARE"
		if s.engine != PostgreSQL {
			share = " LOCK IN SHARE MODE"
		}
		rows, err := tx.QueryContext(ctx, s.bind("SELECT "+personalKeyColumns+" FROM site_api_keys WHERE site_id=? AND owner_id=? AND key_id>? ORDER BY key_id LIMIT ?"+share), s.id(a.SiteID), s.id(owner), s.id(after), limit+1)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, limit+1)
		for rows.Next() {
			record, err := scanPersonalKey(rows)
			if err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, record.metadata.ID)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		// Close the bounded metadata cursor before hydrating each key's two-row
		// allowlist. Parent shared locks prevent mixed policy revisions.
		result = PersonalKeyPage{Items: []PersonalKeyMetadata{}}
		if len(ids) > limit {
			last := ids[limit-1]
			result.Next = &last
			ids = ids[:limit]
		}
		for _, id := range ids {
			record, err := s.readPersonalKey(ctx, tx, a.SiteID, id, "")
			if err != nil {
				return err
			}
			result.Items = append(result.Items, record.public(s.now(), manager.ownerVersion, manager.ownerActive, a.ExpectedEpoch))
		}
		if err := s.personalKeyManagerRecovery(ctx, tx, a); err != nil {
			return err
		}
		if !administrative {
			result.CanCreateRead = manager.grant.Allows("content.read_draft", manager.grant.Locale, manager.grant.ObjectID)
			result.CanCreateHistory = result.CanCreateRead
			result.CanCreateSave = result.CanCreateRead && manager.grant.Allows("content", manager.grant.Locale, manager.grant.ObjectID)
		}
		result.Release = s.keyManagementRelease(a, manager, owner, administrative, nil, false)
		return s.personalKeyManagerCurrent(manager)
	})
	if err != nil {
		return PersonalKeyPage{}, personalKeyError(err)
	}
	return result, nil
}

func (s *Store) validatePersonalKeyIssueScope(ctx context.Context, tx *sql.Tx, a EditorialAuthority, grant UserGrant, policy personalKeyPolicy) error {
	for _, id := range policy.operations.IDs() {
		definition, _ := machineops.Lookup(id)
		if definition.BindingKind == "per_call" {
			if !AllowsPerCallOperation(grant, id) {
				return ErrForbidden
			}
		}
	}
	// Article operations need draft reading; every other operation is checked
	// on its own above.
	articles := policy.operations.Has(PersonalKeyArticle) || policy.operations.Has(PersonalKeySave) || policy.operations.Has(PersonalKeyHistory)
	if articles && !grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) || policy.operations.Has(PersonalKeySave) && !grant.Allows("content", grant.Locale, grant.ObjectID) {
		return ErrForbidden
	}
	if grant.Locale != "" && policy.locale != "" && grant.Locale != policy.locale {
		return ErrForbidden
	}
	if grant.ObjectID != uuid.Nil && policy.content != uuid.Nil && grant.ObjectID != policy.content {
		return ErrForbidden
	}
	content := policy.content
	if content == uuid.Nil {
		content = grant.ObjectID
	}
	if policy.typ != uuid.Nil {
		if err := s.lockActiveDraftType(ctx, tx, a.SiteID, policy.typ); err != nil {
			return err
		}
	}
	if content == uuid.Nil {
		return nil
	}
	status, err := s.contentStatus(ctx, tx, a.SiteID, content)
	if err != nil {
		return err
	}
	if status.Trashed || !policy.covers(status) || !grant.Allows("content.read_draft", status.Locale, content) || policy.operations.Has(PersonalKeySave) && !grant.Allows("content", status.Locale, content) {
		return ErrForbidden
	}
	if err := s.lockActiveDraftType(ctx, tx, a.SiteID, status.TypeID); err != nil {
		return err
	}
	if err := s.lockEditorialItem(ctx, tx, a.SiteID, content); err != nil {
		return err
	}
	current, err := s.contentStatus(ctx, tx, a.SiteID, content)
	if err != nil {
		return err
	}
	if current.TypeID != status.TypeID || current.Locale != status.Locale || current.Trashed {
		return ErrConflict
	}
	return nil
}

func (s *Store) CreatePersonalKey(ctx context.Context, a EditorialAuthority, name string, input PersonalKeyPolicy) (IssuedPersonalKey, error) {
	if a.Kind != EditorialSession || !a.valid() {
		return IssuedPersonalKey{}, ErrEditorialCredentials
	}
	if !validPersonalKeyName(name) {
		return IssuedPersonalKey{}, ErrInvalid
	}
	if _, err := normalizePersonalKeyPolicy(input, s.now()); err != nil {
		return IssuedPersonalKey{}, personalKeyError(err)
	}
	id, err := s.newID()
	if err != nil {
		return IssuedPersonalKey{}, personalKeyError(err)
	}
	credential, digest, err := newPersonalKeyCredential(id)
	if err != nil {
		return IssuedPersonalKey{}, personalKeyError(err)
	}
	var result IssuedPersonalKey
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		manager, err := s.lockPersonalKeyManager(ctx, tx, a, a.ActorID, false)
		if err != nil {
			return err
		}
		policy, err := normalizePersonalKeyPolicy(input, s.now())
		if err != nil {
			return err
		}
		if _, err := s.lockPersonalKeyAdmission(ctx, tx, a.SiteID, "issuance"); err != nil {
			return err
		}
		events, err := s.cleanupPersonalKeysForAdmission(ctx, tx, a, manager.ownerVersion)
		if err != nil {
			return err
		}
		var ownerAll, ownerActive, siteAll, siteActive int64
		err = tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*),COALESCE(SUM(CASE WHEN revoked_at IS NULL THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN owner_id=? THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN owner_id=? AND revoked_at IS NULL THEN 1 ELSE 0 END),0) FROM site_api_keys WHERE site_id=?"), s.id(a.ActorID), s.id(a.ActorID), s.id(a.SiteID)).Scan(&siteAll, &siteActive, &ownerAll, &ownerActive)
		if err != nil {
			return err
		}
		if ownerAll >= PersonalKeyOwnerRetainedLimit || ownerActive >= PersonalKeyOwnerLimit || siteAll >= PersonalKeySiteRetainedLimit || siteActive >= PersonalKeySiteLimit {
			return ErrPersonalKeyQuota
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO site_api_keys(site_id,key_id,owner_id,created_by,name,secret_digest,key_version,credential_version,policy_version,restore_epoch,scope_locale,scope_type_id,scope_content_id,created_at,updated_at,expires_at,revoked_at,revoked_reason,last_used_at) VALUES(?,?,?,?,?,?,1,?,?,?,?,?,?,?,?,?,NULL,'',NULL)"), s.id(a.SiteID), s.id(id), s.id(a.ActorID), s.id(a.ActorID), name, digest, manager.ownerVersion, PersonalKeyPolicyVersion, s.nullableID(a.ExpectedEpoch), nullableKeyLocale(policy.locale), s.nullableID(policy.typ), s.nullableID(policy.content), now, now, policy.expires)
		if err != nil {
			return err
		}
		if err := s.writePersonalKeyOperations(ctx, tx, a.SiteID, id, policy.operations); err != nil {
			return err
		}
		if err := s.personalKeyManagerRecovery(ctx, tx, a); err != nil {
			return err
		}
		if err := s.validatePersonalKeyIssueScope(ctx, tx, a, manager.grant, policy); err != nil {
			return err
		}
		record, err := s.readPersonalKey(ctx, tx, a.SiteID, id, "")
		if err != nil {
			return err
		}
		events = append(events, personalKeyLifecycleEvent(a.ActorID, record, "created", ""))
		if err := s.writePersonalKeyEvents(ctx, tx, a.SiteID, "lifecycle", events); err != nil {
			return err
		}
		if !s.now().Before(policy.expires) {
			return ErrPersonalKeyExpired
		}
		if err := s.personalKeyManagerCurrent(manager); err != nil {
			return err
		}
		result = IssuedPersonalKey{Key: record.public(s.now(), manager.ownerVersion, manager.ownerActive, a.ExpectedEpoch), Credential: credential, Release: s.keyManagementRelease(a, manager, a.ActorID, false, &record, true)}
		return nil
	})
	if err != nil {
		return IssuedPersonalKey{}, personalKeyError(err)
	}
	return result, nil
}

func nullableKeyLocale(locale string) any {
	if locale == "" {
		return nil
	}
	return locale
}
func (s *Store) writePersonalKeyOperations(ctx context.Context, tx *sql.Tx, site, key uuid.UUID, operations machineops.Set) error {
	for _, operation := range operations.Entries() {
		if _, err := tx.ExecContext(ctx, s.bind("INSERT INTO site_api_key_operations(site_id,key_id,operation_id,semantic_version) VALUES(?,?,?,?)"), s.id(site), s.id(key), operation.ID, operation.SemanticVersion); err != nil {
			return err
		}
	}
	return nil
}
