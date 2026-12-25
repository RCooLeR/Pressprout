package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// ContentCollection is server-prepared collection scope, never request input.
// It intersects live owner restrictions with the exact credential selectors.
type ContentCollection struct {
	Scope      EditorialScope
	ActorID    uuid.UUID
	CanPublish bool
	CanOperate bool
	Empty      bool
	Release    OperationRelease
}

func (s *Store) lockContentCollection(ctx context.Context, tx *sql.Tx, a OperationAuthority, operation string) (UserGrant, time.Time, personalKeyProof, remoteMCPSiteProof, error) {
	definition, ok := machineops.Lookup(operation)
	if !ok || definition.Domain != "content" || definition.ScopeKind != "editorial" || definition.BindingKind != "per_call" {
		return UserGrant{}, time.Time{}, personalKeyProof{}, remoteMCPSiteProof{}, ErrEditorialCredentials
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, operation)
	if err != nil {
		return grant, expiry, key, oauth, err
	}
	if !grant.Access().Anywhere(CapReadDraft) {
		return grant, expiry, key, oauth, ErrForbidden
	}
	return grant, expiry, key, oauth, nil
}
func (s *Store) PrepareContentCollection(ctx context.Context, a OperationAuthority, operation string) (ContentCollection, error) {
	var result ContentCollection
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockContentCollection(ctx, tx, a, operation)
		if err != nil {
			return err
		}
		acc := grant.Access()
		reach := acc.Reach(CapReadDraft)
		if key.id != uuid.Nil {
			reach = reach.Narrow(key.policy.locale)
		}
		result = ContentCollection{
			Scope:      EditorialScope{SiteID: a.SiteID, Reach: reach},
			ActorID:    a.ActorID,
			CanPublish: acc.Anywhere(CapPublish),
			Empty:      reach.Empty(),
		}
		if a.Kind == EditorialOAuth {
			result.ActorID = oauth.grant.actor
		}
		result.CanOperate = acc.Site(CapTaxonomy) && reach.all && result.Scope.ContentID == uuid.Nil
		if operation == "listTaxonomyTerms" && a.Kind != EditorialSession && result.Scope.ContentID != uuid.Nil {
			return ErrEditorialCredentials
		}
		result.Release = OperationRelease{store: s, authority: a, operation: operation, access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
		if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return ContentCollection{}, err
	}
	return result, nil
}
