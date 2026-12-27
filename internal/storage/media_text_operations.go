package storage

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
)

// WriteOperationMediaTexts uses the native locale-specific CAS under the issuing operation authority.
func (s *Store) WriteOperationMediaTexts(ctx context.Context, a OperationAuthority, version uuid.UUID, locale string, expected int64, alt, caption string) (OperationMediaMetadataWriteResult, error) {
	return s.writeMediaMetadata(ctx, a, "setMediaTexts", version, locale, func(tx *sql.Tx, _ uuid.UUID) (OperationMediaMetadataWriteResult, error) {
		data, err := s.setMediaTextsTx(ctx, tx, a.SiteID, version, locale, expected, alt, caption)
		return OperationMediaMetadataWriteResult{Texts: data, Revision: data.Revision}, err
	})
}
