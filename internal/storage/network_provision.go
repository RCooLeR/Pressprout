package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/google/uuid"
)

const (
	provisionPending   = "pending"
	provisionInstalled = "installed"
	provisionReady     = "ready"
)

var networkProvisionKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)

// PrepareNetworkSite reserves site and host UUIDs with their directory origins.
// Identical retries return the same reservation.
func (s *Store) PrepareNetworkSite(ctx context.Context, primarySite uuid.UUID, digest [32]byte, key, name, publicOrigin, deskOrigin string) (NetworkSite, error) {
	if primarySite == uuid.Nil || digest == ([32]byte{}) || !networkProvisionKey.MatchString(key) {
		return NetworkSite{}, ErrInvalid
	}
	entry, err := (NetworkSite{DisplayName: name, PublicOrigin: publicOrigin,
		DeskOrigin: deskOrigin, Version: 1, ProvisionKey: key, ProvisionState: provisionPending, CanCancel: true}).normalizedDetails()
	if err != nil {
		return NetworkSite{}, err
	}
	var result NetworkSite
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		installed, err := s.lockNetworkOperator(ctx, tx, primarySite, digest)
		if err != nil {
			return err
		}
		current, err := s.readNetworkProvision(ctx, tx, primarySite, key)
		if err == nil {
			if current.DisplayName != entry.DisplayName || current.PublicOrigin != entry.PublicOrigin || current.DeskOrigin != entry.DeskOrigin {
				return ErrConflict
			}
			result = current
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		if entry.SiteID == uuid.Nil {
			siteID, err := s.newID()
			if err != nil {
				return err
			}
			hostID, err := s.newID()
			if err != nil {
				return err
			}
			entry.SiteID, entry.HostID = siteID, hostID
		}
		if entry.SiteID == uuid.Nil || entry.HostID == uuid.Nil || entry.SiteID == primarySite ||
			entry.HostID == installed.HostID || entry.SiteID == entry.HostID {
			return ErrConflict
		}
		if err := s.insertNetworkSite(ctx, tx, primarySite, entry); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO network_provisions (primary_site_id,provision_key,site_id) VALUES (?,?,?)"),
			s.id(primarySite), key, s.id(entry.SiteID))
		if uniqueViolation(err) {
			return ErrConflict
		}
		result = entry
		return err
	})
	if err != nil {
		return NetworkSite{}, err
	}
	return result, nil
}

func (s *Store) readNetworkProvision(ctx context.Context, tx *sql.Tx, primarySite uuid.UUID, key string) (NetworkSite, error) {
	return scanNetworkSite(tx.QueryRowContext(ctx, s.bind(networkSitesSelect+" WHERE n.primary_site_id=? AND n.provision_key=?"),
		s.id(primarySite), key))
}

// NetworkProvision reads one reservation for the trusted local primary CLI.
func (s *Store) NetworkProvision(ctx context.Context, primarySite uuid.UUID, key string) (NetworkSite, error) {
	return s.withNetworkProvision(ctx, primarySite, key, nil)
}

// BindNetworkProvision claims a verified destination before any target writes.
func (s *Store) BindNetworkProvision(ctx context.Context, primarySite uuid.UUID, key string, siteID uuid.UUID, destination [32]byte) (NetworkSite, error) {
	if siteID == uuid.Nil || destination == ([32]byte{}) {
		return NetworkSite{}, ErrInvalid
	}
	return s.withNetworkProvision(ctx, primarySite, key, func(tx *sql.Tx, entry *NetworkSite, fingerprint []byte) error {
		// An unbound reservation can be cancelled and its key reused during preflight.
		if entry.SiteID != siteID {
			return ErrConflict
		}
		entry.CanCancel = false
		if bytes.Equal(fingerprint, destination[:]) {
			return nil
		}
		if len(fingerprint) != 0 {
			return ErrConflict
		}
		_, err := tx.ExecContext(ctx, s.bind("UPDATE network_provisions SET destination_fingerprint=? WHERE primary_site_id=? AND provision_key=?"),
			destination[:], s.id(primarySite), key)
		if uniqueViolation(err) {
			return ErrConflict
		}
		return err
	})
}

