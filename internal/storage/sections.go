package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const sectionTypeKey = "reusable-section"

// SectionTypeID reserves a portable site-specific content type for fragments.
func SectionTypeID(site uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(site, []byte("core/reusable-section"))
}

func (s *Store) EnableReusableSections(ctx context.Context, site uuid.UUID) error {
	if site == uuid.Nil {
		return ErrInvalid
	}
	return s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: SectionTypeID(site), Namespace: "core",
		Key: sectionTypeKey, Label: "Reusable section"})
}

type SectionChoice struct {
	ContentID  uuid.UUID `json:"content_id"`
	Revision   int64     `json:"revision"`
	Title      string    `json:"title"`
	Locale     string    `json:"locale"`
	GardenID   uuid.UUID `json:"garden_id,omitzero"`
	AllGardens bool      `json:"all_gardens,omitempty"`
	Approved   bool      `json:"approved"`
	// Keep pagination by content ID even when the chooser offers two revisions.
	LatestApproved *ApprovedSectionRevision `json:"latest_approved,omitempty"`
}

type ApprovedSectionRevision struct {
	Revision int64  `json:"revision"`
	Title    string `json:"title"`
}

type sectionRead struct {
	site           uuid.UUID
	gardenID       uuid.UUID
	locale         string
	approveOnly    bool
	includeRetired bool
	allow          func(uuid.UUID) bool
}

func (s *Store) sectionBody(ctx context.Context, q rowQueryer, sel sectionRead, pin content.SectionPin) (json.RawMessage, error) {
	if sel.allow != nil && !sel.allow(pin.SectionID) {
		return nil, ErrNotFound
	}
	query := `SELECT a.body FROM content_items i JOIN article_revisions a
		ON a.content_id=i.content_id AND a.type_id=i.type_id
		WHERE i.site_id=? AND i.content_id=? AND i.type_id=? AND i.locale=? AND a.revision=?`
	args := []any{s.id(sel.site), s.id(pin.SectionID), s.id(SectionTypeID(sel.site)), sel.locale, pin.Revision}
	if !sel.includeRetired {
		query += ` AND i.trashed=FALSE AND EXISTS (SELECT 1 FROM content_types t
			WHERE t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active')`
		if sel.gardenID != uuid.Nil {
			query += ` AND (i.garden_id=? OR EXISTS (SELECT 1 FROM section_public_approvals sp
				WHERE sp.site_id=i.site_id AND sp.content_id=i.content_id AND sp.revision=a.revision AND sp.all_gardens=TRUE))`
			args = append(args, s.id(sel.gardenID))
		}
	}
	if sel.approveOnly {
		query += ` AND EXISTS (SELECT 1 FROM section_public_approvals p
			WHERE p.site_id=i.site_id AND p.content_id=i.content_id AND p.revision=a.revision)`
	}
	var raw []byte
	started := time.Now()
	err := q.QueryRowContext(ctx, s.bind(query), args...).Scan(&raw)
	diagnostics.SQL(ctx, "section_pinned_revision", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return raw, err
}

func (s *Store) expandSections(ctx context.Context, q rowQueryer, sel sectionRead, source uuid.UUID, raw json.RawMessage) (json.RawMessage, error) {
	return content.ExpandSections(raw, source, uuid.Nil, func(pin content.SectionPin) (json.RawMessage, error) {
		return s.sectionBody(ctx, q, sel, pin)
	})
}

func sectionPermission(scope *EditorialScope, site uuid.UUID, locale string) func(uuid.UUID) bool {
	return func(id uuid.UUID) bool {
		return scope == nil || (scope.SiteID == site && scope.effectiveReach().covers(locale) &&
			(scope.ContentID == uuid.Nil || scope.ContentID == id))
	}
}

func (s *Store) validateDraftSections(ctx context.Context, q rowQueryer, site, gardenID, item, typeID uuid.UUID, locale string, revision int64, raw json.RawMessage, scope *EditorialScope) ([]content.SectionImageUse, error) {
	if typeID == SectionTypeID(site) {
		if err := content.ValidateSectionBody(raw); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	pins, err := content.SectionPinBlocks(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid, inaccessible, retired, or cyclic reusable section", ErrInvalid)
	}
	if len(pins) == 0 {
		return nil, nil
	}
	var retained map[uuid.UUID]content.SectionPin
	if revision != 0 {
		var previous []byte
		if err := q.QueryRowContext(ctx, s.bind("SELECT body FROM article_revisions WHERE content_id=? AND type_id=? AND revision=?"),
			s.id(item), s.id(typeID), revision).Scan(&previous); err != nil {
			return nil, err
		}
		retained, err = content.SectionPinBlocks(previous)
		if err != nil {
			return nil, fmt.Errorf("%w: previous draft has invalid section pins", ErrInvalid)
		}
	}
	var images []content.SectionImageUse
	_, err = content.ExpandSectionsRetaining(raw, item, uuid.Nil, retained, func(use content.SectionImageUse) {
		images = append(images, use)
	}, func(pin content.SectionPin, keep bool) (json.RawMessage, error) {
		sel := sectionRead{site: site, gardenID: gardenID, locale: locale, includeRetired: keep}
		if !keep {
			sel.allow = sectionPermission(scope, site, locale)
		}
		return s.sectionBody(ctx, q, sel, pin)
	})
	return images, sectionEditorialError(err, "invalid, inaccessible, retired, or cyclic reusable section")
}

// Inspect historical pins only. A documented purge leaves an incomplete
// expansion. Never use this result to render or validate a new draft.
func (s *Store) historicalSectionImages(ctx context.Context, q rowQueryer, site, item uuid.UUID, locale string, raw json.RawMessage) ([]content.SectionImageUse, bool, error) {
	purged := false
	var images []content.SectionImageUse
	_, err := content.ExpandSectionsRetaining(raw, item, uuid.Nil, nil, func(use content.SectionImageUse) {
		images = append(images, use)
	}, func(pin content.SectionPin, _ bool) (json.RawMessage, error) {
		body, err := s.sectionBody(ctx, q, sectionRead{site: site, locale: locale, includeRetired: true}, pin)
		if !errors.Is(err, ErrNotFound) {
			return body, err
		}
		var recorded bool
		if err := q.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1 FROM content_purges WHERE site_id=? AND content_id=? AND type_id=? AND locale=?)"),
			s.id(site), s.id(pin.SectionID), s.id(SectionTypeID(site)), locale).Scan(&recorded); err != nil {
			return nil, err
		}
		if !recorded {
			return nil, ErrNotFound
		}
		purged = true
		return json.RawMessage("[]"), nil
	})
	return images, purged, err
}

