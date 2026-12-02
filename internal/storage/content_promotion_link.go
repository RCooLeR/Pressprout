package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/uuid"
)

type ContentPromotionLink struct {
	SourceSiteID       uuid.UUID             `json:"source_site_id,omitzero"`
	Source             *ContentPackageSource `json:"source,omitempty"`
	SourceContentID    uuid.UUID             `json:"source_content_id"`
	SourceRevision     int64                 `json:"source_revision"`
	ContentID          uuid.UUID             `json:"content_id"`
	ContentVersion     int64                 `json:"content_version"`
	LocalOverridePaths []string              `json:"local_override_paths,omitempty"`
	Detached           bool                  `json:"detached"`
	CanDetach          bool                  `json:"can_detach"`
}

type ContentPromotionDetach struct {
	SiteID, ContentID, ActorID              uuid.UUID
	ExpectedVersion, ExpectedSourceRevision int64
}

func (s *Store) readContentPromotionLink(ctx context.Context, tx *sql.Tx, site, id uuid.UUID, grant UserGrant) (ContentPromotionLink, error) {
	var link ContentPromotionLink
	var source ContentPackageSource
	var locale string
	var typ uuid.UUID
	var paths []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT l.source_kind,l.source_site_id,l.source_content_id,l.source_revision,l.target_content_id,
		c.concurrency_version,c.locale,c.type_id,l.override_paths,l.detached
		FROM content_promotion_links l JOIN content_items c ON c.site_id=l.site_id AND c.content_id=l.target_content_id
		JOIN content_types t ON t.site_id=c.site_id AND t.type_id=c.type_id AND t.provisioning_state='active'
		WHERE l.site_id=? AND l.target_content_id=? AND c.trashed=FALSE`), s.id(site), s.id(id)).
		Scan(&source.Kind, &source.ID, &link.SourceContentID, &link.SourceRevision, &link.ContentID,
			&link.ContentVersion, &locale, &typ, &paths, &link.Detached)
	if errors.Is(err, sql.ErrNoRows) {
		return ContentPromotionLink{}, ErrNotFound
	}
	if err != nil {
		return ContentPromotionLink{}, err
	}
	if !grant.Allows("content.read_draft", locale, id) {
		return ContentPromotionLink{}, ErrPromotionForbidden
	}
	if source.Kind == "site" {
		link.SourceSiteID = source.ID
	} else if source.Kind == "repository" {
		link.Source = &source
	} else {
		return ContentPromotionLink{}, ErrInvalid
	}
	link.CanDetach = !link.Detached && grant.Allows("content.edit", locale, id)
	if link.CanDetach {
		subscribed, err := s.hasSyndicationSubscription(ctx, tx, site, id)
		if err != nil {
			return ContentPromotionLink{}, err
		}
		link.CanDetach = !subscribed
	}
	if err := json.Unmarshal(paths, &link.LocalOverridePaths); err != nil {
		return ContentPromotionLink{}, err
	}
	if len(link.LocalOverridePaths) != 0 {
		fields, err := s.promotionRoleSchema(ctx, tx, site, typ, grant.Role)
		if err != nil {
			return ContentPromotionLink{}, err
		}
		hidden := promotionHiddenPaths(fields, HiddenEditorialFields(fields, grant.Role))
		link.LocalOverridePaths = slices.DeleteFunc(link.LocalOverridePaths, func(path string) bool { return hidden[path] })
	}
	return link, nil
}

func (s *Store) ContentPromotionLink(ctx context.Context, site, actor, id uuid.UUID) (ContentPromotionLink, error) {
	if site == uuid.Nil || actor == uuid.Nil || id == uuid.Nil {
		return ContentPromotionLink{}, ErrInvalid
	}
	var link ContentPromotionLink
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.promotionGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		link, err = s.readContentPromotionLink(ctx, tx, site, id, grant)
		return err
	})
	if err != nil {
		return ContentPromotionLink{}, err
	}
	return link, nil
}

// DetachContentPromotion retains the source receipt and disables further
// automatic attachment to the exact article. The draft and live route stay intact.
func (s *Store) DetachContentPromotion(ctx context.Context, in ContentPromotionDetach) (ContentPromotionLink, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.ContentID == uuid.Nil || in.ExpectedVersion < 1 || in.ExpectedSourceRevision < 1 {
		return ContentPromotionLink{}, ErrInvalid
	}
	var link ContentPromotionLink
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.promotionGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		var source uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind(`SELECT source_content_id FROM content_promotion_links
			WHERE site_id=? AND target_content_id=? FOR UPDATE`), s.id(in.SiteID), s.id(in.ContentID)).Scan(&source)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		t, err := s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID}, true)
		if err != nil {
			return err
		}
		if !grant.Allows("content.edit", t.locale, in.ContentID) {
			return ErrPromotionForbidden
		}
		if subscribed, err := s.hasSyndicationSubscription(ctx, tx, in.SiteID, in.ContentID); err != nil {
			return err
		} else if subscribed {
			return ErrPromotionConflict
		}
		link, err = s.readContentPromotionLink(ctx, tx, in.SiteID, in.ContentID, grant)
		if err != nil {
			return err
		}
		if link.ContentVersion != in.ExpectedVersion || link.SourceRevision != in.ExpectedSourceRevision {
			return ErrPromotionPrecondition
		}
		if link.Detached {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_promotion_links SET detached=TRUE WHERE site_id=? AND target_content_id=?`),
			s.id(in.SiteID), s.id(in.ContentID))
		link.Detached, link.CanDetach = true, false
		return err
	})
	if err != nil {
		return ContentPromotionLink{}, err
	}
	return link, nil
}
