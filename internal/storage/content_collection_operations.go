package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/machineops"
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
	if !grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) {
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
		result = ContentCollection{Scope: EditorialScope{SiteID: a.SiteID, Locale: grant.Locale, ContentID: grant.ObjectID, FieldRole: grant.Role}, ActorID: a.ActorID, CanPublish: grant.Allows("content.publish", grant.Locale, grant.ObjectID)}
		if a.Kind == EditorialOAuth {
			result.ActorID = oauth.grant.actor
		}
		if key.id != uuid.Nil {
			if key.policy.locale != "" {
				if result.Scope.Locale != "" && result.Scope.Locale != key.policy.locale {
					result.Empty = true
				} else {
					result.Scope.Locale = key.policy.locale
				}
			}
			if key.policy.content != uuid.Nil {
				if result.Scope.ContentID != uuid.Nil && result.Scope.ContentID != key.policy.content {
					result.Empty = true
				} else {
					result.Scope.ContentID = key.policy.content
				}
			}
			result.Scope.TypeID = key.policy.typ
		}
		result.CanOperate = grant.Allows("site.operate", "", uuid.Nil) && result.Scope.Locale == "" && result.Scope.ContentID == uuid.Nil && result.Scope.TypeID == uuid.Nil
		if operation == "listTaxonomyTerms" && a.Kind != EditorialSession && (result.Scope.ContentID != uuid.Nil || result.Scope.TypeID != uuid.Nil) {
			return ErrEditorialCredentials
		}
		result.Release = OperationRelease{store: s, authority: a, operation: operation, grant: grant, key: key, oauth: oauth, correlation: uuid.New()}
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
