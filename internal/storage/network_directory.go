package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/origin"
)

// NetworkSite identifies an independently installed site in the primary directory.
type NetworkSite struct {
	SiteID         uuid.UUID `json:"site_id"`
	HostID         uuid.UUID `json:"host_id"`
	DisplayName    string    `json:"display_name"`
	PublicOrigin   string    `json:"public_origin"`
	DeskOrigin     string    `json:"desk_origin"`
	Version        int64     `json:"version"`
	ProvisionKey   string    `json:"provision_key,omitempty"`
	ProvisionState string    `json:"provision_state,omitempty"`
	CanCancel      bool      `json:"can_cancel"`
}

func (entry NetworkSite) normalized() (NetworkSite, error) {
	if entry.SiteID == uuid.Nil || entry.HostID == uuid.Nil {
		return NetworkSite{}, fmt.Errorf("%w: site and host IDs are required", ErrInvalid)
	}
	return entry.normalizedDetails()
}

func (entry NetworkSite) normalizedDetails() (NetworkSite, error) {
	entry.DisplayName = strings.TrimSpace(entry.DisplayName)
	if entry.DisplayName == "" || !validSiteProfileText(entry.DisplayName, 120) {
		return NetworkSite{}, fmt.Errorf("%w: display name must be plain text of up to 120 characters", ErrInvalid)
	}
	var err error
	entry.PublicOrigin, err = origin.Network(entry.PublicOrigin)
	if err != nil {
		return NetworkSite{}, fmt.Errorf("%w: public %s", ErrInvalid, err)
	}
	entry.DeskOrigin, err = origin.Network(entry.DeskOrigin)
	if err != nil {
		return NetworkSite{}, fmt.Errorf("%w: desk %s", ErrInvalid, err)
	}
	return entry, nil
}

// EnableNetworkDirectory explicitly binds or replaces the network operator
// from the primary installation's local command line.
func (s *Store) EnableNetworkDirectory(ctx context.Context, primarySite, operator uuid.UUID) error {
	if primarySite == uuid.Nil || operator == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.siteInstallRestore(ctx, tx); err != nil {
			return err
		}
		installed, err := s.readInstalledSite(ctx, tx, true)
		if err != nil {
			return err
		}
		if installed.SiteID != primarySite {
			return ErrNotFound
		}
		existing, err := s.networkOperator(ctx, tx, primarySite, true)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if _, lockErr := s.lockSiteUserGrant(ctx, tx, primarySite, operator); lockErr != nil {
			return lockErr
		}
		switch {
		case errors.Is(err, ErrNotFound):
			_, err = tx.ExecContext(ctx, s.bind("INSERT INTO network_directory (primary_site_id,operator_id) VALUES (?,?)"), s.id(primarySite), s.id(operator))
		case existing != operator:
			_, err = tx.ExecContext(ctx, s.bind("UPDATE network_directory SET operator_id=? WHERE primary_site_id=?"), s.id(operator), s.id(primarySite))
		}
		return err
	})
}

// DisableNetworkDirectory revokes the operator binding while retaining the directory.
func (s *Store) DisableNetworkDirectory(ctx context.Context, primarySite uuid.UUID) error {
	if primarySite == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.siteInstallRestore(ctx, tx); err != nil {
			return err
		}
		installed, err := s.readInstalledSite(ctx, tx, true)
		if err != nil {
			return err
		}
		if installed.SiteID != primarySite {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE network_directory SET operator_id=NULL WHERE primary_site_id=?"), s.id(primarySite))
		return err
	})
}

func (s *Store) networkOperator(ctx context.Context, q rowQueryer, primarySite uuid.UUID, lock bool) (uuid.UUID, error) {
	query := "SELECT operator_id FROM network_directory WHERE primary_site_id=?"
	if lock {
		query += " FOR UPDATE"
	}
	var operator uuid.NullUUID
	err := q.QueryRowContext(ctx, s.bind(query), s.id(primarySite)).Scan(&operator)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return operator.UUID, err
}

// NetworkDirectoryOperator reports whether this live session has the explicit
// primary network binding.
func (s *Store) NetworkDirectoryOperator(ctx context.Context, primarySite uuid.UUID, digest [32]byte) (bool, error) {
	if primarySite == uuid.Nil || digest == ([32]byte{}) {
		return false, ErrInvalid
	}
	if _, err := s.siteInstallRestore(ctx, s.db); err != nil {
		return false, err
	}
	return s.networkOperatorSession(ctx, s.db, primarySite, digest)
}

