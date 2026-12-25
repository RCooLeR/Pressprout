package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"
)

type issuerContextKey struct{}

type issuerBinding struct {
	authority EditorialAuthority
	granted   Access
	disabled  bool
}

type issuerTxProof struct {
	locked        bool
	fullyProven   bool
	epochChecked  bool
	recoveryEpoch uuid.UUID
	agentEpoch    uuid.UUID
	access        Access
	expiry        time.Time
}

// WithIssuer binds the credential of a request, and the access it was given,
// to every write made with ctx.
func WithIssuer(ctx context.Context, a EditorialAuthority, granted Access) context.Context {
	return context.WithValue(ctx, issuerContextKey{}, issuerBinding{
		authority: a,
		granted:   granted,
	})
}

// WithoutIssuer clears any bound request issuer on ctx so audit, release, or
// sign-out writes that record an already completed outcome are not re-proved.
func WithoutIssuer(ctx context.Context) context.Context {
	return context.WithValue(ctx, issuerContextKey{}, issuerBinding{disabled: true})
}

func issuerFromContext(ctx context.Context) (issuerBinding, bool) {
	if ctx == nil {
		return issuerBinding{}, false
	}
	binding, ok := ctx.Value(issuerContextKey{}).(issuerBinding)
	if !ok || binding.disabled {
		return issuerBinding{}, false
	}
	return binding, true
}

func hasIssuer(ctx context.Context) bool {
	_, ok := issuerFromContext(ctx)
	return ok
}

func narrowPersonalKeyAccess(grant UserGrant, policy personalKeyPolicy) Access {
	if grant.Locale != "" && policy.locale != "" && grant.Locale != policy.locale {
		return Access{}
	}
	narrowed := grant
	if policy.locale != "" {
		narrowed.Locale = policy.locale
	}
	return narrowed.Access().narrowCapabilities(policy.capabilities)
}

func (s *Store) clearIssuerProof(tx *sql.Tx) {
	s.issuerMu.Lock()
	if s.issuerProven != nil {
		delete(s.issuerProven, tx)
	}
	s.issuerMu.Unlock()
}

func (s *Store) getIssuerProof(tx *sql.Tx) (issuerTxProof, bool) {
	s.issuerMu.Lock()
	defer s.issuerMu.Unlock()
	if s.issuerProven == nil {
		return issuerTxProof{}, false
	}
	p, ok := s.issuerProven[tx]
	if !ok {
		return issuerTxProof{}, false
	}
	return *p, true
}

func (s *Store) setIssuerProof(tx *sql.Tx, update func(*issuerTxProof)) {
	s.issuerMu.Lock()
	if s.issuerProven == nil {
		s.issuerProven = make(map[*sql.Tx]*issuerTxProof)
	}
	p, ok := s.issuerProven[tx]
	if !ok {
		p = &issuerTxProof{}
		s.issuerProven[tx] = p
	}
	update(p)
	s.issuerMu.Unlock()
}

func (s *Store) noteIssuerSessionProof(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID, digest [32]byte, acc Access, expiry time.Time) {
	binding, ok := issuerFromContext(ctx)
	if !ok || binding.authority.Kind != EditorialSession {
		return
	}
	a := binding.authority
	if a.SiteID != siteID || a.ActorID != actorID || a.SessionDigest != digest {
		return
	}
	s.setIssuerProof(tx, func(p *issuerTxProof) {
		p.locked = true
		p.access = acc
		p.expiry = expiry
	})
}

func (s *Store) noteIssuerPersonalKeyProof(ctx context.Context, tx *sql.Tx, locked EditorialAuthority, acc Access, expiry time.Time) {
	binding, ok := issuerFromContext(ctx)
	if !ok || binding.authority.Kind != EditorialPersonalKey {
		return
	}
	a := binding.authority
	if a.SiteID != locked.SiteID || a.ActorID != locked.ActorID || a.KeyID != locked.KeyID || a.KeyVersion != locked.KeyVersion || a.KeyDigest != locked.KeyDigest {
		return
	}
	s.setIssuerProof(tx, func(p *issuerTxProof) {
		p.locked = true
		p.access = acc
		p.expiry = expiry
	})
}

func (s *Store) noteIssuerAgentProof(ctx context.Context, tx *sql.Tx, locked RemoteMCPAuthority, acc Access, expiry time.Time, epoch uuid.UUID) {
	binding, ok := issuerFromContext(ctx)
	if !ok || binding.authority.Kind != EditorialOAuth {
		return
	}
	a := binding.authority
	if a.OAuth != locked {
		return
	}
	s.setIssuerProof(tx, func(p *issuerTxProof) {
		p.locked = true
		p.access = acc
		p.expiry = expiry
		p.agentEpoch = epoch
	})
}

func (s *Store) noteIssuerEpochProof(ctx context.Context, tx *sql.Tx, epoch uuid.UUID) {
	if !hasIssuer(ctx) {
		return
	}
	s.setIssuerProof(tx, func(p *issuerTxProof) {
		p.epochChecked = true
		p.recoveryEpoch = epoch
	})
}

