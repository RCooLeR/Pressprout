package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

var (
	ErrDownloadVersionPublic = errors.New("withdraw or switch the public download before removing this version")
	ErrDownloadRestricted    = errors.New("public downloads require a package without a password, terms or quotas")
)

// The package selects one immutable version. Binding or uploading another file
// never changes what visitors receive. Recheck the policy even for restored data.
func (s *Store) publicDownloadSource() string {
	return ` FROM download_packages p
	JOIN download_package_files b ON NOT b.archived AND b.site_id=p.site_id AND b.package_id=p.package_id
	JOIN private_file_versions v ON v.site_id=b.site_id AND v.version_id=b.version_id` + downloadPasswordJoin + `
	WHERE p.site_id=? AND p.package_id=? AND NOT p.revoked AND (p.expires_at IS NULL OR p.expires_at>` + s.databaseClock() + `)
	AND p.grant_quota=0 AND p.download_limit=0 AND p.account_download_limit=0
	AND NOT p.terms_required AND pw.verifier IS NULL` + downloadPublicationEligible
}

// SetPublicDownload publishes one bound version at the package's stable URL.
// A nil UUID withdraws the URL without affecting private grants.
func (s *Store) SetPublicDownload(ctx context.Context, site, pack, version uuid.UUID, expected int64) error {
	if site == uuid.Nil || pack == uuid.Nil || expected < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		p, revision, _, err := s.lockDownloadRevision(ctx, tx, site, pack)
		if err != nil {
			return err
		}
		if revision != expected {
			return ErrConflict
		}
		if version != uuid.Nil {
			now, err := s.outboxNow(ctx, tx)
			if err != nil {
				return err
			}
			if p.revoked || (p.expires.Valid && !p.expires.Time.After(now)) {
				return ErrDownloadPackageClosed
			}
			var restricted bool
			err = tx.QueryRowContext(ctx, s.bind(`SELECT p.terms_required OR pw.verifier IS NOT NULL
				FROM download_packages p`+downloadPasswordJoin+` WHERE p.site_id=? AND p.package_id=?`),
				s.id(site), s.id(pack)).Scan(&restricted)
			if err != nil {
				return err
			}
			if restricted || p.quota != 0 || p.downloadLimit != 0 || p.accountDownloadLimit != 0 {
				return ErrDownloadRestricted
			}
			err = tx.QueryRowContext(ctx, s.bind(`SELECT 1`+s.publicDownloadSource()+` AND b.version_id=?`),
				s.id(site), s.id(pack), s.id(version)).Scan(new(int))
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		if p.publicVersion.UUID == version {
			return nil
		}
		if revision == math.MaxInt64 {
			return ErrInvalid
		}
		return s.writePublicDownload(ctx, tx, site, pack, version)
	})
}

// A new password or terms requirement withdraws the link in the same
// transaction. Clearing the restriction later must not publish the file.
func (s *Store) withdrawPublicDownload(ctx context.Context, tx *sql.Tx, site, pack uuid.UUID) error {
	return s.writePublicDownload(ctx, tx, site, pack, uuid.Nil)
}

func (s *Store) writePublicDownload(ctx context.Context, tx *sql.Tx, site, pack, version uuid.UUID) error {
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_packages SET public_version_id=?,revision=revision+1
		WHERE site_id=? AND package_id=?`), s.nullableID(version), s.id(site), s.id(pack)); err != nil {
		return err
	}
	_, err := s.insertDownloadAudit(ctx, tx, site, pack, uuid.Nil, "package_changed", false)
	return err
}

type servingHostContextKey struct{}

// WithServingHost binds the serving public host/garden ID to ctx so download
// authorization queries enforce closed-garden and separate-host isolation.
func WithServingHost(ctx context.Context, hostID uuid.UUID) context.Context {
	if hostID == uuid.Nil {
		return ctx
	}
	return context.WithValue(ctx, servingHostContextKey{}, hostID)
}

func servingHostFromContext(ctx context.Context) uuid.UUID {
	if ctx == nil {
		return uuid.Nil
	}
	id, _ := ctx.Value(servingHostContextKey{}).(uuid.UUID)
	return id
}

// downloadGardenEligibleSQL enforces that a download package's garden (and its
// parent garden, if nested) is open, and when a serving host is bound in ctx,
// isolates separate-host gardens to their own origin (matching publicMediaHostSQL).
func (s *Store) downloadGardenEligibleSQL(ctx context.Context) (string, []any) {
	hostID := servingHostFromContext(ctx)
	if hostID == uuid.Nil {
		return ` AND NOT EXISTS (
			SELECT 1 FROM gardens g
			LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
			WHERE g.site_id=p.site_id AND g.garden_id=p.garden_id
				AND (g.state='closed' OR (gp.garden_id IS NOT NULL AND gp.state='closed'))
		)`, nil
	}
	return ` AND (
		(p.garden_id=? AND NOT EXISTS (
			SELECT 1 FROM gardens g
			LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
			WHERE g.site_id=p.site_id AND g.garden_id=p.garden_id
				AND (g.state='closed' OR (gp.garden_id IS NOT NULL AND gp.state='closed'))
		))
		OR (
			EXISTS (SELECT 1 FROM gardens mh WHERE mh.site_id=p.site_id AND mh.garden_id=? AND mh.main_slot=1)
			AND EXISTS (
				SELECT 1 FROM gardens g
				LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
				WHERE g.site_id=p.site_id AND g.garden_id=p.garden_id
					AND g.state='open' AND (gp.garden_id IS NULL OR gp.state='open')
			)
		)
		OR NOT EXISTS (SELECT 1 FROM gardens g WHERE g.site_id=p.site_id AND g.garden_id=p.garden_id)
	)`, []any{s.id(hostID), s.id(hostID)}
}

// AuthorizePublicDownload records a request against the version actually
// selected. A subsequent switch leaves the version's transfer history intact.
func (s *Store) AuthorizePublicDownload(ctx context.Context, site, pack uuid.UUID, method string, ranged bool) (DownloadAsset, error) {
	if site == uuid.Nil || pack == uuid.Nil || (method != http.MethodGet && method != http.MethodHead) {
		return DownloadAsset{}, ErrInvalid
	}
	gardenSQL, gardenArgs := s.downloadGardenEligibleSQL(ctx)
	var asset DownloadAsset
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		qArgs := append([]any{s.id(site), s.id(pack)}, gardenArgs...)
		err := tx.QueryRowContext(ctx, s.bind(`SELECT v.version_id,v.file_id,v.checksum,v.byte_length,v.detected_type,v.display_name`+
			s.publicDownloadSource()+gardenSQL+` AND b.version_id=p.public_version_id`), qArgs...).
			Scan(&asset.ID, &asset.FileID, &asset.Checksum, &asset.Size, &asset.ContentType, &asset.Name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		asset.AuditID, err = s.insertDownloadVersionAudit(ctx, tx, site, pack, uuid.Nil, asset.ID, strings.ToLower(method), ranged)
		return err
	})
	if err != nil {
		return DownloadAsset{}, err
	}
	return asset, nil
}

// CheckPublicDownload rechecks the version after potentially slow mirror recovery.
func (s *Store) CheckPublicDownload(ctx context.Context, site, pack, version uuid.UUID) error {
	gardenSQL, gardenArgs := s.downloadGardenEligibleSQL(ctx)
	qArgs := append([]any{s.id(site), s.id(pack)}, gardenArgs...)
	qArgs = append(qArgs, s.id(version))
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT 1`+s.publicDownloadSource()+gardenSQL+` AND b.version_id=p.public_version_id AND b.version_id=?`),
		qArgs...).Scan(new(int))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
