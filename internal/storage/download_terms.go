package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const MaxDownloadTermsBytes = 16 << 10

// ErrDownloadTermsRequired indicates that an eligible grant has no receipt
// for the package's current required terms.
var ErrDownloadTermsRequired = errors.New("download terms must be accepted before downloading")

type DownloadPackageTerms struct {
	Version     int64  `json:"version"`
	Text        string `json:"text"`
	Acceptances int64  `json:"acceptances"`
}

// DownloadGrantTerms is what a grant's holder reads before downloading: the
// package's current terms and the changelog notes of the grant's file version.
type DownloadGrantTerms struct {
	Version   int64     `json:"version"`
	Text      string    `json:"text"`
	Accepted  bool      `json:"accepted"`
	Notes     string    `json:"notes"`
	ExpiresAt time.Time `json:"-"`
}

func normalizeDownloadTerms(text string) (string, error) {
	if len(text) > MaxDownloadTermsBytes || !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
	}) {
		return "", ErrInvalid
	}
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	return text, nil
}

// DownloadPackageTerms reads the current version (-1), the original ungated
// state (0), or a specific immutable version and its receipt count.
func (s *Store) DownloadPackageTerms(ctx context.Context, site, packageID uuid.UUID, version int64) (DownloadPackageTerms, error) {
	if site == uuid.Nil || packageID == uuid.Nil || version < -1 {
		return DownloadPackageTerms{}, ErrInvalid
	}
	return s.readDownloadPackageTerms(ctx, s.db, site, packageID, version)
}

func (s *Store) readDownloadPackageTerms(ctx context.Context, db rowQueryer, site, packageID uuid.UUID, version int64) (DownloadPackageTerms, error) {
	var result DownloadPackageTerms
	var text sql.NullString
	versionExpression := "p.terms_version"
	var args []any
	if version >= 0 {
		versionExpression = "?"
		args = append(args, version)
	}
	args = append(args, s.id(site), s.id(packageID))
	err := db.QueryRowContext(ctx, s.bind(`SELECT p.terms_version,h.terms_text,
		(SELECT COUNT(*) FROM download_terms_acceptances a WHERE a.site_id=h.site_id AND a.package_id=h.package_id AND a.version=h.version)
		FROM download_packages p LEFT JOIN download_package_terms h
		ON h.site_id=p.site_id AND h.package_id=p.package_id AND h.version=`+versionExpression+`
		WHERE p.site_id=? AND p.package_id=?`), args...).Scan(&result.Version, &text, &result.Acceptances)
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadPackageTerms{}, ErrNotFound
	}
	if err != nil {
		return DownloadPackageTerms{}, err
	}
	if version >= 0 {
		result.Version = version
	}
	if result.Version > 0 && !text.Valid {
		return DownloadPackageTerms{}, ErrNotFound
	}
	result.Text = text.String
	return result, nil
}

// SetDownloadPackageTerms makes a new immutable version when the terms change.
// An authorized stale edit receives the current version for review.
func (s *Store) SetDownloadPackageTerms(ctx context.Context, site, packageID, actor uuid.UUID, expected int64, text string) (DownloadPackageTerms, error) {
	text, err := normalizeDownloadTerms(text)
	if err != nil || site == uuid.Nil || packageID == uuid.Nil || actor == uuid.Nil || expected < 0 {
		return DownloadPackageTerms{}, ErrInvalid
	}
	var current DownloadPackageTerms
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
		if errors.Is(err, ErrNotFound) || (err == nil && !grant.Access().AnyPlace(CapDownloads)) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		policy, err := s.lockDownloadPolicy(ctx, tx, site, packageID)
		if err != nil {
			return err
		}
		if !grant.Access().Place(CapDownloads, PlaceIn(policy.gardenID)) {
			return ErrForbidden
		}
		current, err = s.readDownloadPackageTerms(ctx, tx, site, packageID, policy.termsVersion)
		if err != nil {
			return err
		}
		if current.Version != expected {
			return ErrConflict
		}
		if current.Text == text {
			return nil
		}
		if current.Version == math.MaxInt64 {
			return ErrInvalid
		}
		if text != "" && policy.publicVersion.Valid {
			if err := s.withdrawPublicDownload(ctx, tx, site, packageID); err != nil {
				return err
			}
		}
		current = DownloadPackageTerms{Version: current.Version + 1, Text: text}
		return s.insertDownloadPackageTerms(ctx, tx, site, packageID, current.Version, text)
	})
	if err != nil && !errors.Is(err, ErrConflict) {
		return DownloadPackageTerms{}, err
	}
	return current, err
}

