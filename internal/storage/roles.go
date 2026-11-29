package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

type RoleCapabilities int64

// These bits are part of the stored role format.
const (
	roleReadDraft          RoleCapabilities = 1
	roleEdit               RoleCapabilities = 2
	rolePreview            RoleCapabilities = 4
	rolePublish            RoleCapabilities = 8
	roleModerateDiscussion RoleCapabilities = 16
	roleManageThemes       RoleCapabilities = 32
	roleReviewForms        RoleCapabilities = 64
	roleDesignThemes       RoleCapabilities = 128
)

var roleCapabilities = []struct {
	name string
	bit  RoleCapabilities
}{
	{"content.read_draft", roleReadDraft}, {"content.edit", roleEdit},
	{"content.preview", rolePreview}, {"content.publish", rolePublish},
	{"discussion.moderate", roleModerateDiscussion},
	{"site.manage_themes", roleManageThemes},
	{"forms.review", roleReviewForms},
	{"site.design_themes", roleDesignThemes},
}

var customRoleID = regexp.MustCompile(`^custom:[a-z][a-z0-9-]{0,39}$`)

func IsCustomRole(role string) bool { return customRoleID.MatchString(role) }

type RoleDefinition struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
	Version      int64    `json:"version"`
}

func parseRoleCapabilities(names []string) (RoleCapabilities, error) {
	var bits RoleCapabilities
	for _, name := range names {
		var selected RoleCapabilities
		for _, c := range roleCapabilities {
			if c.name == name {
				selected = c.bit
				break
			}
		}
		if selected == 0 || bits&selected != 0 {
			return 0, ErrInvalid
		}
		bits |= selected
	}
	if bits != 0 && bits&roleReadDraft == 0 {
		return 0, ErrInvalid
	}
	return bits, nil
}

func capabilityNames(bits RoleCapabilities) []string {
	names := make([]string, 0, len(roleCapabilities))
	for _, c := range roleCapabilities {
		if bits&c.bit != 0 {
			names = append(names, c.name)
		}
	}
	return names
}

// Built-in-only SQL checks see NULL for custom members. Grant readers use
// the site-scoped join and zero capabilities if a role ever goes missing.
const siteRoleJoin = ` LEFT JOIN site_roles cr ON cr.site_id=u.site_id AND cr.role_id=u.custom_role`
const effectiveRoleName = `COALESCE(u.custom_role,u.role)`
const effectiveRole = effectiveRoleName + `,COALESCE(cr.capabilities,0)`

func persistedRole(role string) (builtIn, custom any, err error) {
	switch role {
	case "admin", "editor", "publisher", "translator":
		return role, nil, nil
	default:
		if IsCustomRole(role) {
			return nil, role, nil
		}
		return nil, nil, ErrInvalid
	}
}

func (s *Store) requireSiteRole(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, custom any) error {
	if custom == nil {
		return nil
	}
	var version int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_roles WHERE site_id=? AND role_id=?`), s.id(siteID), custom).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) SiteRole(ctx context.Context, siteID uuid.UUID, id string) (RoleDefinition, error) {
	if siteID == uuid.Nil || !IsCustomRole(id) {
		return RoleDefinition{}, ErrInvalid
	}
	var result RoleDefinition
	var bits RoleCapabilities
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT role_id,label,capabilities,version FROM site_roles WHERE site_id=? AND role_id=?`),
		s.id(siteID), id).Scan(&result.ID, &result.Label, &bits, &result.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return RoleDefinition{}, ErrNotFound
	}
	result.Capabilities = capabilityNames(bits)
	return result, err
}

func (s *Store) SiteRoles(ctx context.Context, siteID uuid.UUID, after string, limit int) ([]RoleDefinition, error) {
	if siteID == uuid.Nil || (after != "" && !IsCustomRole(after)) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT role_id,label,capabilities,version FROM site_roles
		WHERE site_id=? AND role_id>? ORDER BY role_id LIMIT ?`), s.id(siteID), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]RoleDefinition, 0, limit)
	for rows.Next() {
		var def RoleDefinition
		var bits RoleCapabilities
		if err := rows.Scan(&def.ID, &def.Label, &bits, &def.Version); err != nil {
			return nil, err
		}
		def.Capabilities = capabilityNames(bits)
		result = append(result, def)
	}
	return result, rows.Err()
}

// SetSiteRole installs or revises a custom role. Capability changes invalidate
// every assigned credential and its dependent preview grants in the same write.
func (s *Store) SetSiteRole(ctx context.Context, siteID uuid.UUID, id, label string, capabilities []string, expected int64) (RoleDefinition, error) {
	if siteID == uuid.Nil || !IsCustomRole(id) || label == "" || strings.TrimSpace(label) != label ||
		len(label) > 128 || !portableText(label) || expected < 0 || expected == math.MaxInt64 {
		return RoleDefinition{}, ErrInvalid
	}
	bits, err := parseRoleCapabilities(capabilities)
	if err != nil {
		return RoleDefinition{}, err
	}
	result := RoleDefinition{ID: id, Label: label, Capabilities: capabilityNames(bits), Version: expected + 1}
	// This is the trusted local operator command (pressprout role set): its
	// changes are audited with a nil actor in the same transaction.
	if expected == 0 {
		// A new definition has no grantees and can be prepared before bootstrap.
		err = s.runWrite(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_roles(site_id,role_id,label,capabilities,version) VALUES (?,?,?,?,1)`),
				s.id(siteID), id, label, bits)
			if uniqueViolation(err) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditRoleCreated, uuid.Nil, id,
				RoleAuditDetails{Label: label, Capabilities: result.Capabilities})
		})
		if err != nil {
			return RoleDefinition{}, err
		}
		return result, nil
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		// Use the same access-row → users order as grants. An existing user
		// row guarantees an access row; never reserve one before bootstrap.
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE dependency_generations SET generation=generation+1
			WHERE site_id=? AND scope='access' AND scope_key=''`), s.id(siteID)); err != nil {
			return err
		}
		var current int64
		var oldBits RoleCapabilities
		var oldLabel string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version,capabilities,label FROM site_roles
			WHERE site_id=? AND role_id=? FOR UPDATE`), s.id(siteID), id).Scan(&current, &oldBits, &oldLabel)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != expected {
			return ErrConflict
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_roles SET label=?,capabilities=?,version=?
			WHERE site_id=? AND role_id=?`), label, bits, result.Version, s.id(siteID), id); err != nil {
			return err
		}
		details := RoleAuditDetails{Label: label, Capabilities: result.Capabilities, PreviousLabel: oldLabel,
			PreviousCapabilities: capabilityNames(oldBits)}
		if bits == oldBits {
			return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditRoleUpdated, uuid.Nil, id, details)
		}
		signedOut, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1
			WHERE site_id=? AND custom_role=?`), s.id(siteID), id)
		if err != nil {
			return err
		}
		if details.SignedOut, err = signedOut.RowsAffected(); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET `+clearPasswordReset+
			` WHERE site_id=? AND token_digest IS NOT NULL AND user_id IN
			(SELECT user_id FROM site_users WHERE site_id=? AND custom_role=?)`), s.id(siteID), s.id(siteID), id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id IN
			(SELECT user_id FROM site_users WHERE site_id=? AND custom_role=?)`), s.id(siteID), s.id(siteID), id); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditRoleUpdated, uuid.Nil, id, details)
	})
	if err != nil {
		return RoleDefinition{}, err
	}
	return result, nil
}
