package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

// htmlConversion turns an HTML fragment into a native document. It reads no
// article and saves nothing, so only the operation's capability counts and a
// credential language does not narrow it. The draft creation or save that
// stores the result applies its own language, type and reference checks.
const htmlConversion = "convertHTMLFragment"

func (s *Store) lockHTMLConversion(ctx context.Context, tx *sql.Tx, a OperationAuthority) (UserGrant, time.Time, personalKeyProof, remoteMCPSiteProof, error) {
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, htmlConversion)
	if err == nil && !AllowsOperation(grant, htmlConversion) {
		err = ErrForbidden
	}
	return grant, expiry, key, oauth, err
}

// CheckHTMLConversion authorizes before a transport reads a request of several
// megabytes, without recording a prepared operation.
func (s *Store) CheckHTMLConversion(ctx context.Context, a OperationAuthority) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		_, expiry, _, _, err := s.lockHTMLConversion(ctx, tx, a)
		if err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

// PrepareHTMLConversion pins the credential that FenceOperationRelease checks
// again before the converted document is released.
func (s *Store) PrepareHTMLConversion(ctx context.Context, a OperationAuthority) (OperationRelease, error) {
	var release OperationRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockHTMLConversion(ctx, tx, a)
		if err != nil {
			return err
		}
		release = OperationRelease{store: s, authority: a, operation: htmlConversion, access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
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

// PlacesPrivateImages reports whether a conversion may map private image
// versions: only a desk session whose account edits content in every
// language. Keys and agents map editor-shared images only, the ones draft
// creation lets them select.
func (release OperationRelease) PlacesPrivateImages() bool {
	return release.store != nil && release.authority.Kind == EditorialSession && release.access.Site(CapContent)
}