func (s *Store) insertDownloadPackageTerms(ctx context.Context, tx *sql.Tx, site, packageID uuid.UUID, version int64, text string) error {
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO download_package_terms(site_id,package_id,version,terms_text)
		VALUES (?,?,?,?)`), s.id(site), s.id(packageID), version, text)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind("UPDATE download_packages SET terms_version=?,terms_required=? WHERE site_id=? AND package_id=?"),
		version, text != "", s.id(site), s.id(packageID))
	return err
}

func (s *Store) DownloadGrantTerms(ctx context.Context, site, grantID uuid.UUID, tokenDigest string) (DownloadGrantTerms, error) {
	return s.DownloadGrantTermsWithPassword(ctx, site, grantID, tokenDigest, DownloadPasswordProof{})
}

func (s *Store) DownloadGrantTermsWithPassword(ctx context.Context, site, grantID uuid.UUID, tokenDigest string,
	proof DownloadPasswordProof) (DownloadGrantTerms, error) {
	return s.downloadGrantTerms(ctx, site, grantID, tokenDigest, nil, proof)
}

func (s *Store) AcceptDownloadTerms(ctx context.Context, site, grantID uuid.UUID, tokenDigest string, version int64) (DownloadGrantTerms, error) {
	return s.AcceptDownloadTermsWithPassword(ctx, site, grantID, tokenDigest, version, DownloadPasswordProof{})
}

func (s *Store) AcceptDownloadTermsWithPassword(ctx context.Context, site, grantID uuid.UUID, tokenDigest string, version int64,
	proof DownloadPasswordProof) (DownloadGrantTerms, error) {
	if version < 0 {
		return DownloadGrantTerms{}, ErrInvalid
	}
	return s.downloadGrantTerms(ctx, site, grantID, tokenDigest, &version, proof)
}

func (s *Store) downloadGrantTerms(ctx context.Context, site, grantID uuid.UUID, tokenDigest string, accept *int64,
	proof DownloadPasswordProof) (DownloadGrantTerms, error) {
	if site == uuid.Nil || grantID == uuid.Nil || !downloadDigest(tokenDigest) {
		return DownloadGrantTerms{}, ErrInvalid
	}
	var result DownloadGrantTerms
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if accept != nil {
			// The grant is locked first, as on grant revocation. The package
			// lock orders acceptance with updates to the current terms.
			var packageID uuid.UUID
			err := tx.QueryRowContext(ctx, s.bind(`SELECT package_id FROM download_grants
				WHERE site_id=? AND grant_id=? AND token_digest=? AND NOT revoked FOR UPDATE`),
				s.id(site), s.id(grantID), tokenDigest).Scan(&packageID)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if _, err := s.lockDownloadPolicy(ctx, tx, site, packageID); err != nil {
				return err
			}
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var packageID uuid.UUID
		var text sql.NullString
		var policy downloadPasswordState
		gardenSQL, gardenArgs := s.downloadGardenEligibleSQL(ctx)
		qArgs := append([]any{s.id(site), s.id(grantID), tokenDigest, now, now}, gardenArgs...)
		err = tx.QueryRowContext(ctx, s.bind(`SELECT g.package_id,g.expires_at,p.terms_version,h.terms_text,`+downloadTermsAccepted+`,`+
			downloadPasswordColumns+`,f.notes`+downloadGrantJoin+downloadPasswordJoin+
			` JOIN download_package_files f ON f.site_id=g.site_id AND f.package_id=g.package_id AND f.version_id=g.version_id`+
			` LEFT JOIN download_package_terms h ON h.site_id=p.site_id AND h.package_id=p.package_id AND h.version=p.terms_version`+
			downloadGrantEligible+gardenSQL), qArgs...).
			Scan(&packageID, &result.ExpiresAt, &result.Version, &text, &result.Accepted, &policy.version, &policy.enabled, &policy.key, &result.Notes)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && result.Version > 0 && !text.Valid) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := s.validateDownloadPasswordProof(ctx, tx, site, packageID, grantID, proof, policy, now); err != nil {
			return err
		}
		result.Text = text.String
		result.ExpiresAt = result.ExpiresAt.UTC()
		if accept == nil {
			return nil
		}
		if *accept != result.Version {
			return ErrConflict
		}
		if result.Accepted {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO download_terms_acceptances(site_id,package_id,grant_id,version,accepted_at)
			VALUES (?,?,?,?,?)`), s.id(site), s.id(packageID), s.id(grantID), result.Version, now)
		if err == nil {
			result.Accepted = true
		}
		return err
	})
	if err != nil && !errors.Is(err, ErrConflict) {
		return DownloadGrantTerms{}, err
	}
	return result, err
}

