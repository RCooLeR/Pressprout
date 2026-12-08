package access

import (
	"context"
	"errors"
	"iter"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// ExportAccount reports the authenticated account on this site. Subject
// selection and expiry checks belong to the same storage read as the export.
func (s *Service) ExportAccount(ctx context.Context, siteID uuid.UUID, token string) (storage.AccountExport, error) {
	digest, ok := tokenDigest(token)
	if siteID == uuid.Nil || !ok {
		return storage.AccountExport{}, ErrCredentials
	}
	export, err := s.store.AccountForExport(ctx, siteID, digest, s.now())
	if errors.Is(err, storage.ErrNotFound) {
		return storage.AccountExport{}, ErrCredentials
	}
	return export, err
}

// VisitAccountExport streams the same authenticated snapshot used by ExportAccount.
func (s *Service) VisitAccountExport(ctx context.Context, siteID uuid.UUID, token string,
	visit func(storage.AccountExport, iter.Seq2[storage.AccountDownloadQuotaExport, error]) error) error {
	digest, ok := tokenDigest(token)
	if siteID == uuid.Nil || !ok {
		return ErrCredentials
	}
	err := s.store.VisitAccountExport(ctx, siteID, digest, s.now(), visit)
	if errors.Is(err, storage.ErrNotFound) {
		return ErrCredentials
	}
	return err
}
