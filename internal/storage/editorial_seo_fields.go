package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
)

// ErrSEOFieldsForbidden refuses a draft body that changes its SEO fields for an account or key
// without the seo capability: whoever edits SEO edits all SEO fields, and nobody else edits them.
var ErrSEOFieldsForbidden = fmt.Errorf("%w: changing SEO fields needs the seo capability", ErrForbidden)

// editsSEO reports whether the grant, and the personal key when one is used, hold seo in locale.
func editsSEO(acc Access, key personalKeyProof, locale string) bool {
	return acc.Item(CapSEO, Target{Locale: locale}) && (key.id == uuid.Nil || key.policy.capabilities.holds("seo"))
}

// requireSEOFields refuses a body whose SEO fields differ from previous, the stored draft body or
// nil for a new draft. The comparison reads both bodies the way publication does, so a reordered
// or reformatted but equal SEO object is not a change.
func requireSEOFields(previous, next []byte) error {
	before, err := json.Marshal(content.ReadSEO(previous))
	if err != nil {
		return err
	}
	after, err := json.Marshal(content.ReadSEO(next))
	if err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		return ErrSEOFieldsForbidden
	}
	return nil
}

// draftBody reads the body of the item's current draft revision inside the save transaction.
func (s *Store) draftBody(ctx context.Context, tx *sql.Tx, status ContentStatus) ([]byte, error) {
	if status.DraftRevision < 1 {
		return nil, nil
	}
	var body []byte
	err := tx.QueryRowContext(ctx, s.bind("SELECT body FROM article_revisions WHERE content_id=? AND type_id=? AND revision=?"),
		s.id(status.ContentID), s.id(status.TypeID), status.DraftRevision).Scan(&body)
	return body, err
}
