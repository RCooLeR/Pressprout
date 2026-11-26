package storage

import (
	"context"
	"database/sql"
	"errors"
	"iter"
	"time"

	"github.com/google/uuid"
)

// AccountExport contains only the subject's account data and session summary.
type AccountExport struct {
	FormatVersion  int                          `json:"format_version"`
	ExportedAt     time.Time                    `json:"exported_at"`
	SiteID         uuid.UUID                    `json:"site_id"`
	UserID         uuid.UUID                    `json:"user_id"`
	Username       string                       `json:"username"`
	RecoveryEmail  string                       `json:"recovery_email,omitempty"`
	Role           string                       `json:"role"`
	Locale         string                       `json:"locale,omitempty"`
	ContentID      uuid.UUID                    `json:"content_id,omitzero"`
	Capabilities   []string                     `json:"capabilities"`
	ActiveSessions AccountSessionExport         `json:"active_sessions"`
	DownloadQuotas []AccountDownloadQuotaExport `json:"download_quotas,omitempty"`
}

type AccountSessionExport struct {
	Count          int64     `json:"count"`
	FirstExpiresAt time.Time `json:"first_expires_at"`
	LastExpiresAt  time.Time `json:"last_expires_at"`
}

// AccountForExport collects the whole export for callers that need a value.
// The account download uses VisitAccountExport to keep memory bounded.
func (s *Store) AccountForExport(ctx context.Context, siteID uuid.UUID, digest [32]byte, now time.Time) (AccountExport, error) {
	var result AccountExport
	err := s.VisitAccountExport(ctx, siteID, digest, now, func(profile AccountExport, quotas iter.Seq2[AccountDownloadQuotaExport, error]) error {
		result = profile
		for quota, err := range quotas {
			if err != nil {
				return err
			}
			result.DownloadQuotas = append(result.DownloadQuotas, quota)
		}
		return nil
	})
	if err != nil {
		return AccountExport{}, err
	}
	return result, nil
}

// VisitAccountExport authenticates and reads account data in one snapshot. The
// callback can iterate the account's quotas once before returning. A caller
// requesting only the profile does not issue the quota query.
func (s *Store) VisitAccountExport(ctx context.Context, siteID uuid.UUID, digest [32]byte, now time.Time,
	visit func(AccountExport, iter.Seq2[AccountDownloadQuotaExport, error]) error) error {
	if siteID == uuid.Nil {
		return ErrInvalid
	}
	now = now.UTC().Truncate(time.Microsecond)
	result := AccountExport{FormatVersion: 1, ExportedAt: now, SiteID: siteID}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var object uuid.NullUUID
	var grant UserGrant
	// The active session join is constrained by the user/expiry index and the
	// credential generation. The authenticating session guarantees a summary.
	err = tx.QueryRowContext(ctx, s.bind(`SELECT u.user_id,u.username,u.locale,u.object_id,`+effectiveRole+`,
		COALESCE(r.email,''),COUNT(*),MIN(active.expires_at),MAX(active.expires_at)
		FROM user_sessions s JOIN site_users u ON u.site_id=s.site_id AND u.user_id=s.user_id
		AND u.username IS NOT NULL AND u.credential_version=s.credential_version`+siteRoleJoin+`
		JOIN user_sessions active ON active.site_id=u.site_id AND active.user_id=u.user_id
		AND active.credential_version=u.credential_version AND active.expires_at>?
		LEFT JOIN site_user_recovery r ON r.site_id=u.site_id AND r.user_id=u.user_id
		WHERE s.site_id=? AND s.token_digest=? AND s.expires_at>?
		GROUP BY u.user_id,u.username,u.locale,u.object_id,u.custom_role,u.role,cr.capabilities,r.email`),
		now, s.id(siteID), digest[:], now).
		Scan(&result.UserID, &result.Username, &result.Locale, &object, &result.Role, &grant.Capabilities,
			&result.RecoveryEmail, &result.ActiveSessions.Count, &result.ActiveSessions.FirstExpiresAt, &result.ActiveSessions.LastExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	result.ContentID = object.UUID
	grant.Role, grant.Locale, grant.ObjectID = result.Role, result.Locale, result.ContentID
	result.Capabilities = make([]string, 0, len(roleCapabilities)+1)
	for _, capability := range roleCapabilities {
		if grant.Allows(capability.name, grant.Locale, grant.ObjectID) {
			result.Capabilities = append(result.Capabilities, capability.name)
		}
	}
	if grant.Allows("site.operate", grant.Locale, grant.ObjectID) {
		result.Capabilities = append(result.Capabilities, "site.operate")
	}
	result.ActiveSessions.FirstExpiresAt = result.ActiveSessions.FirstExpiresAt.UTC()
	result.ActiveSessions.LastExpiresAt = result.ActiveSessions.LastExpiresAt.UTC()
	if err := visit(result, s.accountDownloadQuotas(ctx, tx, siteID, result.UserID)); err != nil {
		return err
	}
	return tx.Commit()
}
