package storage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// ErrDownloadQuota indicates a package cannot issue another grant.
var ErrDownloadQuota = errors.New("download grant quota exhausted")

// ErrDownloadTransferQuota indicates that a grant has no further transfer credits.
var ErrDownloadTransferQuota = errors.New("download transfer quota exhausted")

// MaxDownloadPackageFiles bounds an operator's file selection for a package or ZIP.
const MaxDownloadPackageFiles = 50

// PrivateFileVersion describes a completed immutable blob in the private store.
type PrivateFileVersion struct {
	ID          uuid.UUID `json:"version_id"`
	FileID      uuid.UUID `json:"file_id"`
	Checksum    string    `json:"sha256"`
	Size        int64     `json:"bytes"`
	ContentType string    `json:"detected_type"`
	Name        string    `json:"name"`
	GardenID    uuid.UUID `json:"garden_id,omitzero"`
	AllGardens  bool      `json:"all_gardens,omitempty"`
	UploadedBy  uuid.UUID `json:"uploaded_by,omitzero"`
}

// DownloadPackageInput configures an entitlement for one or more file versions.
// ContentID restricts entitlement to the currently published public generation.
type DownloadPackageInput struct {
	SiteID, ContentID    uuid.UUID
	// GardenID is where the package belongs. Without it, the garden follows from
	// the page or the files.
	GardenID             uuid.UUID
	Versions             []uuid.UUID
	Label                string
	Terms                string
	ExpiresAt            time.Time
	Quota                int64
	DownloadLimit        int64
	AccountDownloadLimit int64
}

// DownloadGrant is a scoped, time-limited entitlement for one version.
type DownloadGrant struct {
	ID            uuid.UUID `json:"grant_id"`
	PackageID     uuid.UUID `json:"package_id"`
	VersionID     uuid.UUID `json:"version_id"`
	ExpiresAt     time.Time `json:"expires_at"`
	DownloadLimit int64     `json:"download_limit,omitempty"`
	AccountID     uuid.UUID `json:"account_id,omitzero"`
}

// DownloadAsset is the authorized file and the audit entry for the request.
type DownloadAsset struct {
	PrivateFileVersion
	AuditID           uuid.UUID
	Limited           bool
	PasswordProtected bool
}

type downloadPolicy struct {
	gardenID uuid.UUID
	publicVersion         uuid.NullUUID
	contentID             uuid.UUID
	publicationGeneration int64
	generation            int64
	expires               sql.NullTime
	quota, issued         int64
	downloadLimit         int64
	accountDownloadLimit  int64
	termsVersion          int64
	revoked               bool
}

func fileText(text string, limit int) bool {
	return text != "" && len(text) <= limit && utf8.ValidString(text) && strings.IndexFunc(text, unicode.IsControl) < 0
}

func downloadDigest(digest string) bool {
	raw, err := hex.DecodeString(digest)
	return err == nil && len(raw) == 32 && strings.ToLower(digest) == digest
}

// RegisterPrivateFileVersion creates metadata only after the blob is complete.
func (s *Store) RegisterPrivateFileVersion(ctx context.Context, siteID uuid.UUID, file PrivateFileVersion) (PrivateFileVersion, error) {
	return s.RegisterMirroredFileVersion(ctx, siteID, file, nil)
}

// RegisterMirroredFileVersion holds the checksum's release row through verification
// and registration. Pruning takes the same lock before its final reference check.
func (s *Store) RegisterMirroredFileVersion(ctx context.Context, siteID uuid.UUID, file PrivateFileVersion, verify func() error) (PrivateFileVersion, error) {
	if !validPrivateFileVersion(siteID, file) {
		return PrivateFileVersion{}, ErrInvalid
	}
	var err error
	if file.FileID == uuid.Nil {
		if file.FileID, err = s.newID(); err != nil {
			return PrivateFileVersion{}, err
		}
	}
	if file.ID, err = s.newID(); err != nil {
		return PrivateFileVersion{}, err
	}
	var gardenID uuid.UUID
	if verify == nil {
		gardenID, err = s.insertPrivateFileVersion(ctx, siteID, file)
	} else {
		err = s.runWrite(ctx, func(tx *sql.Tx) error {
			query := "INSERT INTO private_blob_releases(checksum,released_at) VALUES (?,?)"
			if s.engine == PostgreSQL {
				query += " ON CONFLICT (checksum) DO UPDATE SET released_at=private_blob_releases.released_at"
			} else {
				query += " ON DUPLICATE KEY UPDATE released_at=released_at"
			}
			if _, err := tx.ExecContext(ctx, s.bind(query), file.Checksum, s.now().UTC()); err != nil {
				return err
			}
			if err := verify(); err != nil {
				return err
			}
			var err error
			gardenID, err = s.insertFileVersion(ctx, tx, siteID, file)
			return err
		})
	}
	if err != nil {
		return PrivateFileVersion{}, err
	}
	file.GardenID = gardenID
	return file, nil
}