func (s *Store) networkOperatorSession(ctx context.Context, q rowQueryer, primarySite uuid.UUID, digest [32]byte) (bool, error) {
	const query = `SELECT EXISTS (SELECT 1 FROM network_directory d
		JOIN site_installation i ON i.singleton=1 AND i.site_id=d.primary_site_id
		JOIN site_users u ON u.site_id=d.primary_site_id AND u.user_id=d.operator_id AND u.username IS NOT NULL
		JOIN user_sessions sess ON sess.site_id=u.site_id AND sess.user_id=u.user_id AND sess.credential_version=u.credential_version
		WHERE d.primary_site_id=? AND sess.token_digest=? AND sess.expires_at>?)`
	var allowed bool
	err := q.QueryRowContext(ctx, s.bind(query), s.id(primarySite), digest[:], s.now().UTC()).Scan(&allowed)
	return allowed, err
}

func (s *Store) lockNetworkOperator(ctx context.Context, tx *sql.Tx, primarySite uuid.UUID, digest [32]byte) (InstalledSite, error) {
	installed, operator, err := s.lockEnabledNetworkDirectory(ctx, tx, primarySite)
	if err != nil {
		return InstalledSite{}, err
	}
	_, _, err = s.lockSessionGrant(ctx, tx, primarySite, operator, digest)
	if errors.Is(err, ErrNotFound) {
		return InstalledSite{}, ErrForbidden
	}
	return installed, err
}

func (s *Store) lockEnabledNetworkDirectory(ctx context.Context, tx *sql.Tx, primarySite uuid.UUID) (InstalledSite, uuid.UUID, error) {
	if _, err := s.siteInstallRestore(ctx, tx); err != nil {
		return InstalledSite{}, uuid.Nil, err
	}
	installed, err := s.readInstalledSite(ctx, tx, false)
	if errors.Is(err, ErrNotFound) || err == nil && installed.SiteID != primarySite {
		return InstalledSite{}, uuid.Nil, ErrForbidden
	}
	if err != nil {
		return InstalledSite{}, uuid.Nil, err
	}
	operator, err := s.networkOperator(ctx, tx, primarySite, true)
	if errors.Is(err, ErrNotFound) || err == nil && operator == uuid.Nil {
		return InstalledSite{}, uuid.Nil, ErrForbidden
	}
	return installed, operator, err
}

const networkSitesSelect = `SELECT e.site_id,e.host_id,e.display_name,e.version,p.origin,COALESCE(d.origin,p.origin),n.provision_key,n.completed,n.awaiting_routing,n.destination_fingerprint IS NULL FROM network_sites e
	LEFT JOIN network_site_origins p ON p.primary_site_id=e.primary_site_id AND p.site_id=e.site_id AND p.origin_role='public'
	LEFT JOIN network_site_origins d ON d.primary_site_id=e.primary_site_id AND d.site_id=e.site_id AND d.origin_role='desk'
	LEFT JOIN network_provisions n ON n.primary_site_id=e.primary_site_id AND n.site_id=e.site_id`

func scanNetworkSite(row interface{ Scan(...any) error }) (NetworkSite, error) {
	var out NetworkSite
	var public, desk, key sql.NullString
	var completed, awaiting sql.NullBool
	var unbound bool
	err := row.Scan(&out.SiteID, &out.HostID, &out.DisplayName, &out.Version, &public, &desk, &key, &completed, &awaiting, &unbound)
	if errors.Is(err, sql.ErrNoRows) {
		return NetworkSite{}, ErrNotFound
	}
	if err != nil {
		return NetworkSite{}, err
	}
	if !public.Valid || !desk.Valid {
		return NetworkSite{}, errors.New("stored network site has missing origins")
	}
	out.PublicOrigin, out.DeskOrigin = public.String, desk.String
	if key.Valid {
		if !completed.Valid || !awaiting.Valid || awaiting.Bool && !completed.Bool || !networkProvisionKey.MatchString(key.String) {
			return NetworkSite{}, errors.New("stored network provision is invalid")
		}
		out.ProvisionKey, out.ProvisionState = key.String, provisionPending
		out.CanCancel = !completed.Bool && unbound
		if awaiting.Bool {
			out.ProvisionState = provisionInstalled
		} else if completed.Bool {
			out.ProvisionState = provisionReady
		}
	}
	return out, nil
}

