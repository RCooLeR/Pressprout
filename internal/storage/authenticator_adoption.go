package storage

import (
	"context"

	"github.com/google/uuid"
)

// RoleAdoption counts a role's live accounts and how many of them have an
// authenticator or a linked provider sign-in. Neither factor is exposed.
type RoleAdoption struct {
	Role                                string
	Users, Authenticator, LinkedSignIn int
}

// AccountRef names one live account.
type AccountRef struct {
	UserID   uuid.UUID
	Username string
}

// AuthenticatorAdoption is the site's second-factor overview: counts per
// effective role and the first site operators who have no authenticator.
type AuthenticatorAdoption struct {
	Roles            []RoleAdoption
	OperatorsWithout []AccountRef
	// OperatorsWithoutTotal counts every operator without an authenticator.
	OperatorsWithoutTotal int
}

// maxListedOperators bounds the operators listed without an authenticator.
const maxListedOperators = 50

// The operator grant: the built-in admin role without a locale or object scope.
const siteOperatorCondition = `u.role='admin' AND u.custom_role IS NULL AND u.locale='' AND u.object_id IS NULL`
const hasAuthenticator = `EXISTS (SELECT 1 FROM site_user_totp t WHERE t.site_id=u.site_id AND t.user_id=u.user_id)`

// AuthenticatorAdoption reports second-factor adoption for the site.
func (s *Store) AuthenticatorAdoption(ctx context.Context, siteID uuid.UUID) (AuthenticatorAdoption, error) {
	if siteID == uuid.Nil {
		return AuthenticatorAdoption{}, ErrInvalid
	}
	report := AuthenticatorAdoption{Roles: []RoleAdoption{}, OperatorsWithout: []AccountRef{}}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT COALESCE(u.custom_role,u.role),COUNT(*),
		SUM(CASE WHEN `+hasAuthenticator+` THEN 1 ELSE 0 END),
		SUM(CASE WHEN EXISTS (SELECT 1 FROM federated_identities f WHERE f.site_id=u.site_id AND f.user_id=u.user_id) THEN 1 ELSE 0 END)
		FROM site_users u WHERE u.site_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL
		GROUP BY COALESCE(u.custom_role,u.role) ORDER BY COALESCE(u.custom_role,u.role)`), s.id(siteID))
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var role RoleAdoption
		var users, enrolled, linked int64
		if err := rows.Scan(&role.Role, &users, &enrolled, &linked); err != nil {
			rows.Close()
			return report, err
		}
		role.Users, role.Authenticator, role.LinkedSignIn = int(users), int(enrolled), int(linked)
		report.Roles = append(report.Roles, role)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return report, err
	}
	condition := ` FROM site_users u WHERE u.site_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL AND ` + siteOperatorCondition + ` AND NOT ` + hasAuthenticator
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*)`+condition), s.id(siteID)).Scan(&report.OperatorsWithoutTotal); err != nil {
		return report, err
	}
	operators, err := s.db.QueryContext(ctx, s.bind(`SELECT u.user_id,u.username`+condition+` ORDER BY u.username LIMIT ?`), s.id(siteID), maxListedOperators)
	if err != nil {
		return report, err
	}
	defer operators.Close()
	for operators.Next() {
		var account AccountRef
		if err := operators.Scan(&account.UserID, &account.Username); err != nil {
			return report, err
		}
		report.OperatorsWithout = append(report.OperatorsWithout, account)
	}
	return report, operators.Err()
}