func validPrivateFileVersion(siteID uuid.UUID, file PrivateFileVersion) bool {
	return siteID != uuid.Nil && file.ID == uuid.Nil && file.Size > 0 && downloadDigest(file.Checksum) &&
		fileText(file.Name, 255) && !strings.ContainsAny(file.Name, "/\\") && fileText(file.ContentType, 128)
}

func (s *Store) insertPrivateFileVersion(ctx context.Context, siteID uuid.UUID, file PrivateFileVersion) (uuid.UUID, error) {
	var gardenID uuid.UUID
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		gardenID, err = s.insertFileVersion(ctx, tx, siteID, file)
		return err
	})
	return gardenID, err
}

func (s *Store) insertFileVersion(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, file PrivateFileVersion) (uuid.UUID, error) {
	gardenID, err := s.resolveMediaGardenTx(ctx, tx, siteID, file.GardenID)
	if err != nil {
		return uuid.Nil, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO private_file_versions
		(site_id,version_id,file_id,checksum,byte_length,detected_type,display_name,created_at,garden_id,all_gardens,uploaded_by) VALUES (?,?,?,?,?,?,?,?,?,?,?)`),
		s.id(siteID), s.id(file.ID), s.id(file.FileID), file.Checksum, file.Size, file.ContentType, file.Name, s.now().UTC(), s.id(gardenID), file.AllGardens, s.nullableID(file.UploadedBy))
	if err != nil {
		return uuid.Nil, err
	}
	return gardenID, nil
}

// CreateDownloadPackage records an entitlement with immutable version bindings.
func (s *Store) CreateDownloadPackage(ctx context.Context, in DownloadPackageInput) (uuid.UUID, error) {
	if in.SiteID == uuid.Nil || !fileText(in.Label, 255) || len(in.Versions) < 1 || len(in.Versions) > s.Limits().MaxDownloadPackageFiles ||
		in.Quota < 0 || in.DownloadLimit < 0 || in.AccountDownloadLimit < 0 {
		return uuid.Nil, ErrInvalid
	}
	terms, err := normalizeDownloadTerms(in.Terms)
	if err != nil {
		return uuid.Nil, err
	}
	seen := make(map[uuid.UUID]bool, len(in.Versions))
	for _, id := range in.Versions {
		if id == uuid.Nil || seen[id] {
			return uuid.Nil, ErrInvalid
		}
		seen[id] = true
	}
	id, err := s.newID()
	if err != nil {
		return uuid.Nil, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireBuiltinModule(ctx, tx, builtinmodules.Downloads); err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var expires any
		if !in.ExpiresAt.IsZero() {
			deadline := in.ExpiresAt.UTC().Truncate(time.Microsecond)
			if !deadline.After(now) || deadline.Year() > 9999 {
				return ErrInvalid
			}
			expires = deadline
		}
		var generation any
		if in.ContentID != uuid.Nil {
			current, err := s.currentDownloadPublication(ctx, tx, in.SiteID, in.ContentID)
			if err != nil {
				return err
			}
			generation = current
		}
		garden, err := s.chooseDownloadGarden(ctx, tx, in)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO download_packages
			(site_id,package_id,garden_id,label,content_id,publication_generation,expires_at,generation,grant_quota,grants_issued,revoked,download_limit,account_download_limit)
			VALUES (?,?,?,?,?,?,?,1,?,0,false,?,?)`), s.id(in.SiteID), s.id(id), s.id(garden), in.Label, s.nullableID(in.ContentID), generation, expires, in.Quota,
			in.DownloadLimit, in.AccountDownloadLimit)
		if err != nil {
			return err
		}
		for _, version := range in.Versions {
			result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO download_package_files(site_id,package_id,version_id)
				SELECT site_id,?,version_id FROM private_file_versions WHERE site_id=? AND version_id=?`),
				s.id(id), s.id(in.SiteID), s.id(version))
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil {
				return err
			} else if n != 1 {
				return ErrNotFound
			}
		}
		if terms != "" {
			return s.insertDownloadPackageTerms(ctx, tx, in.SiteID, id, 1, terms)
		}
		return nil
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

func (s *Store) currentDownloadPublication(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID) (int64, error) {
	var generation int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT p.publication_generation FROM published_items p
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		WHERE p.site_id=? AND p.content_id=? AND p.visibility='public'`), s.id(siteID), s.id(contentID)).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return generation, err
}

