package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// MoveTranslationGroupInput detaches ContentID into a new translation group
// (when TargetGroupID == uuid.Nil) or joins an existing group that has no
// edition in the article's locale.
type MoveTranslationGroupInput struct {
	SiteID          uuid.UUID
	ContentID       uuid.UUID
	TargetGroupID   uuid.UUID
	ActorID         uuid.UUID
	ExpectedVersion int64
	Access          Access
}

// MoveArticleTranslationGroup moves a non-trashed article out of its current
// translation group into a new group or into TargetGroupID, keeping all
// revision history intact.
func (s *Store) MoveArticleTranslationGroup(ctx context.Context, in MoveTranslationGroupInput) (ContentStatus, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil || in.ExpectedVersion < 1 {
		return ContentStatus{}, ErrInvalid
	}
	var status ContentStatus
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var oldGroupID, typeID, gardenID, ownerID uuid.UUID
		var locale string
		var version int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT translation_group_id,type_id,garden_id,owner_id,locale,concurrency_version
			FROM content_items WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE`),
			s.id(in.SiteID), s.id(in.ContentID)).Scan(&oldGroupID, &typeID, &gardenID, &ownerID, &locale, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if version != in.ExpectedVersion {
			return ErrConflict
		}
		if !in.Access.Item(CapContent, TargetFor(gardenID, locale, typeID, ownerID)) {
			return ErrForbidden
		}
		if in.TargetGroupID == oldGroupID {
			status, err = s.contentStatus(ctx, tx, in.SiteID, in.ContentID)
			return err
		}

		// Inspect remaining members in the old group.
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT content_id FROM content_items
			WHERE site_id=? AND translation_group_id=? AND content_id<>? ORDER BY content_id FOR UPDATE`),
			s.id(in.SiteID), s.id(oldGroupID), s.id(in.ContentID))
		if err != nil {
			return err
		}
		var oldRemaining []uuid.UUID
		for rows.Next() {
			var cid uuid.UUID
			if err := rows.Scan(&cid); err != nil {
				rows.Close()
				return err
			}
			oldRemaining = append(oldRemaining, cid)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}

		targetGroupID := in.TargetGroupID
		if targetGroupID == uuid.Nil {
			// Detaching an article that is already alone in its group is a no-op.
			if len(oldRemaining) == 0 {
				status, err = s.contentStatus(ctx, tx, in.SiteID, in.ContentID)
				return err
			}
			targetGroupID, err = s.newID()
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO translation_groups(translation_group_id,site_id,garden_id,type_id,source_content_id) VALUES (?,?,?,?,?)`),
				s.id(targetGroupID), s.id(in.SiteID), s.id(gardenID), s.id(typeID), s.id(in.ContentID)); err != nil {
				return err
			}
		} else {
			// Joining an existing group: verify it exists, matches type & garden,
			// actor can edit it, and has no member in this locale.
			var tgTypeID uuid.UUID
			err := tx.QueryRowContext(ctx, s.bind(`SELECT type_id FROM translation_groups WHERE site_id=? AND translation_group_id=? FOR UPDATE`),
				s.id(in.SiteID), s.id(targetGroupID)).Scan(&tgTypeID)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if tgTypeID != typeID {
				return fmt.Errorf("%w: target translation group belongs to a different content type", ErrInvalid)
			}
			trows, err := tx.QueryContext(ctx, s.bind(`SELECT content_id,garden_id,locale,owner_id,trashed FROM content_items
				WHERE site_id=? AND translation_group_id=? ORDER BY content_id FOR UPDATE`),
				s.id(in.SiteID), s.id(targetGroupID))
			if err != nil {
				return err
			}
			memberCount := 0
			canEditTarget := false
			for trows.Next() {
				var cid, mGarden, mOwner uuid.UUID
				var mLocale string
				var mTrashed bool
				if err := trows.Scan(&cid, &mGarden, &mLocale, &mOwner, &mTrashed); err != nil {
					trows.Close()
					return err
				}
				memberCount++
				if mGarden != gardenID {
					trows.Close()
					return fmt.Errorf("%w: target translation group belongs to another garden", ErrConflict)
				}
				if mLocale == locale {
					trows.Close()
					return fmt.Errorf("%w: target translation group already has an edition in locale %s", ErrConflict, locale)
				}
				if !mTrashed && in.Access.Item(CapContent, TargetFor(mGarden, mLocale, typeID, mOwner)) {
					canEditTarget = true
				}
			}
			if err := trows.Close(); err != nil {
				return err
			}
			if err := trows.Err(); err != nil {
				return err
			}
			if memberCount == 0 {
				return ErrNotFound
			}
			if !canEditTarget {
				return ErrForbidden
			}
			// If moving leaves the old group empty, refuse if a site section is anchored on it.
			if len(oldRemaining) == 0 {
				var anchored bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_sections WHERE site_id=? AND root_group_id=?)`),
					s.id(in.SiteID), s.id(oldGroupID)).Scan(&anchored); err != nil {
					return err
				}
				if anchored {
					return fmt.Errorf("%w: remove the site section anchored on this page before joining another translation group", ErrConflict)
				}
				var inTree bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM page_tree WHERE site_id=? AND translation_group_id=?)`),
					s.id(in.SiteID), s.id(oldGroupID)).Scan(&inTree); err != nil {
					return err
				}
				if inTree && !in.Access.Place(CapContent, PlaceIn(gardenID)) {
					return ErrForbidden
				}
				if inTree {
					if err := s.lockPageTree(ctx, tx, in.SiteID, -1); err != nil {
						return err
					}
					if _, err := s.detachPageTreeNode(ctx, tx, in.SiteID, oldGroupID); err != nil {
						return err
					}
					if _, err := s.advancePageTree(ctx, tx, in.SiteID); err != nil {
						return err
					}
				}
			}
		}

		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE content_items SET translation_group_id=?,concurrency_version=concurrency_version+1
			WHERE site_id=? AND content_id=?`), s.id(targetGroupID), s.id(in.SiteID), s.id(in.ContentID)); err != nil {
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}

		// Keep old translation_groups.source_content_id pointing to a remaining member,
		// or carry over shared_field_editions and delete the emptied translation_groups row.
		if len(oldRemaining) > 0 {
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE translation_groups SET source_content_id=?
				WHERE site_id=? AND translation_group_id=? AND source_content_id=?`),
				s.id(oldRemaining[0]), s.id(in.SiteID), s.id(oldGroupID), s.id(in.ContentID)); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE shared_field_editions SET translation_group_id=?
				WHERE site_id=? AND translation_group_id=? AND type_id=?`),
				s.id(targetGroupID), s.id(in.SiteID), s.id(oldGroupID), s.id(typeID)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM translation_groups
				WHERE site_id=? AND translation_group_id=?`), s.id(in.SiteID), s.id(oldGroupID)); err != nil {
				return err
			}
		}
		if err := s.advanceDependency(ctx, tx, in.SiteID, "alternates", oldGroupID.String()); err != nil {
			return err
		}
		if err := s.advanceDependency(ctx, tx, in.SiteID, "alternates", targetGroupID.String()); err != nil {
			return err
		}

		status, err = s.contentStatus(ctx, tx, in.SiteID, in.ContentID)
		return err
	})
	if err != nil {
		return ContentStatus{}, err
	}
	return status, nil
}