const downloadTermsAccepted = `(NOT p.terms_required OR EXISTS (SELECT 1 FROM download_terms_acceptances a
	WHERE a.site_id=g.site_id AND a.package_id=g.package_id AND a.grant_id=g.grant_id AND a.version=p.terms_version))`

// VerifyDownloadTerms checks live pointers, history and receipt scope after
// restoring a native dump, including data loaded with foreign keys disabled.
func (s *Store) VerifyDownloadTerms(ctx context.Context) error {
	var invalid bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM download_packages p LEFT JOIN (
			SELECT site_id,package_id,MAX(version) AS latest,COUNT(*) AS versions
			FROM download_package_terms GROUP BY site_id,package_id
		) h ON h.site_id=p.site_id AND h.package_id=p.package_id
		LEFT JOIN download_package_terms t ON t.site_id=p.site_id AND t.package_id=p.package_id AND t.version=p.terms_version
		WHERE p.terms_version<>COALESCE(h.latest,0) OR p.terms_version<>COALESCE(h.versions,0)
		OR p.terms_required<>(COALESCE(OCTET_LENGTH(t.terms_text),0)>0)
	) OR EXISTS (
		SELECT 1 FROM download_terms_acceptances a
		LEFT JOIN download_grants g ON g.site_id=a.site_id AND g.package_id=a.package_id AND g.grant_id=a.grant_id
		LEFT JOIN download_package_terms h ON h.site_id=a.site_id AND h.package_id=a.package_id AND h.version=a.version
		LEFT JOIN download_packages p ON p.site_id=a.site_id AND p.package_id=a.package_id
		WHERE g.grant_id IS NULL OR h.version IS NULL OR p.package_id IS NULL OR a.version<=0
		OR OCTET_LENGTH(h.terms_text)=0 OR a.accepted_at>=g.expires_at
		OR (p.expires_at IS NOT NULL AND a.accepted_at>=p.expires_at)
	)`).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return errors.New("invalid download terms pointers or receipts")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT h.version,h.terms_text,p.package_id FROM download_package_terms h
		LEFT JOIN download_packages p ON p.site_id=h.site_id AND p.package_id=h.package_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var version int64
		var text string
		var owner uuid.NullUUID
		if err := rows.Scan(&version, &text, &owner); err != nil {
			return err
		}
		normalized, err := normalizeDownloadTerms(text)
		if err != nil || version <= 0 || text != normalized || !owner.Valid {
			return errors.New("invalid download terms history")
		}
	}
	return rows.Err()
}