func (s *Store) lockDownloadPolicy(ctx context.Context, tx *sql.Tx, siteID, packageID uuid.UUID) (downloadPolicy, error) {
	var p downloadPolicy
	var content uuid.NullUUID
	var publication sql.NullInt64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id,content_id,publication_generation,generation,expires_at,grant_quota,grants_issued,revoked,terms_version,download_limit,account_download_limit,public_version_id
		FROM download_packages WHERE site_id=? AND package_id=? FOR UPDATE`), s.id(siteID), s.id(packageID)).
		Scan(&p.gardenID, &content, &publication, &p.generation, &p.expires, &p.quota, &p.issued, &p.revoked, &p.termsVersion, &p.downloadLimit, &p.accountDownloadLimit, &p.publicVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return downloadPolicy{}, ErrNotFound
	}
	p.contentID, p.publicationGeneration = content.UUID, publication.Int64
	return p, err
}

// IssueDownloadGrant reserves quota for a new grant. Concurrent requests with
// the same key recover the same active grant without spending quota again.
func (s *Store) IssueDownloadGrant(ctx context.Context, siteID, packageID, versionID uuid.UUID,
	requestDigest, tokenDigest string, ttl time.Duration) (DownloadGrant, error) {
	return s.issueGrant(ctx, siteID, packageID, versionID, uuid.Nil, requestDigest, tokenDigest, ttl)
}

// IssueAccountDownloadGrant binds a bearer to a live account under a capped package.
func (s *Store) IssueAccountDownloadGrant(ctx context.Context, siteID, packageID, versionID, accountID uuid.UUID,
	requestDigest, tokenDigest string, ttl time.Duration) (DownloadGrant, error) {
	if accountID == uuid.Nil {
		return DownloadGrant{}, ErrInvalid
	}
	return s.issueGrant(ctx, siteID, packageID, versionID, accountID, requestDigest, tokenDigest, ttl)
}

func (s *Store) issueGrant(ctx context.Context, siteID, packageID, versionID, accountID uuid.UUID,
	requestDigest, tokenDigest string, ttl time.Duration) (DownloadGrant, error) {
	if siteID == uuid.Nil || packageID == uuid.Nil || versionID == uuid.Nil || !downloadDigest(requestDigest) ||
		!downloadDigest(tokenDigest) || ttl < time.Second || ttl > 24*time.Hour {
		return DownloadGrant{}, ErrInvalid
	}
	var grant DownloadGrant
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if accountID != uuid.Nil {
			if err := s.lockDownloadAccount(ctx, tx, siteID, accountID); err != nil {
				return err
			}
		}
		// The package lock orders grant issuance, quota consumption and revocation.
		p, err := s.lockDownloadPolicy(ctx, tx, siteID, packageID)
		if err != nil {
			return err
		}
		if (p.accountDownloadLimit > 0) != (accountID != uuid.Nil) {
			return ErrDownloadAccountPolicy
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if p.revoked || (p.expires.Valid && !p.expires.Time.After(now)) {
			return ErrNotFound
		}
		if p.contentID != uuid.Nil {
			current, err := s.currentDownloadPublication(ctx, tx, siteID, p.contentID)
			if err != nil {
				return err
			}
			if current != p.publicationGeneration {
				return ErrNotFound
			}
		}
		in := grantRequest{SiteID: siteID, PackageID: packageID, VersionID: versionID, AccountID: accountID,
			RequestDigest: requestDigest, TokenDigest: tokenDigest, TTL: ttl}
		grant, err = s.issueDownloadGrant(ctx, tx, in, p, now)
		return err
	})
	if err != nil {
		return DownloadGrant{}, err
	}
	return grant, nil
}

type grantRequest struct {
	SiteID, PackageID, VersionID, AccountID uuid.UUID
	RequestDigest, TokenDigest              string
	TTL                                     time.Duration
}

func (s *Store) issueDownloadGrant(ctx context.Context, tx *sql.Tx, in grantRequest, p downloadPolicy, now time.Time) (DownloadGrant, error) {
	grant := DownloadGrant{PackageID: in.PackageID, VersionID: in.VersionID, AccountID: in.AccountID}
	var storedToken string
	var storedVersion uuid.UUID
	var revoked bool
	var generation int64
	var account uuid.NullUUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT grant_id,version_id,token_digest,expires_at,revoked,generation,download_limit,account_id FROM download_grants
		WHERE site_id=? AND package_id=? AND request_digest=?`), s.id(in.SiteID), s.id(in.PackageID), in.RequestDigest).
		Scan(&grant.ID, &storedVersion, &storedToken, &grant.ExpiresAt, &revoked, &generation, &grant.DownloadLimit, &account)
	if err == nil {
		if storedVersion != in.VersionID || storedToken != in.TokenDigest || account.UUID != in.AccountID {
			return DownloadGrant{}, ErrConflict
		}
		if revoked || generation != p.generation || !grant.ExpiresAt.After(now) {
			return DownloadGrant{}, ErrNotFound
		}
		grant.ExpiresAt = grant.ExpiresAt.UTC()
		return grant, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return DownloadGrant{}, err
	}
	if p.issued == math.MaxInt64 || (p.quota != 0 && p.issued >= p.quota) {
		return DownloadGrant{}, ErrDownloadQuota
	}
	if grant.ID, err = s.newID(); err != nil {
		return DownloadGrant{}, err
	}
	grant.ExpiresAt = now.Add(in.TTL).Truncate(time.Microsecond)
	if p.expires.Valid && p.expires.Time.Before(grant.ExpiresAt) {
		grant.ExpiresAt = p.expires.Time.UTC()
	}
	grant.DownloadLimit = p.downloadLimit
	row, err := tx.ExecContext(ctx, s.bind(`INSERT INTO download_grants
		(site_id,grant_id,package_id,version_id,generation,request_digest,token_digest,expires_at,revoked,download_limit,account_id)
		SELECT site_id,?,package_id,version_id,?,?,?,?,false,?,? FROM download_package_files WHERE NOT archived AND site_id=? AND package_id=? AND version_id=?`),
		s.id(grant.ID), p.generation, in.RequestDigest, in.TokenDigest, grant.ExpiresAt, grant.DownloadLimit, s.nullableID(in.AccountID),
		s.id(in.SiteID), s.id(in.PackageID), s.id(in.VersionID))
	if err != nil {
		return DownloadGrant{}, err
	}
	if count, err := row.RowsAffected(); err != nil {
		return DownloadGrant{}, err
	} else if count != 1 {
		return DownloadGrant{}, ErrNotFound
	}
	if _, err = tx.ExecContext(ctx, s.bind(`UPDATE download_packages SET grants_issued=grants_issued+1 WHERE site_id=? AND package_id=?`),
		s.id(in.SiteID), s.id(in.PackageID)); err != nil {
		return DownloadGrant{}, err
	}
	if in.AccountID != uuid.Nil {
		if err := s.ensureDownloadAccountUsage(ctx, tx, in.SiteID, in.PackageID, in.AccountID); err != nil {
			return DownloadGrant{}, err
		}
	}
	_, err = s.insertDownloadAudit(ctx, tx, in.SiteID, in.PackageID, grant.ID, "grant_issued", false)
	return grant, err
}

