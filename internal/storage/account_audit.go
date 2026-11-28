package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Actions recorded in the account audit. Each names what changed: a custom
// role, or how one account signs in or is recovered. Entries never hold a
// password, code, token, provider identity or mail address.
const (
	AuditRoleCreated            = "role.created"
	AuditRoleUpdated            = "role.updated"
	AuditRoleDeleted            = "role.deleted"
	AuditAuthenticatorReset     = "account.authenticator_reset"
	AuditFederationLinked       = "account.federation_linked"
	AuditFederationUnlinked     = "account.federation_unlinked"
	AuditRecoveryEmailRequested = "account.recovery_email_requested"
	AuditRecoveryEmailConfirmed = "account.recovery_email_confirmed"
	AuditRecoveryEmailRemoved   = "account.recovery_email_removed"
)

// RoleAuditDetails describes a custom role change. Previous values are set
// for updates; SignedOut counts the accounts whose sessions the change ended.
type RoleAuditDetails struct {
	Label                string   `json:"label"`
	Capabilities         []string `json:"capabilities"`
	PreviousLabel        string   `json:"previous_label,omitempty"`
	PreviousCapabilities []string `json:"previous_capabilities,omitempty"`
	SignedOut            int64    `json:"signed_out,omitempty"`
}

// AuthenticatorResetDetails says whether the account was told by mail.
type AuthenticatorResetDetails struct {
	Notified bool `json:"notified"`
}

// AccountAuditEntry is one recorded change. ActorID is nil for a trusted
// local operator command; usernames are empty for erased accounts.
type AccountAuditEntry struct {
	ID            uuid.UUID
	ActorID       uuid.UUID
	ActorUsername string
	Action        string
	UserID        uuid.UUID
	Username      string
	RoleID        string
	Details       json.RawMessage
	CreatedAt     time.Time
}

// AccountAuditQuery narrows an audit page to one account or one custom role,
// or to one kind of entry: "role" (custom role changes) or "account" (changes
// to one account). Before continues after an entry ID from a previous page.
type AccountAuditQuery struct {
	UserID uuid.UUID
	RoleID string
	Kind   string
	Before uuid.UUID
}

func (s *Store) writeAccountAudit(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID, action string, userID uuid.UUID, roleID string, details any) error {
	if details == nil {
		details = struct{}{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	if len(raw) > 4096 || raw[0] != '{' {
		return ErrInvalid
	}
	id, err := s.newID()
	if err != nil {
		return err
	}
	var role any
	if roleID != "" {
		role = roleID
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_account_audit
		(site_id,audit_id,actor_id,action,user_id,role_id,details,created_at) VALUES (?,?,?,?,?,?,?,?)`),
		s.id(siteID), s.id(id), s.nullableID(actorID), action, s.nullableID(userID), role, string(raw),
		s.now().UTC().Truncate(time.Microsecond))
	return err
}

// AccountAudit pages recorded account and role changes for a current
// site-wide operator, newest first.
func (s *Store) AccountAudit(ctx context.Context, siteID, actorID uuid.UUID, filter AccountAuditQuery, limit int) ([]AccountAuditEntry, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || limit < 1 || limit > 101 ||
		(filter.RoleID != "" && !IsCustomRole(filter.RoleID)) || (filter.RoleID != "" && filter.UserID != uuid.Nil) ||
		(filter.Kind != "" && filter.Kind != "role" && filter.Kind != "account") {
		return nil, ErrInvalid
	}
	query := `SELECT e.audit_id,e.actor_id,a.username,e.action,e.user_id,u.username,e.role_id,e.details,e.created_at
		FROM site_account_audit e
		LEFT JOIN site_users a ON a.site_id=e.site_id AND a.user_id=e.actor_id
		LEFT JOIN site_users u ON u.site_id=e.site_id AND u.user_id=e.user_id
		WHERE e.site_id=?`
	args := []any{s.id(siteID)}
	if filter.UserID != uuid.Nil {
		query += ` AND e.user_id=?`
		args = append(args, s.id(filter.UserID))
	}
	if filter.RoleID != "" {
		query += ` AND e.role_id=?`
		args = append(args, filter.RoleID)
	}
	switch filter.Kind {
	case "role":
		query += ` AND e.role_id IS NOT NULL`
	case "account":
		query += ` AND e.user_id IS NOT NULL`
	}
	if filter.Before != uuid.Nil {
		query += ` AND e.audit_id<?`
		args = append(args, s.id(filter.Before))
	}
	query += ` ORDER BY e.audit_id DESC LIMIT ?`
	args = append(args, limit)
	var entries []AccountAuditEntry
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireUserAdministrator(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		entries = make([]AccountAuditEntry, 0, limit)
		for rows.Next() {
			var entry AccountAuditEntry
			var actor, user uuid.NullUUID
			var actorName, userName, role sql.NullString
			var details []byte
			if err := rows.Scan(&entry.ID, &actor, &actorName, &entry.Action, &user, &userName, &role, &details, &entry.CreatedAt); err != nil {
				return err
			}
			if !json.Valid(details) {
				return errors.New("invalid stored account audit details")
			}
			entry.ActorID, entry.ActorUsername = actor.UUID, actorName.String
			entry.UserID, entry.Username, entry.RoleID = user.UUID, userName.String, role.String
			entry.Details = json.RawMessage(details)
			entry.CreatedAt = entry.CreatedAt.UTC()
			entries = append(entries, entry)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}
