package storage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"math"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"time"
)

// OperationAuthority is server-prepared issuing credential identity. An agent
// connection carries capabilities; a service still resolves each operation's targets.
// Each application service resolves the operation's real target.
type OperationAuthority EditorialAuthority

type OperationRelease struct {
	store          *Store
	authority      OperationAuthority
	operation      string
	access         Access
	key            personalKeyProof
	oauth          remoteMCPSiteProof
	correlation    uuid.UUID
	committed      bool
	content, typ   uuid.UUID
	locale         string
	seoTypes       []seoTypeState
	seoItems       []seoItemState
	seoWriteSchema int64
}

// Access returns the locked capability snapshot captured when the operation was prepared.
func (r OperationRelease) Access() Access { return r.access }

func (a OperationAuthority) validOperation(operation string) bool {
	credential := EditorialAuthority(a)
	definition, ok := machineops.Lookup(operation)
	return credential.credentialShapeValid() && ok && definition.BindingKind == "per_call" && (a.Kind == EditorialSession || a.Operation == operation)
}

// keyUsesOwnerAccess names the operations in which a personal key works with the
// capabilities and languages of its owner, each with the reason. In all other
// operations, also in new ones, a key has what its owner and its own policy
// allow, as an agent connection has. TestKeyAndAgentParityContract compares them.
var keyUsesOwnerAccess = map[string]string{
	"createDraftFromFormSubmission": "a key for the answers to forms may turn an answer into a draft without content",
}

// CapabilityError refuses a part of an operation that needs one more capability
// than the operation itself.
type CapabilityError struct {
	Capability Capability
	Part       string
}

func (e *CapabilityError) Error() string {
	return e.Part + " needs the " + string(e.Capability) + " capability"
}

func (e *CapabilityError) Unwrap() error { return ErrForbidden }

func (s *Store) lockOperationCredential(ctx context.Context, tx *sql.Tx, a OperationAuthority, operation string) (Access, time.Time, personalKeyProof, remoteMCPSiteProof, error) {
	if !a.validOperation(operation) {
		return Access{}, time.Time{}, personalKeyProof{}, remoteMCPSiteProof{}, ErrEditorialCredentials
	}
	var acc Access
	var expiry time.Time
	var key personalKeyProof
	var oauth remoteMCPSiteProof
	var err error
	switch a.Kind {
	case EditorialSession:
		var grant UserGrant
		grant, expiry, err = s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
		acc = grant.Access()
	case EditorialPersonalKey:
		var grant UserGrant
		grant, expiry, key, err = s.lockPersonalKeyAuthority(ctx, tx, EditorialAuthority(a))
		acc = narrowPersonalKeyAccess(grant, key.policy)
		if keyUsesOwnerAccess[operation] != "" {
			acc = grant.Access()
		}
	case EditorialOAuth:
		var g agentGrant
		acc, expiry, g, err = s.lockAgentConnection(ctx, tx, a.OAuth)
		definition, _ := machineops.Lookup(operation)
		if err == nil && (!holdsOperation(acc.held(), definition) || g.epoch != a.ExpectedEpoch) {
			err = ErrEditorialCredentials
		}
		// Publication by an agent waits for a person unless an operator let
		// this connection run it directly (D4).
		if err == nil && agentApprovalOperations[operation] && !g.direct {
			err = ErrForbidden
		}
		oauth = remoteMCPSiteProof{g}
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
		err = ErrEditorialCredentials
	}
	if err == nil {
		err = s.requireOperationModule(ctx, tx, operation)
	}
	if err != nil {
		return Access{}, time.Time{}, key, oauth, err
	}
	recovery, err := s.lockRuntimeRecovery(ctx, tx)
	if err != nil {
		return Access{}, time.Time{}, key, oauth, err
	}
	if recovery.epoch != a.ExpectedEpoch {
		return Access{}, time.Time{}, key, oauth, ErrRestoreMaintenance
	}
	if err := s.provisionPoint("site-operation:authority-locked"); err != nil {
		return Access{}, time.Time{}, key, oauth, err
	}
	return acc, expiry, key, oauth, nil
}

