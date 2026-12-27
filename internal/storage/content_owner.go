package storage

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
)

var ErrTransferPendingReview = fmt.Errorf("%w: current draft has a pending review", ErrConflict)
var ErrAlreadyOwner = fmt.Errorf("%w: already the owner", ErrConflict)

type TransferOwnerInput struct {
	PublicationChange
	OwnerID uuid.UUID `json:"owner_id"`
}

// TransferOwner changes the library owner without rewriting revision credits or publication state.
func (s *Store) TransferOwner(ctx context.Context, in TransferOwnerInput) error {
	if in.OwnerID == uuid.Nil || in.ActorID == uuid.Nil || in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ExpectedVersion < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireUserAdministrator(ctx, tx, in.SiteID, in.ActorID); err != nil {
			return err
		}
		grant, err := s.lockSiteUserGrant(ctx, tx, in.SiteID, in.OwnerID)
		if err != nil {
			return err
		}
		item, err := s.lockPublication(ctx, tx, in.PublicationChange)
		if err != nil {
			return err
		}
		if !grant.Access().WithUser(in.OwnerID).Item(CapContent, TargetFor(item.gardenID, item.locale, item.typeID, in.OwnerID)) {
			return ErrForbidden
		}
		previous, err := s.editorialReviewOwner(ctx, tx, in.SiteID, in.ContentID)
		if err != nil {
			return err
		}
		if previous == in.OwnerID {
			return ErrAlreadyOwner
		}
		// Review submission and decisions lock this same article. Changing the
		// excluded owner during a pending review could let them approve it.
		var pending int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM editorial_reviews
            WHERE site_id=? AND content_id=? AND revision=? AND state='pending'`),
			s.id(in.SiteID), s.id(in.ContentID), item.draftRevision).Scan(&pending); err != nil {
			return err
		}
		if pending != 0 {
			return ErrTransferPendingReview
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE content_items SET owner_id=?,concurrency_version=concurrency_version+1
            WHERE site_id=? AND content_id=?`), s.id(in.OwnerID), s.id(in.SiteID), s.id(in.ContentID)); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, in.SiteID, in.ActorID, "account.content_transferred", in.OwnerID, "", map[string]any{
			"content_id": in.ContentID, "previous_owner_id": previous, "version": in.ExpectedVersion + 1,
		})
	})
}
