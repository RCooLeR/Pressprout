package storage

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"math"

	"github.com/google/uuid"
)

// RemoteMCPConfig is the durable active registry identity; no secret is stored.
type RemoteMCPConfig struct {
	Generation  int64
	Enabled     bool
	Fingerprint [32]byte
}

func scanRemoteMCPConfig(row *sql.Row) (RemoteMCPConfig, error) {
	var c RemoteMCPConfig
	var digest []byte
	err := row.Scan(&c.Generation, &c.Enabled, &digest)
	if err != nil {
		return c, err
	}
	if c.Generation < 0 || (c.Enabled && (c.Generation < 1 || len(digest) != 32)) || (!c.Enabled && digest != nil) {
		return c, ErrInvalid
	}
	if c.Enabled {
		copy(c.Fingerprint[:], digest)
		if c.Fingerprint == ([32]byte{}) {
			return c, ErrInvalid
		}
	}
	return c, nil
}

// ReadRemoteMCPConfig is read-only, including when no site configuration exists.
func (s *Store) ReadRemoteMCPConfig(ctx context.Context, site uuid.UUID) (RemoteMCPConfig, error) {
	if site == uuid.Nil {
		return RemoteMCPConfig{}, ErrInvalid
	}
	c, err := scanRemoteMCPConfig(s.db.QueryRowContext(ctx, s.bind("SELECT generation,enabled,config_digest FROM remote_mcp_admission WHERE site_id=?"), s.id(site)))
	if errors.Is(err, sql.ErrNoRows) {
		return RemoteMCPConfig{}, nil
	}
	return c, err
}
func (s *Store) readyForRemoteMCPTx(ctx context.Context, tx *sql.Tx) error {
	var phase string
	err := tx.QueryRowContext(ctx, "SELECT phase FROM "+s.restoreTable()+" WHERE singleton=1 FOR UPDATE").Scan(&phase)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if phase != "ready" {
		return ErrRestoreMaintenance
	}
	return nil
}
func (s *Store) requireRemoteMCPConfig(ctx context.Context, tx *sql.Tx, site uuid.UUID, generation int64, fingerprint [32]byte) error {
	if err := s.readyForRemoteMCPTx(ctx, tx); err != nil {
		return err
	}
	if site == uuid.Nil || generation < 1 || fingerprint == ([32]byte{}) {
		return ErrNotFound
	}
	c, err := scanRemoteMCPConfig(tx.QueryRowContext(ctx, s.bind("SELECT generation,enabled,config_digest FROM remote_mcp_admission WHERE site_id=? FOR UPDATE"), s.id(site)))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !c.Enabled || c.Generation != generation || subtle.ConstantTimeCompare(c.Fingerprint[:], fingerprint[:]) != 1 {
		return ErrNotFound
	}
	return nil
}

// ConfigureRemoteMCP advances the durable generation even if a prior fingerprint returns.
// The trusted CLI validates the complete file before calling this CAS operation.
func (s *Store) ConfigureRemoteMCP(ctx context.Context, site uuid.UUID, expected int64, enabled bool, fingerprint [32]byte) (RemoteMCPConfig, error) {
	if site == uuid.Nil || expected < 0 || (enabled && fingerprint == ([32]byte{})) || (!enabled && fingerprint != ([32]byte{})) {
		return RemoteMCPConfig{}, ErrInvalid
	}
	var result RemoteMCPConfig
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockRemoteMCPAdmission(ctx, tx, site); err != nil {
			return err
		}
		c, err := scanRemoteMCPConfig(tx.QueryRowContext(ctx, s.bind("SELECT generation,enabled,config_digest FROM remote_mcp_admission WHERE site_id=? FOR UPDATE"), s.id(site)))
		if err != nil {
			return err
		}
		if c.Generation != expected || c.Generation == math.MaxInt64 {
			return ErrConflict
		}
		result = RemoteMCPConfig{Generation: c.Generation + 1, Enabled: enabled, Fingerprint: fingerprint}
		var digest any
		if enabled {
			digest = fingerprint[:]
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE remote_mcp_admission SET generation=?,enabled=?,config_digest=? WHERE site_id=?"), result.Generation, enabled, digest, s.id(site))
		return err
	})
	return result, err
}

// CheckRemoteMCPConfig ensures a serving process still matches the active generation.
func (s *Store) CheckRemoteMCPConfig(ctx context.Context, site uuid.UUID, generation int64, fingerprint [32]byte) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error { return s.requireRemoteMCPConfig(ctx, tx, site, generation, fingerprint) })
}
