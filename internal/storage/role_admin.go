package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
)

// ErrRoleRestricted means a user manager lacks a capability of the current or proposed role.
var ErrRoleRestricted = fmt.Errorf("role exceeds manager capabilities: %w", ErrForbidden)

// RoleRestrictedError is ErrRoleRestricted with the capabilities that the manager lacks.
type RoleRestrictedError struct{ Missing []string }

func (e *RoleRestrictedError) Error() string {
	return ErrRoleRestricted.Error() + ": " + strings.Join(e.Missing, ", ")
}

func (e *RoleRestrictedError) Unwrap() error { return ErrRoleRestricted }

func roleRestricted(actor Access, role RoleCapabilities) error {
	return &RoleRestrictedError{capabilityNames(effectiveCapabilities(role) &^ actor.siteManagedCapabilities())}
}

// ErrRoleInUse means a custom role still has accounts holding it.
var ErrRoleInUse = errors.New("custom role is assigned to accounts")

// Custom role writes made through the desk or the REST API. They check that
// the actor holds the users capability site-wide under the site's access lock
// and record every change in the account audit. Only an administrator writes
// a role with capabilities the actor does not hold. The Administrator role is
// built in and fixed, and the last-administrator check on grants keeps one
// holder.

func validRoleWrite(id, label string, expected int64) bool {
	return IsCustomRole(id) && label != "" && strings.TrimSpace(label) == label &&
		len(label) <= 128 && portableText(label) && expected >= 0 && expected != math.MaxInt64
}

type roleWriteRunner func(func(*sql.Tx) error) error

// roleWriteAuthority locks the actor's authority and returns its ID and access.
type roleWriteAuthority func(*sql.Tx) (uuid.UUID, Access, error)

// managedRoleActor authorizes a desk role write by the actor's current grant.
func (s *Store) managedRoleActor(ctx context.Context, siteID, actorID uuid.UUID) roleWriteAuthority {
	return func(tx *sql.Tx) (uuid.UUID, Access, error) {
		actor, err := s.lockManagedActor(ctx, tx, siteID, actorID)
		return actorID, actor.Access(), err
	}
}

// CreateManagedSiteRole defines a new custom role with no holders.
func (s *Store) CreateManagedSiteRole(ctx context.Context, siteID, actorID uuid.UUID, id, label string, capabilities []string) (RoleDefinition, error) {
	if actorID == uuid.Nil {
		return RoleDefinition{}, ErrInvalid
	}
	return s.createManagedSiteRole(ctx, siteID, id, label, capabilities, func(f func(*sql.Tx) error) error { return s.runWrite(ctx, f) }, s.managedRoleActor(ctx, siteID, actorID))
}

func (s *Store) createManagedSiteRole(ctx context.Context, siteID uuid.UUID, id, label string, capabilities []string, run roleWriteRunner, authorize roleWriteAuthority) (RoleDefinition, error) {
	if siteID == uuid.Nil || !validRoleWrite(id, label, 0) {
		return RoleDefinition{}, ErrInvalid
	}
	bits, err := parseRoleCapabilities(capabilities)
	if err != nil {
		return RoleDefinition{}, err
	}
	result := RoleDefinition{ID: id, Label: label, Capabilities: capabilityNames(bits), Version: 1}
	err = run(func(tx *sql.Tx) error {
		actorID, actor, err := authorize(tx)
		if err != nil {
			return err
		}
		if !manages(actor, id, bits) {
			return roleRestricted(actor, bits)
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_roles(site_id,role_id,label,capabilities,version) VALUES (?,?,?,?,1)`),
			s.id(siteID), id, label, bits)
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, actorID, AuditRoleCreated, uuid.Nil, id,
			RoleAuditDetails{Label: label, Capabilities: result.Capabilities})
	})
	if err != nil {
		return RoleDefinition{}, err
	}
	return result, nil
}

// UpdateManagedSiteRole revises a custom role at the expected version. A
// capability change ends the sessions of every account holding the role in
// the same transaction; the count of those accounts is returned.
func (s *Store) UpdateManagedSiteRole(ctx context.Context, siteID, actorID uuid.UUID, id, label string, capabilities []string, expected int64) (RoleDefinition, int64, error) {
	if actorID == uuid.Nil {
		return RoleDefinition{}, 0, ErrInvalid
	}
	return s.updateManagedSiteRole(ctx, siteID, id, label, capabilities, expected, func(f func(*sql.Tx) error) error { return s.runWrite(ctx, f) }, s.managedRoleActor(ctx, siteID, actorID))
}

func (s *Store) updateManagedSiteRole(ctx context.Context, siteID uuid.UUID, id, label string, capabilities []string, expected int64, run roleWriteRunner, authorize roleWriteAuthority) (RoleDefinition, int64, error) {
	if siteID == uuid.Nil || expected < 1 || !validRoleWrite(id, label, expected) {
		return RoleDefinition{}, 0, ErrInvalid
	}
	bits, err := parseRoleCapabilities(capabilities)
	if err != nil {
		return RoleDefinition{}, 0, err
	}
	result := RoleDefinition{ID: id, Label: label, Capabilities: capabilityNames(bits), Version: expected + 1}
	var signedOut int64
	err = run(func(tx *sql.Tx) error {
		signedOut = 0
		result.Version = expected + 1
		actorID, actor, err := authorize(tx)
		if err != nil {
			return err
		}
		// Prove the issuer before updating the role or ending holder sessions
		// in case the caller holds the custom role being edited.
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		site := s.id(siteID)
		var current int64
		var oldLabel string
		var oldBits RoleCapabilities
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version,label,capabilities FROM site_roles
			WHERE site_id=? AND role_id=? FOR UPDATE`), site, id).Scan(&current, &oldLabel, &oldBits)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != expected {
			return ErrConflict
		}
		if !manages(actor, id, oldBits) || !manages(actor, id, bits) {
			return roleRestricted(actor, oldBits|bits)
		}
		if oldLabel == label && oldBits == bits {
			result.Version = current
			return nil
		}
		if err = s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_roles SET label=?,capabilities=?,version=?
			WHERE site_id=? AND role_id=?`), label, bits, result.Version, site, id); err != nil {
			return err
		}
		if bits != oldBits {
			if err = tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(DISTINCT user_id) FROM site_user_grants WHERE site_id=? AND custom_role=?`),
				site, id).Scan(&signedOut); err != nil {
				return err
			}
			if err = s.revokeRoleHolders(ctx, tx, siteID, id); err != nil {
				return err
			}
		}
		details := RoleAuditDetails{Label: label, Capabilities: result.Capabilities, SignedOut: signedOut,
			PreviousCapabilities: capabilityNames(oldBits)}
		if oldLabel != label {
			details.PreviousLabel = oldLabel
		}
		return s.writeAccountAudit(ctx, tx, siteID, actorID, AuditRoleUpdated, uuid.Nil, id, details)
	})
	if err != nil {
		return RoleDefinition{}, 0, err
	}
	return result, signedOut, nil
}

