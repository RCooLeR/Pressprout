package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// A pin belongs to one localized Post revision. Validate the exact registered
// type on every write path, including imports, translations and restorations.
// Ordinary articles need no registry lookup beyond their existing validation.
func (s *Store) postSticky(ctx context.Context, tx *sql.Tx, site, typeID uuid.UUID, body json.RawMessage) (bool, error) {
	sticky, err := content.ArticleSticky(body)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if !sticky {
		return false, nil
	}
	var namespace, key string
	err = tx.QueryRowContext(ctx, s.bind("SELECT namespace,api_key FROM content_types WHERE site_id=? AND type_id=?"),
		s.id(site), s.id(typeID)).Scan(&namespace, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if namespace != "core" || key != "post" {
		return false, fmt.Errorf("%w: only core Posts can be pinned", ErrInvalid)
	}
	return true, nil
}
