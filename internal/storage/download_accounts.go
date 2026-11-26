package storage

import (
	"context"
	"database/sql"
	"errors"
	"iter"

	"github.com/google/uuid"
)

// ErrDownloadAccountPolicy reports an account-required grant or an account
// supplied for a package without a shared account quota.
var ErrDownloadAccountPolicy = errors.New("account binding and a positive package account download limit are required together")

const liveDownloadAccount = `u.username IS NOT NULL AND u.erased_at IS NULL AND (u.role IS NOT NULL OR u.custom_role IS NOT NULL)`

func (s *Store) lockDownloadAccount(ctx context.Context, tx *sql.Tx, site, account uuid.UUID) error {
	mode := " FOR SHARE"
	if s.engine != PostgreSQL {
		mode = " LOCK IN SHARE MODE"
	}
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT u.user_id FROM site_users u
		WHERE u.site_id=? AND u.user_id=? AND `+liveDownloadAccount+mode), s.id(site), s.id(account)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) ensureDownloadAccountUsage(ctx context.Context, tx *sql.Tx, site, pack, account uuid.UUID) error {
	query := `INSERT INTO download_account_usage (site_id,package_id,account_id,downloads_used) VALUES (?,?,?,0)`
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (site_id,package_id,account_id) DO NOTHING"
	} else {
		query += " ON DUPLICATE KEY UPDATE downloads_used=download_account_usage.downloads_used"
	}
	_, err := tx.ExecContext(ctx, s.bind(query), s.id(site), s.id(pack), s.id(account))
	return err
}

func (s *Store) chargeDownloadAccount(ctx context.Context, tx *sql.Tx, site, pack, account uuid.UUID, limit int64) error {
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE download_account_usage SET downloads_used=downloads_used+1
		WHERE site_id=? AND package_id=? AND account_id=? AND downloads_used<?`),
		s.id(site), s.id(pack), s.id(account), limit)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrDownloadTransferQuota
	}
	return err
}

func (s *Store) eraseDownloadAccount(ctx context.Context, tx *sql.Tx, site, account any) error {
	// Erasure already holds the user row before touching grants or quotas.
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_grants SET revoked=TRUE,account_id=NULL
		WHERE site_id=? AND account_id=?`), site, account); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM download_account_usage WHERE site_id=? AND account_id=?`), site, account)
	return err
}

// AccountDownloadQuotaExport contains the subject's attributed usage. It
// carries no grant IDs, destinations, request credentials or record of visits.
type AccountDownloadQuotaExport struct {
	PackageID uuid.UUID `json:"package_id"`
	Limit     int64     `json:"limit"`
	Used      int64     `json:"used"`
}

func (s *Store) accountDownloadQuotas(ctx context.Context, tx *sql.Tx, site, account uuid.UUID) iter.Seq2[AccountDownloadQuotaExport, error] {
	return func(yield func(AccountDownloadQuotaExport, error) bool) {
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT u.package_id,p.account_download_limit,u.downloads_used
			FROM download_account_usage u JOIN download_packages p ON p.site_id=u.site_id AND p.package_id=u.package_id
			WHERE u.site_id=? AND u.account_id=? ORDER BY u.package_id`), s.id(site), s.id(account))
		if err != nil {
			yield(AccountDownloadQuotaExport{}, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var quota AccountDownloadQuotaExport
			err := rows.Scan(&quota.PackageID, &quota.Limit, &quota.Used)
			if !yield(quota, err) || err != nil {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(AccountDownloadQuotaExport{}, err)
		}
	}
}

// VerifyDownloadAccountQuotas checks restored scope and rejects orphaned
// attribution, bypassable bindings and balances outside their package limit.
func (s *Store) VerifyDownloadAccountQuotas(ctx context.Context) error {
	var invalid bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM download_packages WHERE account_download_limit<0)
		OR EXISTS (SELECT 1 FROM download_account_usage a
			LEFT JOIN download_packages p ON p.site_id=a.site_id AND p.package_id=a.package_id
			LEFT JOIN site_users u ON u.site_id=a.site_id AND u.user_id=a.account_id
			WHERE p.package_id IS NULL OR p.account_download_limit<=0 OR u.user_id IS NULL OR u.erased_at IS NOT NULL
				OR a.downloads_used<0 OR a.downloads_used>p.account_download_limit)
		OR EXISTS (SELECT 1 FROM download_grants g LEFT JOIN download_packages p
			ON p.site_id=g.site_id AND p.package_id=g.package_id LEFT JOIN download_account_usage a
			ON a.site_id=g.site_id AND a.package_id=g.package_id AND a.account_id=g.account_id
			WHERE p.package_id IS NULL OR (g.account_id IS NOT NULL AND a.account_id IS NULL)
				OR (p.account_download_limit>0 AND g.account_id IS NULL AND NOT g.revoked))`).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return errors.New("invalid retained account download quota or attribution")
	}
	return nil
}