// QualityDraft is one saved revision with its pinned sections in place, as
// readers get it. Expanded blocks keep the same IDs while their pin stays in
// the article, including when the pin moves to another section revision.
type QualityDraft struct {
	Body json.RawMessage
	// Pins whose content could not be read. Their findings stay unknown.
	UncheckedSections int
}

// QualityDraft reads the exact revision a quality check covers. The scope names
// the article's own language, which its sections share. Retired sections still
// reach readers through existing pins, so they are checked too.
func (s *Store) QualityDraft(ctx context.Context, scope EditorialScope, id uuid.UUID, revision int64) (QualityDraft, error) {
	if scope.Locale == "" {
		return QualityDraft{}, ErrInvalid
	}
	snapshot, err := s.EditorialRevision(ctx, scope, id, revision)
	if err != nil {
		return QualityDraft{}, err
	}
	draft := QualityDraft{}
	draft.Body, err = content.ExpandSections(snapshot.Body, id, uuid.Nil, func(pin content.SectionPin) (json.RawMessage, error) {
		body, err := s.sectionBody(ctx, s.db, sectionRead{site: scope.SiteID, locale: scope.Locale, includeRetired: true}, pin)
		if errors.Is(err, ErrNotFound) {
			draft.UncheckedSections++
			return json.RawMessage("[]"), nil
		}
		return body, err
	})
	if errors.Is(err, content.ErrInvalidSection) {
		// The article's own blocks can still be checked.
		pins, _ := content.SectionPinBlocks(snapshot.Body)
		return QualityDraft{Body: snapshot.Body, UncheckedSections: max(1, len(pins))}, nil
	}
	return draft, err
}