// AuthorizeDownload checks current entitlement, token and expiry before
// returning even the metadata required by HEAD and range responses.
func (s *Store) AuthorizeDownload(ctx context.Context, siteID, grantID uuid.UUID, tokenDigest, method string, ranged bool) (DownloadAsset, error) {
	return s.AuthorizeDownloadWithPassword(ctx, siteID, grantID, tokenDigest, method, ranged, DownloadPasswordProof{})
}

// AuthorizeDownloadWithPassword checks bearer, package proof and terms before
// returning file metadata or creating a delivery audit entry.
func (s *Store) AuthorizeDownloadWithPassword(ctx context.Context, siteID, grantID uuid.UUID, tokenDigest, method string, ranged bool,
	proof DownloadPasswordProof) (DownloadAsset, error) {
	if siteID == uuid.Nil || grantID == uuid.Nil || !downloadDigest(tokenDigest) || (method != "GET" && method != "HEAD") {
		return DownloadAsset{}, ErrInvalid
	}
	var result DownloadAsset
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if s.engine != PostgreSQL {
			// InnoDB checks the audit's package FK before its grant FK. Take
			// the grant's shared lock here so authorization, admission and
			// terms changes all acquire existing grants before their package.
			if err := s.lockInnoDBDownloadGrant(ctx, tx, siteID, grantID, tokenDigest, false); err != nil {
				return err
			}
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var packageID uuid.UUID
		var accepted bool
		var version, file, garden, uploadedBy uuid.NullUUID
		var allGardens sql.NullBool
		var checksum, detected, name sql.NullString
		var size sql.NullInt64
		var policy downloadPasswordState
		// The eligibility read and receipt check use the same snapshot. Only
		// an eligible grant with the current terms accepted joins its file.
		gardenSQL, gardenArgs := s.downloadGardenEligibleSQL(ctx)
		qArgs := append([]any{s.id(siteID), s.id(grantID), tokenDigest, now, now}, gardenArgs...)
		err = tx.QueryRowContext(ctx, s.bind(`SELECT f.version_id,f.file_id,f.checksum,f.byte_length,f.detected_type,f.display_name,f.garden_id,f.all_gardens,f.uploaded_by,
			eligible.package_id,eligible.accepted,eligible.limited,`+downloadPasswordColumns+` FROM (
			SELECT g.site_id,g.package_id,g.version_id,(g.download_limit>0 OR p.account_download_limit>0) AS limited,
				`+downloadTermsAccepted+` AS accepted`+downloadGrantJoin+downloadGrantEligible+gardenSQL+`
			) eligible LEFT JOIN private_file_versions f ON eligible.accepted AND f.site_id=eligible.site_id AND f.version_id=eligible.version_id
			LEFT JOIN download_package_passwords pw ON pw.site_id=eligible.site_id AND pw.package_id=eligible.package_id`),
			qArgs...).
			Scan(&version, &file, &checksum, &size, &detected, &name, &garden, &allGardens, &uploadedBy, &packageID, &accepted, &result.Limited,
				&policy.version, &policy.enabled, &policy.key)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := s.validateDownloadPasswordProof(ctx, tx, siteID, packageID, grantID, proof, policy, now); err != nil {
			return err
		}
		if !accepted {
			return ErrDownloadTermsRequired
		}
		if !version.Valid {
			return ErrNotFound
		}
		result.PrivateFileVersion = PrivateFileVersion{ID: version.UUID, FileID: file.UUID, Checksum: checksum.String,
			Size: size.Int64, ContentType: detected.String, Name: name.String, GardenID: garden.UUID, AllGardens: allGardens.Bool, UploadedBy: uploadedBy.UUID}
		result.PasswordProtected = policy.enabled
		result.AuditID, err = s.insertDownloadAudit(ctx, tx, siteID, packageID, grantID, strings.ToLower(method), ranged)
		return err
	})
	if err != nil {
		return DownloadAsset{}, err
	}
	return result, nil
}