// CompleteNetworkProvision records a receipt for the bound destination and
// makes its entry editable. Replaying a matching receipt preserves its version.
func (s *Store) CompleteNetworkProvision(ctx context.Context, primarySite uuid.UUID, key string, siteID, hostID uuid.UUID, destination [32]byte) (NetworkSite, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || destination == ([32]byte{}) {
		return NetworkSite{}, ErrInvalid
	}
	return s.withNetworkProvision(ctx, primarySite, key, func(tx *sql.Tx, entry *NetworkSite, fingerprint []byte) error {
		if entry.SiteID != siteID || entry.HostID != hostID || !bytes.Equal(fingerprint, destination[:]) {
			return ErrConflict
		}
		if entry.ProvisionState != provisionPending {
			return nil
		}
		if entry.Version == math.MaxInt64 {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE network_provisions SET completed=TRUE,awaiting_routing=TRUE WHERE primary_site_id=? AND provision_key=?"),
			s.id(primarySite), key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE network_sites SET version=version+1 WHERE primary_site_id=? AND site_id=?"),
			s.id(primarySite), s.id(siteID)); err != nil {
			return err
		}
		entry.Version++
		entry.ProvisionState = provisionInstalled
		return nil
	})
}

// ActivateNetworkSite records the operator's confirmation that both routes work.
func (s *Store) ActivateNetworkSite(ctx context.Context, primarySite uuid.UUID, digest [32]byte, siteID, hostID uuid.UUID, expected int64) (NetworkSite, error) {
	var entry NetworkSite
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockNetworkOperator(ctx, tx, primarySite, digest); err != nil {
			return err
		}
		args := []any{s.id(primarySite), s.id(siteID)}
		var err error
		entry, err = scanNetworkSite(tx.QueryRowContext(ctx, s.bind(networkSitesSelect+" WHERE e.primary_site_id=? AND e.site_id=?"), args...))
		if err != nil {
			return err
		}
		if entry.ProvisionState != provisionInstalled || entry.HostID != hostID || entry.Version != expected || expected == math.MaxInt64 {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE network_provisions SET awaiting_routing=FALSE WHERE primary_site_id=? AND site_id=?"), args...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind("UPDATE network_sites SET version=version+1 WHERE primary_site_id=? AND site_id=?"), args...); err != nil {
			return err
		}
		entry.Version++
		entry.ProvisionState = provisionReady
		return nil
	})
	return entry, err
}

func (s *Store) withNetworkProvision(ctx context.Context, primarySite uuid.UUID, key string, mutate func(*sql.Tx, *NetworkSite, []byte) error) (NetworkSite, error) {
	if primarySite == uuid.Nil || !networkProvisionKey.MatchString(key) {
		return NetworkSite{}, ErrInvalid
	}
	var entry NetworkSite
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		_, operator, err := s.lockEnabledNetworkDirectory(ctx, tx, primarySite)
		if err != nil {
			return err
		}
		if _, err := s.lockSiteUserGrant(ctx, tx, primarySite, operator); errors.Is(err, ErrNotFound) {
			return ErrForbidden
		} else if err != nil {
			return err
		}
		entry, err = s.readNetworkProvision(ctx, tx, primarySite, key)
		if err != nil {
			return err
		}
		var fingerprint []byte
		if err := tx.QueryRowContext(ctx, s.bind("SELECT destination_fingerprint FROM network_provisions WHERE primary_site_id=? AND provision_key=?"),
			s.id(primarySite), key).Scan(&fingerprint); err != nil {
			return err
		}
		if !validProvisionFingerprint(fingerprint, entry.ProvisionState != provisionPending) {
			return fmt.Errorf("stored network provision %q has an invalid destination fingerprint", key)
		}
		if mutate == nil {
			return nil
		}
		return mutate(tx, &entry, fingerprint)
	})
	if err != nil {
		return NetworkSite{}, err
	}
	return entry, nil
}

func validProvisionFingerprint(fingerprint []byte, completed bool) bool {
	if fingerprint == nil {
		return !completed
	}
	var empty [32]byte
	return len(fingerprint) == len(empty) && !bytes.Equal(fingerprint, empty[:])
}