// NetworkSites reads a bounded page in immutable site UUID order.
// A zero after value starts at the first record.
func (s *Store) NetworkSites(ctx context.Context, primarySite uuid.UUID, digest [32]byte, after uuid.UUID, limit int) ([]NetworkSite, error) {
	if primarySite == uuid.Nil || digest == ([32]byte{}) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := s.siteInstallRestore(ctx, tx); err != nil {
		return nil, err
	}
	allowed, err := s.networkOperatorSession(ctx, tx, primarySite, digest)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrForbidden
	}
	rows, err := tx.QueryContext(ctx, s.bind(networkSitesSelect+` WHERE e.primary_site_id=? AND e.site_id>? ORDER BY e.site_id LIMIT ?`),
		s.id(primarySite), s.id(after), limit)
	if err != nil {
		return nil, err
	}
	result, err := readNetworkSites(rows)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}

func readNetworkSites(rows *sql.Rows) ([]NetworkSite, error) {
	defer rows.Close()
	result := make([]NetworkSite, 0)
	for rows.Next() {
		item, err := scanNetworkSite(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// NetworkDirectorySnapshot gives the primary's local operator one consistent
// view of all origin claims, including sites still waiting for provisioning.
// Route generation and coordinated upgrades select eligible sites from it.
func (s *Store) NetworkDirectorySnapshot(ctx context.Context, primarySite uuid.UUID) ([]NetworkSite, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := s.siteInstallRestore(ctx, tx); err != nil {
		return nil, err
	}
	const grant = `SELECT EXISTS (SELECT 1 FROM network_directory d
		JOIN site_installation i ON i.singleton=1 AND i.site_id=d.primary_site_id
		JOIN site_users u ON u.site_id=d.primary_site_id AND u.user_id=d.operator_id
		WHERE d.primary_site_id=? AND u.username IS NOT NULL)`
	var allowed bool
	if err := tx.QueryRowContext(ctx, s.bind(grant), s.id(primarySite)).Scan(&allowed); err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrForbidden
	}
	rows, err := tx.QueryContext(ctx, s.bind(networkSitesSelect+
		" WHERE e.primary_site_id=? ORDER BY e.site_id"), s.id(primarySite))
	if err != nil {
		return nil, err
	}
	sites, err := readNetworkSites(rows)
	if err != nil {
		return nil, err
	}
	return sites, tx.Commit()
}

// AddNetworkSite creates version 1. Replaying an identical creation returns
// the existing record, with its current version.
func (s *Store) AddNetworkSite(ctx context.Context, primarySite uuid.UUID, digest [32]byte, entry NetworkSite) (NetworkSite, error) {
	return s.saveNetworkSite(ctx, primarySite, digest, 0, entry)
}

// RemoveNetworkSite releases a secondary's directory claims only. Binding
// holds the same operator lock, so a pending installation cannot lose its plan.
func (s *Store) RemoveNetworkSite(ctx context.Context, primarySite uuid.UUID, digest [32]byte, siteID, hostID uuid.UUID, expected int64) error {
	if primarySite == uuid.Nil || digest == ([32]byte{}) || siteID == uuid.Nil || hostID == uuid.Nil || expected <= 0 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockNetworkOperator(ctx, tx, primarySite, digest); err != nil {
			return err
		}
		if siteID == primarySite {
			return ErrConflict
		}
		args := []any{s.id(primarySite), s.id(siteID)}
		entry, err := scanNetworkSite(tx.QueryRowContext(ctx, s.bind(networkSitesSelect+" WHERE e.primary_site_id=? AND e.site_id=?"), args...))
		if err != nil {
			return err
		}
		if entry.Version != expected || entry.HostID != hostID {
			return ErrConflict
		}
		if entry.ProvisionKey != "" {
			result, err := tx.ExecContext(ctx, s.bind("DELETE FROM network_provisions WHERE primary_site_id=? AND site_id=? AND (completed=TRUE OR destination_fingerprint IS NULL)"), args...)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrConflict
			}
		}
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM network_site_origins WHERE primary_site_id=? AND site_id=?"), args...); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("DELETE FROM network_sites WHERE primary_site_id=? AND site_id=?"), args...)
		return err
	})
}

// UpdateNetworkSite updates a matching version without changing either ID.
func (s *Store) UpdateNetworkSite(ctx context.Context, primarySite uuid.UUID, digest [32]byte, expected int64, entry NetworkSite) (NetworkSite, error) {
	if expected <= 0 || expected == math.MaxInt64 {
		return NetworkSite{}, ErrInvalid
	}
	return s.saveNetworkSite(ctx, primarySite, digest, expected, entry)
}