// revokeRoleHolders invalidates the credentials, reset links, sessions,
// personal integration keys, and AI agent connections (including pending
// approval requests) of every account holding a custom role.
func (s *Store) revokeRoleHolders(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, id string) error {
	site := s.id(siteID)
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT DISTINCT user_id FROM site_user_grants WHERE site_id=? AND custom_role=?`), site, id)
	if err != nil {
		return err
	}
	var holders []uuid.UUID
	for rows.Next() {
		var uid uuid.UUID
		if err := rows.Scan(&uid); err != nil {
			rows.Close()
			return err
		}
		holders = append(holders, uid)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1
		WHERE site_id=? AND user_id IN (SELECT user_id FROM site_user_grants WHERE site_id=? AND custom_role=?)`), site, site, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET `+clearPasswordReset+
		` WHERE site_id=? AND token_digest IS NOT NULL AND user_id IN
		(SELECT user_id FROM site_user_grants WHERE site_id=? AND custom_role=?)`), site, site, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id IN
		(SELECT user_id FROM site_user_grants WHERE site_id=? AND custom_role=?)`), site, site, id); err != nil {
		return err
	}
	for _, uid := range holders {
		if err := s.disarmPersonalKeysTx(ctx, tx, siteID, uid, "owner_changed", false); err != nil {
			return err
		}
		if err := s.revokeUserAgentConnections(ctx, tx, siteID, uid); err != nil {
			return err
		}
	}
	return nil
}

// DeleteManagedSiteRole removes a custom role at the expected version. A role
// that any account still holds is refused; move those accounts first.
func (s *Store) DeleteManagedSiteRole(ctx context.Context, siteID, actorID uuid.UUID, id string, expected int64) error {
	if actorID == uuid.Nil {
		return ErrInvalid
	}
	return s.deleteManagedSiteRole(ctx, siteID, id, expected, func(f func(*sql.Tx) error) error { return s.runWrite(ctx, f) }, s.managedRoleActor(ctx, siteID, actorID))
}

func (s *Store) deleteManagedSiteRole(ctx context.Context, siteID uuid.UUID, id string, expected int64, run roleWriteRunner, authorize roleWriteAuthority) error {
	if siteID == uuid.Nil || !IsCustomRole(id) || expected < 1 || expected == math.MaxInt64 {
		return ErrInvalid
	}
	return run(func(tx *sql.Tx) error {
		actorID, actor, err := authorize(tx)
		if err != nil {
			return err
		}
		site := s.id(siteID)
		var current int64
		var label string
		var bits RoleCapabilities
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version,label,capabilities FROM site_roles
			WHERE site_id=? AND role_id=? FOR UPDATE`), site, id).Scan(&current, &label, &bits)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != expected {
			return ErrConflict
		}
		if !manages(actor, id, bits) {
			return roleRestricted(actor, bits)
		}
		var held bool
		if err = tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_user_grants WHERE site_id=? AND custom_role=?)`),
			site, id).Scan(&held); err != nil {
			return err
		}
		if held {
			return ErrRoleInUse
		}
		if err = s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_roles WHERE site_id=? AND role_id=?`), site, id); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, actorID, AuditRoleDeleted, uuid.Nil, id,
			RoleAuditDetails{Label: label, Capabilities: capabilityNames(bits)})
	})
}