func (s *Store) lockSiteOperation(ctx context.Context, tx *sql.Tx, a OperationAuthority, operation string) (Access, time.Time, personalKeyProof, remoteMCPSiteProof, error) {
	acc, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, operation)
	if err != nil {
		return acc, expiry, key, oauth, err
	}
	if !allowsOperationAccess(acc, operation) {
		return acc, expiry, key, oauth, ErrForbidden
	}
	if key.id != uuid.Nil && key.policy.locale != "" {
		def, ok := machineops.Lookup(operation)
		if !ok || def.Domain != "media" || operation == "saveMediaRights" || !key.policy.capabilities.holds("media") {
			return acc, expiry, key, oauth, ErrEditorialCredentials
		}
	}
	return acc, expiry, key, oauth, nil
}

func (s *Store) siteOperationEvent(ctx context.Context, tx *sql.Tx, release OperationRelease, action, outcome string) error {
	if release.key.id == uuid.Nil {
		return nil
	}
	return s.writePersonalKeyEvents(ctx, tx, release.authority.SiteID, "request", []PersonalKeyEvent{{Pool: "request", KeyID: release.key.id, ActorID: release.key.owner, OwnerID: release.key.owner, Operation: release.operation, Action: action, Outcome: outcome, Version: release.key.version, CorrelationID: release.correlation, TargetID: release.content}})
}

// CheckSiteOperation authorizes parser/precondition handling without creating an
// orphan prepared audit event. The write must lock authority again in its transaction.
func (s *Store) CheckSiteOperation(ctx context.Context, a OperationAuthority, operation string) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		_, expiry, _, _, err := s.lockSiteOperation(ctx, tx, a, operation)
		if err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

// PrepareSiteOperation pins credential authority, not a report-data snapshot.
// Native report queries may observe live counters; release rechecks authority.
func (s *Store) PrepareSiteOperation(ctx context.Context, a OperationAuthority, operation string) (OperationRelease, error) {
	var release OperationRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		acc, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, operation)
		if err != nil {
			return err
		}
		release = OperationRelease{store: s, authority: a, operation: operation, access: acc, key: key, oauth: oauth, correlation: uuid.New()}
		if err := s.siteOperationEvent(ctx, tx, release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationRelease{}, err
	}
	return release, nil
}

