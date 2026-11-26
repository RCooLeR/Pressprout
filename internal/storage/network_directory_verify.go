package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

// VerifyNetworkDirectory checks the retained directory and origin claims during
// backup and offline restore. Revoked and erased operators have no access.
func (s *Store) VerifyNetworkDirectory(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	installed, err := s.readInstalledSite(ctx, tx, false)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	const invalidReferences = `SELECT EXISTS (
		SELECT 1 FROM network_directory n
		LEFT JOIN site_installation i ON i.singleton=1 AND i.site_id=n.primary_site_id
		LEFT JOIN site_users u ON u.site_id=n.primary_site_id AND u.user_id=n.operator_id
		WHERE i.singleton IS NULL OR (n.operator_id IS NOT NULL AND u.user_id IS NULL)
		UNION ALL
		SELECT 1 FROM network_sites e LEFT JOIN network_directory n ON n.primary_site_id=e.primary_site_id
		WHERE n.primary_site_id IS NULL
		UNION ALL
		SELECT 1 FROM network_site_origins o LEFT JOIN network_sites e ON e.primary_site_id=o.primary_site_id AND e.site_id=o.site_id
		WHERE e.site_id IS NULL OR NOT ((o.origin_role='public' AND OCTET_LENGTH(o.origin_role)=6)
			OR (o.origin_role='desk' AND OCTET_LENGTH(o.origin_role)=4))
		UNION ALL
		SELECT 1 FROM network_provisions p LEFT JOIN network_sites e ON e.primary_site_id=p.primary_site_id AND e.site_id=p.site_id
		WHERE e.site_id IS NULL
	)`
	var invalid bool
	if err := tx.QueryRowContext(ctx, invalidReferences).Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return errors.New("stored network directory has invalid references")
	}
	rows, err := tx.QueryContext(ctx, networkSitesSelect)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		entry, err := scanNetworkSite(rows)
		if err != nil {
			return err
		}
		canonical, err := entry.normalized()
		if err != nil || entry != canonical || entry.Version <= 0 || installed.SiteID == uuid.Nil ||
			(entry.SiteID == installed.SiteID) != (entry.HostID == installed.HostID) {
			return errors.New("stored network site is invalid")
		}
		if entry.ProvisionState != "" && (entry.SiteID == installed.SiteID || entry.SiteID == entry.HostID ||
			(entry.ProvisionState == provisionPending) != (entry.Version == 1)) {
			return errors.New("stored network provision is invalid")
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	provisions, err := tx.QueryContext(ctx, "SELECT destination_fingerprint,completed FROM network_provisions")
	if err != nil {
		return err
	}
	defer provisions.Close()
	for provisions.Next() {
		var fingerprint []byte
		var completed bool
		if err := provisions.Scan(&fingerprint, &completed); err != nil {
			return err
		}
		if !validProvisionFingerprint(fingerprint, completed) {
			return errors.New("stored network provision has an invalid destination fingerprint")
		}
	}
	if err := provisions.Err(); err != nil {
		return err
	}
	return tx.Commit()
}