func sectionEditorialError(err error, message string) error {
	if errors.Is(err, content.ErrInvalidSection) || errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: %s", ErrInvalid, message)
	}
	return err
}

// EditorialSections lists current choices visible in one editorial locale.
func (s *Store) EditorialSections(ctx context.Context, scope EditorialScope, locale string, after uuid.UUID, limit int) ([]SectionChoice, error) {
	locale, err := CanonicalLocale(locale)
	if err != nil || scope.SiteID == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	result := make([]SectionChoice, 0, limit)
	reach := scope.effectiveReach()
	if !reach.covers(locale) {
		return result, nil
	}
	query := `SELECT i.content_id,a.revision,a.title,i.locale,i.garden_id,
		approved.revision,approved.title,
		COALESCE((SELECT p.all_gardens FROM section_public_approvals p
			WHERE p.site_id=i.site_id AND p.content_id=i.content_id AND p.revision=approved.revision), FALSE)
		FROM content_items i JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id AND a.revision=i.draft_revision
		LEFT JOIN article_revisions approved ON approved.content_id=i.content_id AND approved.type_id=i.type_id
			AND approved.revision=(SELECT MAX(p.revision) FROM section_public_approvals p
				WHERE p.site_id=i.site_id AND p.content_id=i.content_id)
		JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
		WHERE i.site_id=? AND i.type_id=? AND i.locale=? AND i.trashed=FALSE AND i.content_id>?`
	args := []any{s.id(scope.SiteID), s.id(SectionTypeID(scope.SiteID)), locale, s.id(after)}
	if scope.GardenID != uuid.Nil {
		query += ` AND (i.garden_id=? OR EXISTS (SELECT 1 FROM section_public_approvals p
			WHERE p.site_id=i.site_id AND p.content_id=i.content_id AND p.all_gardens=TRUE))`
		args = append(args, s.id(scope.GardenID))
	} else if allGardens, gardens := reach.gardenFilter(); !allGardens {
		if len(gardens) == 0 {
			return result, nil
		}
		query += ` AND (i.garden_id IN (` + placeholders(len(gardens)) + `) OR EXISTS (SELECT 1 FROM section_public_approvals p
			WHERE p.site_id=i.site_id AND p.content_id=i.content_id AND p.all_gardens=TRUE))`
		for _, gid := range gardens {
			args = append(args, s.id(gid))
		}
	}
	if scope.ContentID != uuid.Nil {
		query += " AND i.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	query += " ORDER BY i.content_id LIMIT ?"
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item SectionChoice
		var revision sql.NullInt64
		var title sql.NullString
		if err := rows.Scan(&item.ContentID, &item.Revision, &item.Title, &item.Locale, &item.GardenID, &revision, &title, &item.AllGardens); err != nil {
			return nil, err
		}
		item.Approved = revision.Valid && revision.Int64 == item.Revision
		if revision.Valid && !item.Approved {
			item.LatestApproved = &ApprovedSectionRevision{Revision: revision.Int64, Title: title.String}
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// CopyReusableSection checks the current editorial scope at every nested pin.
func (s *Store) CopyReusableSection(ctx context.Context, scope EditorialScope, locale string, pin content.SectionPin) (json.RawMessage, error) {
	if scope.SiteID == uuid.Nil || pin.SectionID == uuid.Nil || pin.Revision < 1 {
		return nil, ErrInvalid
	}
	locale, err := CanonicalLocale(locale)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	sel := sectionRead{site: scope.SiteID, locale: locale, allow: sectionPermission(&scope, scope.SiteID, locale)}
	raw, err := s.sectionBody(ctx, tx, sel, pin)
	if err != nil {
		return nil, err
	}
	if err := content.ValidateSectionBody(raw); err != nil {
		return nil, ErrInvalid
	}
	copySeed, err := s.newID()
	if err != nil {
		return nil, err
	}
	body, err := content.ExpandSections(raw, pin.SectionID, copySeed, func(child content.SectionPin) (json.RawMessage, error) {
		return s.sectionBody(ctx, tx, sel, child)
	})
	if err != nil {
		return nil, err
	}
	return body, tx.Commit()
}

// ApproveReusableSection authorizes only the current saved revision to be
// reused publicly within its owning garden. Approvals are immutable so prior
// public pages stay frozen.
func (s *Store) ApproveReusableSection(ctx context.Context, change PublicationChange, revision int64) error {
	return s.ApproveReusableSectionWithScope(ctx, change, revision, false)
}

// ApproveReusableSectionWithScope authorizes the current saved revision of a
// reusable section and sets whether other gardens may pin that approved revision.
// When the revision is already approved, it updates the sharing flag in place.
func (s *Store) ApproveReusableSectionWithScope(ctx context.Context, change PublicationChange, revision int64, allGardens bool) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.lockSiteUserGrant(ctx, tx, change.SiteID, change.ActorID)
		if err != nil {
			return err
		}
		target, err := s.lockPublication(ctx, tx, change)
		if err != nil {
			return err
		}
		if target.typeID != SectionTypeID(change.SiteID) || !grant.Access().Item(CapPublish, Target{GardenID: target.gardenID, Locale: target.locale, TypeID: target.typeID, OwnerID: target.ownerID}) {
			return ErrNotFound
		}
		if revision != target.draftRevision {
			return ErrConflict
		}
		var body []byte
		var reviewBlocked bool
		if err := tx.QueryRowContext(ctx, s.bind("SELECT a.body,"+editorialReviewBlocked+
			" FROM article_revisions a WHERE a.content_id=? AND a.type_id=? AND a.revision=?"),
			s.id(change.SiteID), s.id(change.SiteID), s.id(change.ContentID), s.id(target.typeID), revision).
			Scan(&body, &reviewBlocked); err != nil {
			return err
		}
		if reviewBlocked {
			return ErrReviewRequired
		}
		if err := content.ValidateSectionBody(body); err != nil {
			return ErrInvalid
		}
		if _, err := s.expandSections(ctx, tx, sectionRead{site: change.SiteID, locale: target.locale, approveOnly: true, includeRetired: true}, change.ContentID, body); err != nil {
			return sectionEditorialError(err, "approve all exact nested section revisions first")
		}
		var currentShared bool
		err = tx.QueryRowContext(ctx, s.bind(`SELECT all_gardens FROM section_public_approvals
			WHERE site_id=? AND content_id=? AND revision=?`), s.id(change.SiteID), s.id(change.ContentID), revision).Scan(&currentShared)
		if err == nil {
			if currentShared == allGardens {
				return nil
			}
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE section_public_approvals SET all_gardens=?
				WHERE site_id=? AND content_id=? AND revision=?`), allGardens, s.id(change.SiteID), s.id(change.ContentID), revision)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO section_public_approvals
			(site_id,content_id,revision,publisher_id,approved_at,garden_id,all_gardens) VALUES (?,?,?,?,?,?,?)`),
			s.id(change.SiteID), s.id(change.ContentID), revision, s.id(change.ActorID), s.now().UTC(), s.id(target.gardenID), allGardens)
		return err
	})
}

func (s *Store) ReusableSectionApproved(ctx context.Context, site, item uuid.UUID, revision int64) (bool, error) {
	approved, _, _, err := s.ReusableSectionApprovalStatus(ctx, site, item, revision)
	return approved, err
}

// ReusableSectionApprovalStatus returns whether revision is approved, whether it is
// shared with all gardens, and its owning garden ID when approved.
func (s *Store) ReusableSectionApprovalStatus(ctx context.Context, site, item uuid.UUID, revision int64) (bool, bool, uuid.UUID, error) {
	var allGardens bool
	var gardenID uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT all_gardens,garden_id FROM section_public_approvals
		WHERE site_id=? AND content_id=? AND revision=?`), s.id(site), s.id(item), revision).Scan(&allGardens, &gardenID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, uuid.Nil, nil
	}
	if err != nil {
		return false, false, uuid.Nil, err
	}
	return true, allGardens, gardenID, nil
}
