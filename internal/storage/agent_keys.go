package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// PersonalKeyMCPMaxLifetime bounds a personal key used by an MCP client that
// cannot do OAuth, such as one configured with static headers (D5).
const PersonalKeyMCPMaxLifetime = 30 * 24 * time.Hour

// PersonalKeyMCPSession is what a personal key may do over MCP: the
// operations both the key and its owner's current grant hold.
type PersonalKeyMCPSession struct {
	Account      string
	Locale       string
	Capabilities []string
	Access       Access
	Operations   machineops.Set
	ExpiresAt    time.Time
}

// ReadPersonalKeyMCPSession checks a personal key for MCP use. The key must be
// active and live at most thirty days in total. The MCP layer narrows the
// operations further to reads and draft-only writes.
func (s *Store) ReadPersonalKeyMCPSession(ctx context.Context, a EditorialAuthority) (PersonalKeyMCPSession, error) {
	if a.Kind != EditorialPersonalKey || !a.credentialShapeValid() {
		return PersonalKeyMCPSession{}, ErrEditorialCredentials
	}
	var out PersonalKeyMCPSession
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.lockSiteUserGrant(ctx, tx, a.SiteID, a.ActorID)
		if errors.Is(err, ErrNotFound) {
			return ErrEditorialCredentials
		}
		if err != nil {
			return err
		}
		version, err := s.credentialVersion(ctx, tx, a.SiteID, a.ActorID)
		if errors.Is(err, ErrNotFound) {
			return ErrEditorialCredentials
		}
		if err != nil {
			return err
		}
		record, err := s.readPersonalKey(ctx, tx, a.SiteID, a.KeyID, s.shareLock())
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
			return ErrEditorialCredentials
		}
		if err != nil {
			return err
		}
		recovery, err := s.lockRuntimeRecovery(ctx, tx)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		m := record.metadata
		if m.OwnerID != a.ActorID || m.Version != a.KeyVersion || record.credentialVersion != version || record.epoch != a.ExpectedEpoch || record.epoch != recovery.epoch ||
			m.RevokedAt != nil || now.Before(m.CreatedAt) || !now.Before(record.policy.expires) || record.policy.expires.Sub(m.CreatedAt) > PersonalKeyMCPMaxLifetime ||
			!webauth.EqualHash(record.digest, a.KeyDigest[:]) {
			return ErrEditorialCredentials
		}
		narrowed := narrowPersonalKeyAccess(grant, record.policy)
		entries := []machineops.Entry{}
		for _, definition := range machineops.Definitions() {
			if definition.BindingKind != "per_call" || !holdsOperation(record.policy.capabilities, definition) || !allowsOperationAccess(narrowed, definition.ID) {
				continue
			}
			if record.policy.locale != "" && definition.ScopeKind == "site" && (definition.Domain != "media" || definition.ID == "saveMediaRights" || !record.policy.capabilities.holds("media")) {
				continue
			}
			entries = append(entries, machineops.Entry{ID: definition.ID, SemanticVersion: definition.SemanticVersion})
		}
		set, err := machineops.FromEntries(entries)
		if err != nil {
			return ErrInvalid
		}
		locale := grant.Locale
		if record.policy.locale != "" {
			locale = record.policy.locale
		}
		if err := tx.QueryRowContext(ctx, s.bind("SELECT username FROM site_users WHERE site_id=? AND user_id=?"), s.id(a.SiteID), s.id(a.ActorID)).Scan(&out.Account); err != nil {
			return err
		}
		expiry := minExpiry(record.policy.expires, grant.NextExpiry)
		out.Locale, out.Capabilities, out.Access, out.Operations, out.ExpiresAt = locale, capabilityNames(record.policy.capabilities&grant.Held()), narrowed, set, expiry
		s.noteIssuerPersonalKeyProof(ctx, tx, a, out.Access, expiry)
		return nil
	})
	if err != nil {
		return PersonalKeyMCPSession{}, err
	}
	return out, nil
}
