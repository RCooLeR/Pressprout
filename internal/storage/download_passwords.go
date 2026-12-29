package storage

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/password"
)

var ErrDownloadPasswordRequired = errors.New("download package password proof required")

const DownloadPasswordProofLifetime = time.Hour

type DownloadPackagePasswordStatus struct {
	PackageID uuid.UUID `json:"package_id"`
	Enabled   bool      `json:"enabled"`
	Version   int64     `json:"version"`
}

const downloadPasswordJoin = ` LEFT JOIN download_package_passwords pw ON pw.site_id=p.site_id AND pw.package_id=p.package_id`
const downloadPasswordColumns = `COALESCE(pw.version,0),pw.verifier IS NOT NULL,pw.signing_key`

// DownloadPackagePasswordStatus returns only policy state, never verifier or key.
func (s *Store) DownloadPackagePasswordStatus(ctx context.Context, site, pack uuid.UUID) (DownloadPackagePasswordStatus, error) {
	if site == uuid.Nil || pack == uuid.Nil {
		return DownloadPackagePasswordStatus{}, ErrInvalid
	}
	status := DownloadPackagePasswordStatus{PackageID: pack}
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COALESCE(pw.version,0),pw.verifier IS NOT NULL
		FROM download_packages p`+downloadPasswordJoin+` WHERE p.site_id=? AND p.package_id=?`),
		s.id(site), s.id(pack)).Scan(&status.Version, &status.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadPackagePasswordStatus{}, ErrNotFound
	}
	return status, err
}

// SetDownloadPackagePassword rotates or removes the policy at an expected version.
// A cleared policy preserves its version, so a stale operator cannot overwrite it.
func (s *Store) SetDownloadPackagePassword(ctx context.Context, site, pack uuid.UUID, expected int64, verifier string) (DownloadPackagePasswordStatus, error) {
	if site == uuid.Nil || pack == uuid.Nil || expected < 0 || expected == math.MaxInt64 ||
		(verifier != "" && !password.ValidVerifier(verifier)) {
		return DownloadPackagePasswordStatus{}, ErrInvalid
	}
	var key [32]byte
	var nextVerifier, nextKey any
	if verifier != "" {
		if _, err := rand.Read(key[:]); err != nil {
			return DownloadPackagePasswordStatus{}, err
		}
		nextVerifier, nextKey = verifier, key[:]
	}
	status := DownloadPackagePasswordStatus{PackageID: pack}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		policy, err := s.lockDownloadPolicy(ctx, tx, site, pack)
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, s.bind(`SELECT COALESCE(pw.version,0),pw.verifier IS NOT NULL
			FROM download_packages p`+downloadPasswordJoin+` WHERE p.site_id=? AND p.package_id=?`),
			s.id(site), s.id(pack)).Scan(&status.Version, &status.Enabled)
		if err != nil {
			return err
		}
		if status.Version != expected {
			return ErrConflict
		}
		if verifier == "" && !status.Enabled {
			return nil
		}
		status.Version++
		status.Enabled = verifier != ""
		if status.Enabled && policy.publicVersion.Valid {
			if err := s.withdrawPublicDownload(ctx, tx, site, pack); err != nil {
				return err
			}
		}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO download_package_passwords(site_id,package_id,version,verifier,signing_key)
				VALUES (?,?,?,?,?)`), s.id(site), s.id(pack), status.Version, nextVerifier, nextKey)
		} else {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE download_package_passwords SET version=?,verifier=?,signing_key=?
				WHERE site_id=? AND package_id=?`), status.Version, nextVerifier, nextKey, s.id(site), s.id(pack))
		}
		return err
	})
	if err != nil {
		return DownloadPackagePasswordStatus{}, err
	}
	return status, nil
}

// DownloadPasswordProof represents a candidate cookie and the server-selected
// public origin. The original download bearer is required independently.
type DownloadPasswordProof struct {
	Origin, Cookie string
}

type downloadPasswordState struct {
	version int64
	enabled bool
	key     []byte
}

type DownloadGrantPassword struct {
	PackageID uuid.UUID
	ExpiresAt time.Time
	Verifier  string `json:"-"`
	version   int64
	site      uuid.UUID
	grant     uuid.UUID
	epoch     uuid.UUID
	key       [32]byte
}

func (g DownloadGrantPassword) Proof(origin string, now time.Time) (string, time.Time, error) {
	if g.Verifier == "" || origin == "" {
		return "", time.Time{}, ErrInvalid
	}
	expires := now.Add(DownloadPasswordProofLifetime).UTC().Truncate(time.Second)
	if g.ExpiresAt.Before(expires) {
		expires = g.ExpiresAt.UTC().Truncate(time.Second)
	}
	if !expires.After(now) {
		return "", time.Time{}, ErrNotFound
	}
	var payload [24]byte
	binary.BigEndian.PutUint64(payload[:8], uint64(expires.Unix()))
	if _, err := rand.Read(payload[8:]); err != nil {
		return "", time.Time{}, err
	}
	return base64.RawURLEncoding.EncodeToString(append(payload[:], g.proofMAC(origin, payload[:])...)), expires, nil
}

func (g DownloadGrantPassword) proofMAC(origin string, payload []byte) []byte {
	mac := hmac.New(sha256.New, g.key[:])
	mac.Write([]byte("pressprout:download-password:v1\x00"))
	mac.Write(g.site[:])
	mac.Write(g.PackageID[:])
	mac.Write(g.grant[:])
	mac.Write(g.epoch[:])
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(g.version)))
	mac.Write(payload)
	mac.Write([]byte(origin))
	return mac.Sum(nil)
}

// The recovery site identifies the backup installation; its epoch is shared by
// all sites. The actual site remains bound separately in download SQL and MACs.
func (s *Store) downloadPasswordEpoch(ctx context.Context, q rowQueryer, site uuid.UUID) (uuid.UUID, error) {
	var epoch, recoverySite uuid.UUID
	var phase string
	err := q.QueryRowContext(ctx, "SELECT site_id,cache_epoch,phase FROM "+s.restoreTable()+" WHERE singleton=1").
		Scan(&recoverySite, &epoch, &phase)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err == nil && (phase != "ready" || recoverySite == uuid.Nil || epoch == uuid.Nil) {
		return uuid.Nil, ErrRestoreMaintenance
	}
	return epoch, err
}

func (s *Store) validateDownloadPasswordProof(ctx context.Context, q rowQueryer, site, pack, grant uuid.UUID, proof DownloadPasswordProof,
	state downloadPasswordState, now time.Time) error {
	if !state.enabled {
		return nil
	}
	const size = 24 + sha256.Size
	if proof.Origin == "" || len(proof.Cookie) != base64.RawURLEncoding.EncodedLen(size) {
		return ErrDownloadPasswordRequired
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(proof.Cookie)
	if err != nil || len(raw) != size || int64(binary.BigEndian.Uint64(raw[:8])) <= now.Unix() {
		return ErrDownloadPasswordRequired
	}
	if len(state.key) != 32 || state.version <= 0 {
		return errors.New("invalid download password policy")
	}
	epoch, err := s.downloadPasswordEpoch(ctx, q, site)
	if err != nil {
		return err
	}
	gate := DownloadGrantPassword{PackageID: pack, site: site, grant: grant, epoch: epoch, version: state.version}
	copy(gate.key[:], state.key)
	if !hmac.Equal(raw[24:], gate.proofMAC(proof.Origin, raw[:24])) {
		return ErrDownloadPasswordRequired
	}
	return nil
}

// DownloadGrantPassword verifies the bearer independently before showing an
// unlock challenge, exchanging a pasted token or hashing a submitted password.
func (s *Store) DownloadGrantPassword(ctx context.Context, site, grant uuid.UUID, digest string) (DownloadGrantPassword, error) {
	if site == uuid.Nil || grant == uuid.Nil || !downloadDigest(digest) {
		return DownloadGrantPassword{}, ErrInvalid
	}
	policy := DownloadGrantPassword{site: site, grant: grant}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var verifier sql.NullString
		var key []byte
		gardenSQL, gardenArgs := s.downloadGardenEligibleSQL(ctx)
		qArgs := append([]any{s.id(site), s.id(grant), digest, now, now}, gardenArgs...)
		err = tx.QueryRowContext(ctx, s.bind(`SELECT g.package_id,g.expires_at,COALESCE(pw.version,0),pw.verifier,pw.signing_key`+
			downloadGrantJoin+downloadPasswordJoin+downloadGrantEligible+gardenSQL), qArgs...).
			Scan(&policy.PackageID, &policy.ExpiresAt, &policy.version, &verifier, &key)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		policy.ExpiresAt = policy.ExpiresAt.UTC()
		if verifier.Valid {
			if len(key) != len(policy.key) || !password.ValidVerifier(verifier.String) || policy.version <= 0 {
				return errors.New("invalid download password policy")
			}
			policy.Verifier = verifier.String
			copy(policy.key[:], key)
			policy.epoch, err = s.downloadPasswordEpoch(ctx, tx, site)
		}
		return err
	})
	if err != nil {
		return DownloadGrantPassword{}, err
	}
	return policy, nil
}

// VerifyDownloadPackagePasswords validates policy bindings and encoded hashes
// after a native restore. Proof cookies are invalidated by the restore epoch.
func (s *Store) VerifyDownloadPackagePasswords(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT pw.site_id,p.package_id,pw.version,pw.verifier,pw.signing_key
		FROM download_package_passwords pw LEFT JOIN download_packages p ON p.site_id=pw.site_id AND p.package_id=pw.package_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site uuid.UUID
		var pack uuid.NullUUID
		var version int64
		var verifier sql.NullString
		var key []byte
		if err := rows.Scan(&site, &pack, &version, &verifier, &key); err != nil {
			return err
		}
		if site == uuid.Nil || !pack.Valid || pack.UUID == uuid.Nil || version <= 0 ||
			(verifier.Valid && (len(key) != 32 || !password.ValidVerifier(verifier.String))) ||
			(!verifier.Valid && key != nil) {
			return errors.New("invalid retained download package password policy")
		}
	}
	return rows.Err()
}