func (s *Store) FenceOperationRelease(ctx context.Context, release OperationRelease) error {
	if release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var acc Access
		var expiry time.Time
		var key personalKeyProof
		var oauth remoteMCPSiteProof
		var err error
		if release.operation == "saveEditorialSEO" || release.operation == "setArticleSEOFocus" {
			current, deadline, e := s.lockSEOWrite(ctx, tx, release.authority, release.operation, release.content, false)
			err = e
			expiry = deadline
			acc = current.access
			key = current.key
			oauth = current.oauth
			if err == nil && (current.typ != release.typ || current.locale != release.locale || current.seoWriteSchema != release.seoWriteSchema) {
				return ErrEditorialCredentials
			}
		} else if release.operation == "listEditorialSEODrafts" || release.operation == "getSEOOverview" || release.operation == "getArticleSEOFocus" {
			current, deadline, e := s.fenceSEORead(ctx, tx, release)
			err = e
			expiry = deadline
			acc = current.access
			key = current.key
			oauth = current.oauth
		} else if release.operation == "listTranslations" {
			current, deadline, e := s.lockTranslationRead(ctx, tx, release.authority, release.content)
			err = e
			expiry = deadline
			acc = current.Release.access
			key = current.Release.key
			oauth = current.Release.oauth
			if err == nil && (current.Release.typ != release.typ || current.Release.locale != release.locale) {
				return ErrEditorialCredentials
			}
		} else if release.operation == htmlConversion {
			acc, expiry, key, oauth, err = s.lockHTMLConversion(ctx, tx, release.authority)
		} else if release.content != uuid.Nil {
			current, deadline, e := s.lockDiscussionOperation(ctx, tx, release.authority, release.operation, release.content, false)
			err = e
			expiry = deadline
			acc = current.access
			key = current.key
			oauth = current.oauth
			if err == nil && (current.typ != release.typ || current.locale != release.locale) {
				return ErrEditorialCredentials
			}
		} else if definition, ok := machineops.Lookup(release.operation); ok && definition.Domain == "content" && definition.ScopeKind == "editorial" {
			acc, expiry, key, oauth, err = s.lockContentCollection(ctx, tx, release.authority, release.operation)
		} else {
			acc, expiry, key, oauth, err = s.lockSiteOperation(ctx, tx, release.authority, release.operation)
		}
		if err != nil {
			return err
		}
		if !acc.Equal(release.access) || key != release.key || oauth != release.oauth {
			return ErrEditorialCredentials
		}
		if err := s.siteOperationEvent(ctx, tx, release, "release_authorized", "authorized"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

func (s *Store) NoteOperationRelease(ctx context.Context, release OperationRelease) error {
	if release.store != s {
		return ErrInvalid
	}
	if release.key.id == uuid.Nil {
		return nil
	}
	return s.RecordPersonalKeyUse(ctx, EditorialRelease{store: s, authority: EditorialAuthority(release.authority), key: release.key})
}
func (release OperationRelease) Committed() bool { return release.committed }

// ActorID returns the identity proven by this operation release, including OAuth grants.
func (release OperationRelease) ActorID() uuid.UUID {
	if release.store == nil {
		return uuid.Nil
	}
	if release.oauth.grant.id != uuid.Nil {
		return release.oauth.grant.actor
	}
	return release.authority.ActorID
}

// CanEditSEOSession reports a desk session that may manage SEO, such as redirects,
// in the given garden.
func (release OperationRelease) CanEditSEOSession(gardenID uuid.UUID) bool {
	return release.store != nil && release.authority.Kind == EditorialSession && release.access.Place(CapSEO, PlaceIn(gardenID))
}

type OperationAnalyticsSettingsResult struct {
	Setting  AnalyticsSetting
	Conflict bool
	Release  OperationRelease
}

func (s *Store) WriteOperationAnalyticsSettings(ctx context.Context, a OperationAuthority, expected int64, input AnalyticsSetting) (OperationAnalyticsSettingsResult, error) {
	if expected < 0 || expected == math.MaxInt64 {
		return OperationAnalyticsSettingsResult{}, ErrInvalid
	}
	var result OperationAnalyticsSettingsResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		acc, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "setAnalyticsSettings")
		if err != nil {
			return err
		}
		release := OperationRelease{store: s, authority: a, operation: "setAnalyticsSettings", access: acc, key: key, oauth: oauth, correlation: uuid.New()}
		setting, err := s.setAnalyticsSettingTx(ctx, tx, a.SiteID, expected, input)
		if errors.Is(err, ErrConflict) {
			current, readErr := s.analyticsSetting(ctx, tx, a.SiteID)
			if readErr != nil {
				return readErr
			}
			result = OperationAnalyticsSettingsResult{Setting: AnalyticsSetting{Version: current.Version}, Conflict: true, Release: release}
			if !s.now().Before(expiry) {
				return ErrEditorialCredentials
			}
			return nil
		}
		if err != nil {
			return err
		}
		release.committed = true
		if err := s.siteOperationEvent(ctx, tx, release, "operation_committed", "committed"); err != nil {
			return err
		}
		if err := s.provisionPoint("site-operation:settings-before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		result = OperationAnalyticsSettingsResult{Setting: setting, Release: release}
		return nil
	})
	if err != nil {
		return OperationAnalyticsSettingsResult{}, err
	}
	return result, nil
}
