package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"

	"github.com/google/uuid"
)

// ErrRoleInUse means a custom role still has accounts holding it.
var ErrRoleInUse = errors.New("custom role is assigned to accounts")

// Custom role writes made through the desk or the REST API. They check the
// actor's current site-wide operator grant under the site's access lock and
// record every change in the account audit. A custom role can never carry
// site.operate, so no role edit can remove the Administrator's ability to
// manage users; the last-administrator check on grants keeps one holder.

func validRoleWrite(id, label string, expected int64) bool {
	return IsCustomRole(id) && label != "" && strings.TrimSpace(label) == label &&
		len(label) <= 128 && portableText(label) && expected >= 0 && expected != math.MaxInt64
}

// CreateManagedSiteRole defines a new custom role with no holders.
func (s *Store) CreateManagedSiteRole(ctx context.Context, siteID, actorID uuid.UUID, id, label string, capabilities []string) (RoleDefinition, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || !validRoleWrite(id, label, 0) {
		return RoleDefinition{}, ErrInvalid
	}
	bits, err := parseRoleCapabilities(capabilities)
	if err != nil {
		return RoleDefinition{}, err
	}
	result := RoleDefinition{ID: id, Label: label, Capabilities: capabilityNames(bits), Version: 1}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockManagedAccess(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_roles(site_id,role_id,label,capabilities,version) VALUES (?,?,?,?,1)`),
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
	if siteID == uuid.Nil || actorID == uuid.Nil || expected < 1 || !validRoleWrite(id, label, expected) {
		return RoleDefinition{}, 0, ErrInvalid
	}
	bits, err := parseRoleCapabilities(capabilities)
	if err != nil {
		return RoleDefinition{}, 0, err
	}
	result := RoleDefinition{ID: id, Label: label, Capabilities: capabilityNames(bits), Version: expected + 1}
	var signedOut int64
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		signedOut = 0
		if err := s.lockManagedAccess(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		site := s.id(siteID)
		var current int64
		var oldLabel string
		var oldBits RoleCapabilities
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version,label,capabilities FROM site_roles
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
			if err = tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM site_users WHERE site_id=? AND custom_role=?`),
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

// revokeRoleHolders invalidates the credentials, reset links and sessions of
// every account holding a custom role, as SetSiteRole does for the CLI.
func (s *Store) revokeRoleHolders(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, id string) error {
	site := s.id(siteID)
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1
		WHERE site_id=? AND custom_role=?`), site, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET `+clearPasswordReset+
		` WHERE site_id=? AND token_digest IS NOT NULL AND user_id IN
		(SELECT user_id FROM site_users WHERE site_id=? AND custom_role=?)`), site, site, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id IN
		(SELECT user_id FROM site_users WHERE site_id=? AND custom_role=?)`), site, site, id)
	return err
}

// DeleteManagedSiteRole removes a custom role at the expected version. A role
// that any account still holds is refused; move those accounts first.
func (s *Store) DeleteManagedSiteRole(ctx context.Context, siteID, actorID uuid.UUID, id string, expected int64) error {
	if siteID == uuid.Nil || actorID == uuid.Nil || !IsCustomRole(id) || expected < 1 || expected == math.MaxInt64 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockManagedAccess(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		site := s.id(siteID)
		var current int64
		var label string
		var bits RoleCapabilities
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version,label,capabilities FROM site_roles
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
		var held bool
		if err = tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_users WHERE site_id=? AND custom_role=?)`),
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