const downloadGrantJoin = ` FROM download_grants g
	JOIN download_packages p ON p.site_id=g.site_id AND p.package_id=g.package_id AND p.generation=g.generation`

// A single primary-key lookup establishes the lock order independently of
// the join plan. Only admission needs to update the grant's transfer count.
func (s *Store) lockInnoDBDownloadGrant(ctx context.Context, tx *sql.Tx, site, grant uuid.UUID, digest string, exclusive bool) error {
	clause := " LOCK IN SHARE MODE"
	if exclusive {
		clause = " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM download_grants
		WHERE site_id=? AND grant_id=? AND token_digest=?`+clause), s.id(site), s.id(grant), digest).Scan(new(int))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

const downloadGrantEligible = ` WHERE g.site_id=? AND g.grant_id=? AND g.token_digest=? AND NOT g.revoked AND NOT p.revoked
	AND g.expires_at>? AND (p.expires_at IS NULL OR p.expires_at>?)
	AND ((p.account_download_limit=0 AND g.account_id IS NULL) OR (p.account_download_limit>0 AND EXISTS (
		SELECT 1 FROM site_users u WHERE u.site_id=g.site_id AND u.user_id=g.account_id AND ` + liveDownloadAccount + `)))` + downloadPublicationEligible

const downloadPublicationEligible = " AND " + downloadPublicationCurrent

const downloadPublicationCurrent = `(p.content_id IS NULL OR EXISTS (
		SELECT 1 FROM published_items i JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
		AND t.provisioning_state='active' WHERE i.site_id=p.site_id AND i.content_id=p.content_id
		AND i.visibility='public' AND i.publication_generation=p.publication_generation))`

// AdmitDownloadTransfer reserves a credit before streaming an eligible 200 or 206 GET.
// Admission and its audit marker commit together, outside the file transfer.
func (s *Store) AdmitDownloadTransfer(ctx context.Context, siteID, grantID, auditID uuid.UUID, tokenDigest string, status int) error {
	return s.AdmitDownloadTransferWithPassword(ctx, siteID, grantID, auditID, tokenDigest, status, DownloadPasswordProof{})
}

// AdmitDownloadTransferWithPassword revalidates the proof while holding the
// package lock shared with password edits and charges all applicable quotas.
func (s *Store) AdmitDownloadTransferWithPassword(ctx context.Context, siteID, grantID, auditID uuid.UUID, tokenDigest string, status int,
	proof DownloadPasswordProof) error {
	if siteID == uuid.Nil || grantID == uuid.Nil || auditID == uuid.Nil || !downloadDigest(tokenDigest) ||
		(status != http.StatusOK && status != http.StatusPartialContent) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var admitted sql.NullInt64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT status_code FROM download_audit
			WHERE site_id=? AND audit_id=? AND grant_id=? AND event_name='get' FOR UPDATE`),
			s.id(siteID), s.id(auditID), s.id(grantID)).Scan(&admitted)
		if errors.Is(err, sql.ErrNoRows) || (admitted.Valid && admitted.Int64 != int64(status)) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Read the bound account without locking the grant. Erasure and
		// issuance both acquire the account before the package or grant.
		var account uuid.NullUUID
		err = tx.QueryRowContext(ctx, s.bind(`SELECT account_id FROM download_grants WHERE site_id=? AND grant_id=? AND token_digest=?`),
			s.id(siteID), s.id(grantID), tokenDigest).Scan(&account)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if account.Valid {
			if err := s.lockDownloadAccount(ctx, tx, siteID, account.UUID); err != nil {
				return err
			}
		}
		// The grant counter needs an exclusive lock. The package supplies
		// policy only: a shared lock allows simultaneous audits and requests
		// for other grants while keeping password and terms edits serialized.
		lock := " FOR NO KEY UPDATE OF g FOR SHARE OF p"
		if s.engine != PostgreSQL {
			if err := s.lockInnoDBDownloadGrant(ctx, tx, siteID, grantID, tokenDigest, true); err != nil {
				return err
			}
			lock = " LOCK IN SHARE MODE"
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var limit, used, accountLimit int64
		var pack uuid.UUID
		var accepted bool
		gardenSQL, gardenArgs := s.downloadGardenEligibleSQL(ctx)
		qArgs := append([]any{s.id(siteID), s.id(grantID), tokenDigest, now, now}, gardenArgs...)
		err = tx.QueryRowContext(ctx, s.bind(`SELECT g.download_limit,g.downloads_used,g.package_id,p.account_download_limit,`+downloadTermsAccepted+
			downloadGrantJoin+downloadGrantEligible+gardenSQL+lock), qArgs...).
			Scan(&limit, &used, &pack, &accountLimit, &accepted)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var policy downloadPasswordState
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT `+downloadPasswordColumns+` FROM download_packages p`+downloadPasswordJoin+
			` WHERE p.site_id=? AND p.package_id=?`), s.id(siteID), s.id(pack)).
			Scan(&policy.version, &policy.enabled, &policy.key); err != nil {
			return err
		}
		if err := s.validateDownloadPasswordProof(ctx, tx, siteID, pack, grantID, proof, policy, now); err != nil {
			return err
		}
		if !accepted {
			return ErrDownloadTermsRequired
		}
		if admitted.Valid || (limit == 0 && accountLimit == 0) {
			return nil
		}
		if limit > 0 && used >= limit {
			return ErrDownloadTransferQuota
		}
		if accountLimit > 0 {
			if err := s.chargeDownloadAccount(ctx, tx, siteID, pack, account.UUID, accountLimit); err != nil {
				return err
			}
		}
		if limit > 0 {
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_grants SET downloads_used=downloads_used+1
				WHERE site_id=? AND grant_id=?`), s.id(siteID), s.id(grantID)); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE download_audit SET status_code=? WHERE site_id=? AND audit_id=?`),
			status, s.id(siteID), s.id(auditID))
		return err
	})
}

func (s *Store) insertDownloadAudit(ctx context.Context, tx *sql.Tx, siteID, packageID, grantID uuid.UUID, event string, ranged bool) (uuid.UUID, error) {
	return s.insertDownloadVersionAudit(ctx, tx, siteID, packageID, grantID, uuid.Nil, event, ranged)
}

func (s *Store) insertDownloadVersionAudit(ctx context.Context, tx *sql.Tx, siteID, packageID, grantID, publicVersion uuid.UUID, event string, ranged bool) (uuid.UUID, error) {
	id, err := s.newID()
	if err != nil {
		return uuid.Nil, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO download_audit(site_id,audit_id,package_id,grant_id,public_version_id,event_name,range_requested,occurred_at)
		VALUES (?,?,?,?,?,?,?,?)`), s.id(siteID), s.id(id), s.id(packageID), s.nullableID(grantID), s.nullableID(publicVersion), event, ranged, s.now().UTC())
	return id, err
}

