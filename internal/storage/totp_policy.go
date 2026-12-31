package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
)

const maxTOTPPolicyRoles = 64

// TOTPPolicy defines which roles on a site must enroll a TOTP authenticator.
// RequiredRoles holds sorted unique role IDs (built-in role names or
// custom:<name>) or ["*"] to require TOTP for every role.
type TOTPPolicy struct {
	RequiredRoles []string  `json:"required_roles"`
	Version       int64     `json:"version"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
}

// ValidateTOTPPolicyRoles validates and normalizes a TOTP policy role list.
func ValidateTOTPPolicyRoles(roles []string) ([]string, error) {
	if len(roles) == 0 {
		return []string{}, nil
	}
	if len(roles) > maxTOTPPolicyRoles {
		return nil, fmt.Errorf("%w: at most %d roles may be configured", ErrInvalid, maxTOTPPolicyRoles)
	}
	seen := make(map[string]bool, len(roles))
	out := make([]string, 0, len(roles))
	for _, role := range roles {
		if seen[role] {
			return nil, fmt.Errorf("%w: duplicate role %q", ErrInvalid, role)
		}
		if role == "*" {
			if len(roles) > 1 {
				return nil, fmt.Errorf("%w: wildcard '*' cannot be combined with specific roles", ErrInvalid)
			}
			return []string{"*"}, nil
		}
		if _, _, err := persistedRole(role); err != nil {
			return nil, fmt.Errorf("%w: unsupported role %q", ErrInvalid, role)
		}
		seen[role] = true
		out = append(out, role)
	}
	slices.Sort(out)
	return out, nil
}

// TOTPRequiredForAccess reports whether policy requires TOTP enrollment for
// any active non-empty grant in acc.
func TOTPRequiredForAccess(policy TOTPPolicy, acc Access) bool {
	if len(policy.RequiredRoles) == 0 {
		return false
	}
	grants := acc.Grants()
	if len(grants) == 0 {
		return false
	}
	allRequired := slices.Contains(policy.RequiredRoles, "*")
	for _, g := range grants {
		if !g.nonEmpty() {
			continue
		}
		if allRequired || slices.Contains(policy.RequiredRoles, g.Role) {
			return true
		}
	}
	return false
}

// ReadTOTPPolicy returns the site's saved TOTP policy, or an empty policy at
// version 0 when none has been saved yet.
func (s *Store) ReadTOTPPolicy(ctx context.Context, siteID uuid.UUID) (TOTPPolicy, error) {
	if siteID == uuid.Nil {
		return TOTPPolicy{}, ErrInvalid
	}
	var raw string
	var version int64
	var updatedAt time.Time
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT required_roles, version, updated_at FROM site_totp_policy WHERE site_id = ?`),
		s.id(siteID)).Scan(&raw, &version, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return TOTPPolicy{RequiredRoles: []string{}}, nil
	}
	if err != nil {
		return TOTPPolicy{}, err
	}
	roles, err := decodeTOTPPolicyRoles([]byte(raw))
	if err != nil {
		return TOTPPolicy{}, err
	}
	return TOTPPolicy{
		RequiredRoles: roles,
		Version:       version,
		UpdatedAt:     updatedAt.UTC(),
	}, nil
}

// SaveTOTPPolicy persists the site's mandatory TOTP policy while proving the
// caller's site-wide settings capability, session validity, and CAS version.
func (s *Store) SaveTOTPPolicy(ctx context.Context, a EditorialAuthority, expectedVersion int64, requiredRoles []string) (TOTPPolicy, error) {
	if expectedVersion < 0 {
		return TOTPPolicy{}, ErrInvalid
	}
	clean, err := ValidateTOTPPolicyRoles(requiredRoles)
	if err != nil {
		return TOTPPolicy{}, err
	}
	encoded, err := json.Marshal(clean)
	if err != nil {
		return TOTPPolicy{}, err
	}
	saved := TOTPPolicy{RequiredRoles: clean}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		if !grant.Access().Site(CapSettings) {
			return ErrForbidden
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		site := s.id(a.SiteID)
		if expectedVersion == 0 {
			var existing int64
			err = tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_totp_policy WHERE site_id = ? FOR UPDATE`), site).Scan(&existing)
			if err == nil {
				return ErrConflict
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_totp_policy (site_id, required_roles, version, updated_at) VALUES (?, ?, 1, ?)`),
				site, string(encoded), now); err != nil {
				if uniqueViolation(err) {
					return ErrConflict
				}
				return err
			}
			saved.Version = 1
		} else {
			res, err := tx.ExecContext(ctx, s.bind(`UPDATE site_totp_policy SET required_roles = ?, version = version + 1, updated_at = ? WHERE site_id = ? AND version = ?`),
				string(encoded), now, site, expectedVersion)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrConflict
			}
			saved.Version = expectedVersion + 1
		}
		saved.UpdatedAt = now
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return TOTPPolicy{}, err
	}
	return saved, nil
}

// VerifyTOTPPolicy verifies every persisted site_totp_policy row before backup
// or restore release.
func (s *Store) VerifyTOTPPolicy(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT site_id, required_roles, version FROM site_totp_policy`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var siteID uuid.UUID
		var raw string
		var version int64
		if err := rows.Scan(&siteID, &raw, &version); err != nil {
			return err
		}
		if siteID == uuid.Nil || version < 1 {
			return fmt.Errorf("%w: invalid site TOTP policy row", ErrInvalid)
		}
		if _, err := decodeTOTPPolicyRoles([]byte(raw)); err != nil {
			return fmt.Errorf("%w: site TOTP policy JSON: %v", ErrInvalid, err)
		}
	}
	return rows.Err()
}

func decodeTOTPPolicyRoles(raw []byte) ([]string, error) {
	var roles []string
	if err := json.Unmarshal(raw, &roles); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return ValidateTOTPPolicyRoles(roles)
}