// lockPersonalKeyIssuer proves a personal key inside tx, allowing an empty
// Operation for MCP keys that bind the key across multiple tools.
func (s *Store) lockPersonalKeyIssuer(ctx context.Context, tx *sql.Tx, a EditorialAuthority) (Access, time.Time, error) {
	if a.SiteID == uuid.Nil || a.ActorID == uuid.Nil || a.KeyID == uuid.Nil || a.KeyDigest == [32]byte{} || a.KeyVersion < 1 || a.KeyVersion > PersonalKeyMaxVersion {
		return Access{}, time.Time{}, ErrEditorialCredentials
	}
	if a.Operation != "" {
		grant, expiry, proof, err := s.lockPersonalKeyAuthority(ctx, tx, a)
		if err != nil {
			return Access{}, time.Time{}, err
		}
		return narrowPersonalKeyAccess(grant, proof.policy), expiry, nil
	}
	grant, err := s.lockSiteUserGrant(ctx, tx, a.SiteID, a.ActorID)
	if errors.Is(err, ErrNotFound) {
		return Access{}, time.Time{}, ErrEditorialCredentials
	}
	if err != nil {
		return Access{}, time.Time{}, err
	}
	var version int64
	err = tx.QueryRowContext(ctx, s.bind("SELECT credential_version FROM site_users WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL"), s.id(a.SiteID), s.id(a.ActorID)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return Access{}, time.Time{}, ErrEditorialCredentials
	}
	if err != nil {
		return Access{}, time.Time{}, err
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	record, err := s.readPersonalKey(ctx, tx, a.SiteID, a.KeyID, lock)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
		return Access{}, time.Time{}, ErrEditorialCredentials
	}
	if err != nil {
		return Access{}, time.Time{}, err
	}
	now := s.now().UTC()
	if record.metadata.OwnerID != a.ActorID || record.metadata.Version != a.KeyVersion || record.credentialVersion != version || record.epoch != a.ExpectedEpoch ||
		record.metadata.RevokedAt != nil || now.Before(record.metadata.CreatedAt) || !now.Before(record.policy.expires) || !webauth.EqualHash(record.digest, a.KeyDigest[:]) {
		return Access{}, time.Time{}, ErrEditorialCredentials
	}
	acc := narrowPersonalKeyAccess(grant, record.policy)
	s.noteIssuerPersonalKeyProof(ctx, tx, a, acc, record.policy.expires)
	return acc, record.policy.expires, nil
}

// proveIssuer verifies that the request credential bound to ctx is still live,
// unexpired, matches the restore epoch, and holds the exact Access granted at
// request start. It runs before commit in writeOnce, writeDraft, and
// runWriteWithoutCommitRetry, and may be called earlier in self-revoking writes.
func (s *Store) proveIssuer(ctx context.Context, tx *sql.Tx) error {
	binding, ok := issuerFromContext(ctx)
	if !ok {
		return nil
	}
	proof, hasProof := s.getIssuerProof(tx)
	if hasProof && proof.fullyProven {
		if !s.now().Before(proof.expiry) {
			return ErrEditorialCredentials
		}
		return nil
	}
	a := binding.authority
	if hasProof && proof.locked {
		if !proof.access.Equal(binding.granted) {
			return ErrEditorialCredentials
		}
		if a.Kind == EditorialOAuth && proof.agentEpoch != a.ExpectedEpoch {
			return ErrEditorialCredentials
		}
		if !proof.epochChecked {
			recovery, err := s.lockRuntimeRecovery(ctx, tx)
			if err != nil {
				return err
			}
			if recovery.epoch != a.ExpectedEpoch {
				return ErrRestoreMaintenance
			}
		} else if proof.recoveryEpoch != a.ExpectedEpoch {
			return ErrRestoreMaintenance
		}
		if !s.now().Before(proof.expiry) {
			return ErrEditorialCredentials
		}
		s.setIssuerProof(tx, func(p *issuerTxProof) {
			p.fullyProven = true
			p.epochChecked = true
		})
		return nil
	}

	if err := s.provisionPoint("issuer:before-proof"); err != nil {
		return err
	}
	var current Access
	var expiry time.Time
	switch a.Kind {
	case EditorialSession:
		if a.SiteID == uuid.Nil || a.ActorID == uuid.Nil || a.SessionDigest == [32]byte{} {
			return ErrEditorialCredentials
		}
		grant, exp, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
			return ErrEditorialCredentials
		}
		if err != nil {
			return err
		}
		current, expiry = grant.Access(), exp
	case EditorialPersonalKey:
		acc, exp, err := s.lockPersonalKeyIssuer(ctx, tx, a)
		if err != nil {
			return err
		}
		current, expiry = acc, exp
	case EditorialOAuth:
		if a.SiteID == uuid.Nil || a.OAuth.SiteID != a.SiteID || !a.OAuth.valid() {
			return ErrEditorialCredentials
		}
		acc, exp, g, err := s.lockAgentConnection(ctx, tx, a.OAuth)
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrForbidden) {
			return ErrEditorialCredentials
		}
		if err != nil {
			return err
		}
		if g.epoch != a.ExpectedEpoch {
			return ErrEditorialCredentials
		}
		current, expiry = acc, exp
	default:
		return ErrEditorialCredentials
	}
	recovery, err := s.lockRuntimeRecovery(ctx, tx)
	if err != nil {
		return err
	}
	if recovery.epoch != a.ExpectedEpoch {
		return ErrRestoreMaintenance
	}
	if !current.Equal(binding.granted) {
		return ErrEditorialCredentials
	}
	if !s.now().Before(expiry) {
		return ErrEditorialCredentials
	}
	s.setIssuerProof(tx, func(p *issuerTxProof) {
		p.locked = true
		p.fullyProven = true
		p.epochChecked = true
		p.recoveryEpoch = recovery.epoch
		p.access = current
		p.expiry = expiry
	})
	if err := s.provisionPoint("issuer:after-proof"); err != nil {
		return err
	}
	return nil
}