// RecordDownloadResult stores diagnostic facts without changing quota or grants.
func (s *Store) RecordDownloadResult(ctx context.Context, siteID, auditID uuid.UUID, status int, bytes int64) error {
	_, err := s.db.ExecContext(ctx, s.bind(`UPDATE download_audit SET status_code=?,bytes_written=?
		WHERE site_id=? AND audit_id=? AND bytes_written IS NULL AND (status_code IS NULL OR status_code=?)`),
		status, bytes, s.id(siteID), s.id(auditID), status)
	return err
}

// VerifyDownloadTransferLimits checks the retained package policy and grant usage
// in a restored database, including dumps loaded with foreign keys disabled.
func (s *Store) VerifyDownloadTransferLimits(ctx context.Context) error {
	var invalid bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM download_packages WHERE download_limit<0)
		OR EXISTS (SELECT 1 FROM download_packages p WHERE p.public_version_id IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM download_package_files f WHERE f.site_id=p.site_id AND f.package_id=p.package_id AND NOT f.archived AND f.version_id=p.public_version_id))
		OR EXISTS (SELECT 1 FROM download_grants g LEFT JOIN download_packages p
			ON p.site_id=g.site_id AND p.package_id=g.package_id
			WHERE p.package_id IS NULL OR g.download_limit<>p.download_limit
				OR g.downloads_used<0 OR g.downloads_used>g.download_limit)`).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return errors.New("invalid download transfer limits or usage")
	}
	return s.VerifyDownloadAccountQuotas(ctx)
}

// RevokeDownloadGrant synchronously invalidates an issued grant.
func (s *Store) RevokeDownloadGrant(ctx context.Context, siteID, grantID uuid.UUID) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var packageID uuid.UUID
		var revoked bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT package_id,revoked FROM download_grants WHERE site_id=? AND grant_id=? FOR UPDATE`),
			s.id(siteID), s.id(grantID)).Scan(&packageID, &revoked)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || revoked {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("UPDATE download_grants SET revoked=true WHERE site_id=? AND grant_id=?"),
			s.id(siteID), s.id(grantID)); err != nil {
			return err
		}
		_, err = s.insertDownloadAudit(ctx, tx, siteID, packageID, grantID, "grant_revoked", false)
		return err
	})
}

// RevokeDownloadPackage invalidates all grants for the current policy generation.
func (s *Store) RevokeDownloadPackage(ctx context.Context, siteID, packageID uuid.UUID) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		p, err := s.lockDownloadPolicy(ctx, tx, siteID, packageID)
		if err != nil || p.revoked {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("UPDATE download_packages SET revoked=true,generation=generation+1,public_version_id=NULL WHERE site_id=? AND package_id=?"),
			s.id(siteID), s.id(packageID)); err != nil {
			return err
		}
		_, err = s.insertDownloadAudit(ctx, tx, siteID, packageID, uuid.Nil, "package_revoked", false)
		return err
	})
}
