package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/google/uuid"
)

// ModuleTarget contains only the live public revision and authorized actor.
type ModuleTarget struct {
	ActorID, ContentID   uuid.UUID
	Revision, Generation int64
	TypeKey, Locale      string
	Body                 json.RawMessage
	activation           moduleActivation
}

const moduleTargetJoins = `FROM user_sessions s
	JOIN site_users u ON u.site_id=s.site_id AND u.user_id=s.user_id
		AND u.username IS NOT NULL AND u.credential_version=s.credential_version
	JOIN published_items p ON p.site_id=s.site_id AND p.visibility='public'
	JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.trashed=FALSE
		AND i.publication_generation=p.publication_generation
	JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
		AND r.normalized_path=p.canonical_path AND r.kind='canonical'
	JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision`

// Keep the operator predicate consistent with UserGrant.Allows("site.operate", ...).
const moduleTargetWhere = ` WHERE s.site_id=? AND s.token_digest=? AND s.expires_at>?
		AND p.content_id=? AND p.revision=?
		AND u.role='admin' AND u.custom_role IS NULL AND u.locale='' AND u.object_id IS NULL`

const moduleTargetSQL = moduleTargetJoins + moduleTargetWhere

var moduleActionID = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)

// ModuleActionCatalog returns the eligible publication's type and active package
// identities from one snapshot without reading the revision body.
func (s *Store) ModuleActionCatalog(ctx context.Context, siteID uuid.UUID, session [32]byte, contentID uuid.UUID, revision int64) (string, []ModulePackage, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil || revision < 1 {
		return "", nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT t.api_key,m.module_id,m.package_version,m.package_digest `+
		moduleTargetJoins+` LEFT JOIN module_states m ON m.enabled=TRUE`+moduleTargetWhere),
		s.id(siteID), session[:], s.now().UTC(), s.id(contentID), revision)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var typeKey string
	var packages []ModulePackage
	for rows.Next() {
		var id, version, digest sql.NullString
		if err := rows.Scan(&typeKey, &id, &version, &digest); err != nil {
			return "", nil, err
		}
		if id.Valid && version.Valid && digest.Valid {
			packages = append(packages, ModulePackage{ID: id.String, Version: version.String, Digest: digest.String})
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	if typeKey == "" {
		return "", nil, ErrNotFound
	}
	return typeKey, packages, nil
}

// ModulePublishedTarget checks the operator session and exact revision before
// returning public article bytes for a compiled action.
func (s *Store) ModulePublishedTarget(ctx context.Context, siteID uuid.UUID, session [32]byte, contentID uuid.UUID, revision int64) (ModuleTarget, error) {
	return s.modulePublishedTarget(ctx, s.db, siteID, session, contentID, revision)
}

// OwnedModulePublishedTarget reads the action target while its owner is enabled.
func (s *Store) OwnedModulePublishedTarget(ctx context.Context, owner string, siteID uuid.UUID, session [32]byte, contentID uuid.UUID, revision int64) (ModuleTarget, error) {
	return withModuleAuthority(ctx, s, owner, moduleActivation{}, func(tx *sql.Tx, actual moduleActivation) (ModuleTarget, error) {
		target, err := s.modulePublishedTarget(ctx, tx, siteID, session, contentID, revision)
		target.activation = actual
		return target, err
	})
}

func (s *Store) modulePublishedTarget(ctx context.Context, db rowQueryer, siteID uuid.UUID, session [32]byte, contentID uuid.UUID, revision int64) (ModuleTarget, error) {
	var target ModuleTarget
	if siteID == uuid.Nil || contentID == uuid.Nil || revision < 1 {
		return target, ErrInvalid
	}
	var body []byte
	err := db.QueryRowContext(ctx, s.bind(`SELECT u.user_id,p.content_id,p.revision,p.publication_generation,t.api_key,p.locale,a.body `+
		moduleTargetSQL), s.id(siteID), session[:], s.now().UTC(), s.id(contentID), revision).
		Scan(&target.ActorID, &target.ContentID, &target.Revision, &target.Generation, &target.TypeKey, &target.Locale, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return ModuleTarget{}, ErrNotFound
	}
	target.Body = body
	return target, err
}

// RecordModuleAction confirms the live session and public generation again.
// Expiry, grant changes or withdrawing the revision invalidate a late result.
func (s *Store) RecordModuleAction(ctx context.Context, siteID uuid.UUID, session [32]byte, target ModuleTarget, action string) (uuid.UUID, error) {
	return s.recordModuleAction(ctx, s.db, siteID, session, target, action)
}

// RecordOwnedModuleAction rechecks module state and records the audit in
// the same transaction, so deactivation cannot interleave with the commit.
func (s *Store) RecordOwnedModuleAction(ctx context.Context, owner string, siteID uuid.UUID, session [32]byte, target ModuleTarget, action string) (uuid.UUID, error) {
	if target.activation.owner == "" {
		return uuid.Nil, ErrModuleDisabled
	}
	return withModuleAuthority(ctx, s, owner, target.activation, func(tx *sql.Tx, _ moduleActivation) (uuid.UUID, error) {
		return s.recordModuleAction(ctx, tx, siteID, session, target, action)
	})
}

func (s *Store) recordModuleAction(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, siteID uuid.UUID, session [32]byte, target ModuleTarget, action string) (uuid.UUID, error) {
	if siteID == uuid.Nil || target.ContentID == uuid.Nil || target.ActorID == uuid.Nil ||
		target.Revision < 1 || target.Generation < 1 || len(action) > 64 || !moduleActionID.MatchString(action) {
		return uuid.Nil, ErrInvalid
	}
	auditID, err := s.newID()
	if err != nil {
		return uuid.Nil, err
	}
	now := s.now().UTC()
	result, err := db.ExecContext(ctx, s.bind(`INSERT INTO audit_entries
		(audit_id,site_id,content_id,actor_id,action,revision,publication_generation,created_at)
		SELECT ?,p.site_id,p.content_id,u.user_id,?,p.revision,p.publication_generation,? `+moduleTargetSQL+
		` AND p.publication_generation=? AND u.user_id=?`),
		s.id(auditID), action, now, s.id(siteID), session[:], now, s.id(target.ContentID), target.Revision,
		target.Generation, s.id(target.ActorID))
	if err != nil {
		return uuid.Nil, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return uuid.Nil, err
	}
	if count != 1 {
		return uuid.Nil, ErrConflict
	}
	return auditID, nil
}