func (s *Store) saveNetworkSite(ctx context.Context, primarySite uuid.UUID, digest [32]byte, expected int64, input NetworkSite) (NetworkSite, error) {
	if primarySite == uuid.Nil || digest == ([32]byte{}) {
		return NetworkSite{}, ErrInvalid
	}
	entry, err := input.normalized()
	if err != nil {
		return NetworkSite{}, err
	}
	entry.ProvisionKey, entry.ProvisionState, entry.CanCancel = "", "", false
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		installed, err := s.lockNetworkOperator(ctx, tx, primarySite, digest)
		if err != nil {
			return err
		}
		if (entry.SiteID == installed.SiteID) != (entry.HostID == installed.HostID) {
			if expected != 0 {
				return ErrConflict
			}
			return ErrInvalid
		}
		args := []any{s.id(primarySite), s.id(entry.SiteID)}
		current, err := scanNetworkSite(tx.QueryRowContext(ctx, s.bind(networkSitesSelect+" WHERE e.primary_site_id=? AND e.site_id=?"), args...))
		switch {
		case expected == 0 && errors.Is(err, ErrNotFound):
			entry.Version = 1
			return s.insertNetworkSite(ctx, tx, primarySite, entry)
		case err != nil:
			return err
		default:
			if current.ProvisionState == provisionPending || expected == 0 && current.ProvisionKey != "" {
				return ErrConflict
			}
			entry.Version = current.Version
			entry.ProvisionKey, entry.ProvisionState = current.ProvisionKey, current.ProvisionState
			if (expected == 0 || expected == current.Version) && entry == current {
				return nil
			}
			if expected != current.Version || entry.HostID != current.HostID {
				return ErrConflict
			}
			entry.Version++
			_, err = tx.ExecContext(ctx, s.bind("UPDATE network_sites SET display_name=?,version=? WHERE primary_site_id=? AND site_id=?"),
				entry.DisplayName, entry.Version, args[0], args[1])
			if err == nil && entry.PublicOrigin == current.PublicOrigin && entry.DeskOrigin == current.DeskOrigin {
				return nil
			}
		}
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("DELETE FROM network_site_origins WHERE primary_site_id=? AND site_id=?"), args...); err != nil {
			return err
		}
		return s.insertNetworkOrigins(ctx, tx, primarySite, entry)
	})
	if err != nil {
		return NetworkSite{}, err
	}
	return entry, nil
}

func (s *Store) insertNetworkSite(ctx context.Context, tx *sql.Tx, primarySite uuid.UUID, entry NetworkSite) error {
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO network_sites
		(primary_site_id,site_id,host_id,display_name,version) VALUES (?,?,?,?,1)`),
		s.id(primarySite), s.id(entry.SiteID), s.id(entry.HostID), entry.DisplayName)
	if uniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return s.insertNetworkOrigins(ctx, tx, primarySite, entry)
}

func (s *Store) insertNetworkOrigins(ctx context.Context, tx *sql.Tx, primarySite uuid.UUID, entry NetworkSite) error {
	// Browsers share host cookies across ports. Check when a pair of origins
	// is assigned so backups containing earlier directory records still open.
	public, _ := url.Parse(entry.PublicOrigin)
	desk, _ := url.Parse(entry.DeskOrigin)
	if entry.PublicOrigin != entry.DeskOrigin && public.Hostname() == desk.Hostname() {
		return fmt.Errorf("%w: public and desk must share an origin or use distinct hostnames", ErrInvalid)
	}
	// Read both roles, including the implicit Desk role of a shared origin.
	// The directory lock serializes this check with registration and reservation.
	rows, err := tx.QueryContext(ctx, s.bind(networkSitesSelect+" WHERE e.primary_site_id=? AND e.site_id<>?"), s.id(primarySite), s.id(entry.SiteID))
	if err != nil {
		return err
	}
	others, err := readNetworkSites(rows)
	if err != nil {
		return err
	}
	for _, other := range others {
		for role, raw := range map[string]string{"public": other.PublicOrigin, "desk": other.DeskOrigin} {
			prior, err := url.Parse(raw)
			if err != nil {
				return err
			}
			if prior.Hostname() == public.Hostname() && origin.NetworkHostConflict(role, "public") ||
				prior.Hostname() == desk.Hostname() && origin.NetworkHostConflict(role, "desk") {
				return ErrConflict
			}
		}
	}
	// One public claim represents both roles when their origins are identical.
	// The origin primary key continues to reserve it across installations.
	query := `INSERT INTO network_site_origins (origin,primary_site_id,site_id,origin_role) VALUES (?,?,?,'public')`
	args := []any{entry.PublicOrigin, s.id(primarySite), s.id(entry.SiteID)}
	if entry.PublicOrigin != entry.DeskOrigin {
		query += ",(?,?,?,'desk')"
		args = append(args, entry.DeskOrigin, s.id(primarySite), s.id(entry.SiteID))
	}
	_, err = tx.ExecContext(ctx, s.bind(query), args...)
	if uniqueViolation(err) {
		return ErrConflict
	}
	return err
}
