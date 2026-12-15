package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/mp4"
)

// SelectedMediaReplacement identifies the precise usage seen in the report.
// Reading its impact never advances a draft, publication, schedule or grant.
type SelectedMediaReplacement struct {
	Stage         string    `json:"scope"`
	TargetID      uuid.UUID `json:"target_id"`
	Revision      int64     `json:"source_revision"`
	Ordinal       int       `json:"ordinal"`
	ReplacementID uuid.UUID `json:"replacement_id"`
}

// PreviewSelectedMedia reads visibility, immutable occurrence metadata and
// current rendition approvals from the same database snapshot. A publisher
// can therefore inspect the live edition after an editor has changed a draft.
func (s *Store) PreviewSelectedMedia(ctx context.Context, scope EditorialScope, article uuid.UUID, in SelectedMediaReplacement) (ReferenceImpact, error) {
	var impact ReferenceImpact
	selected := referenceUsageSelection(in.Stage)
	if scope.SiteID == uuid.Nil || article == uuid.Nil || selected == "" || in.TargetID == uuid.Nil || in.ReplacementID == uuid.Nil ||
		in.TargetID == in.ReplacementID || in.Revision < 1 || in.Ordinal < 0 || in.Ordinal > MaxFieldValues+2001 {
		return impact, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return impact, err
	}
	defer tx.Rollback()
	if err = s.checkReferenceUsageReady(ctx, tx, scope.SiteID); err != nil {
		return impact, err
	}
	filter, grants := s.referenceUsageVisibility(scope, selected)
	q := `SELECT u.occurrence_path, i.locale, i.type_id, v.display_name, v.detected_type
		FROM revision_reference_uses u JOIN content_items i ON i.site_id=u.site_id AND i.content_id=u.content_id
		JOIN private_file_versions source_file ON source_file.site_id=u.site_id AND source_file.version_id=u.target_id AND source_file.editorial=TRUE
		JOIN private_file_versions v ON v.site_id=u.site_id AND v.version_id=? AND v.editorial=TRUE
		WHERE u.site_id=? AND u.target_kind='media' AND u.target_id=? AND u.content_id=? AND u.revision=? AND u.ordinal=?` + filter
	args := []any{s.id(in.ReplacementID), s.id(scope.SiteID), s.id(in.TargetID), s.id(article), in.Revision, in.Ordinal}
	var locale, mediaType string
	var typeID uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind(q), append(args, grants...)...).Scan(&impact.Location, &locale, &typeID, &impact.ReplacementName, &mediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return ReferenceImpact{}, ErrNotFound
	}
	if err != nil {
		return ReferenceImpact{}, err
	}

	impact.Section = referenceSectionOrigin(impact.Location)
	switch {
	case impact.Location == "featured":
		impact.RenditionKind = "featured"
	case strings.HasPrefix(impact.Location, "fields/"):
		// A file field can accept any shared version. An image or video field
		// requires its own type, and public gallery occurrences use the inline rendition.
		kind, gallery, err := s.mediaOccurrenceField(ctx, tx, article, typeID, in, impact.Location)
		if err != nil {
			return ReferenceImpact{}, err
		}
		if kind == "image" && !strings.HasPrefix(mediaType, "image/") || kind == "video" && mediaType != mp4.MediaType {
			return ReferenceImpact{}, ErrMediaReferenceUnavailable
		}
		if gallery {
			impact.RenditionKind = "gallery"
		}
	case strings.HasPrefix(impact.Location, "design/"):
		// A background image uses the inline rendition and has no text of its own.
		var body []byte
		if err := tx.QueryRowContext(ctx, s.bind("SELECT body FROM article_revisions WHERE content_id=? AND type_id=? AND revision=?"),
			s.id(article), s.id(typeID), in.Revision).Scan(&body); err != nil {
			return ReferenceImpact{}, err
		}
		if content.DesignImages(content.ReadDesign(body))[strings.TrimPrefix(impact.Location, "design/")] != in.TargetID {
			return ReferenceImpact{}, ErrNotFound
		}
		if !strings.HasPrefix(mediaType, "image/") {
			return ReferenceImpact{}, ErrMediaReferenceUnavailable
		}
		impact.RenditionKind, impact.Decorative = "inline", true
	default:
		// The visible article can pin an older approved section. Read the
		// indexed pin rather than following that section's current draft.
		blockID := strings.TrimPrefix(impact.Location, "blocks/")
		var body []byte
		if origin := impact.Section; origin != nil {
			body, err = s.sectionBody(ctx, tx, sectionRead{site: scope.SiteID, locale: locale, includeRetired: true, allow: sectionPermission(&scope, scope.SiteID, locale)},
				content.SectionPin{SectionID: origin.ContentID, Revision: origin.Revision})
			blockID = origin.BlockID.String()
		} else {
			err = tx.QueryRowContext(ctx, s.bind("SELECT body FROM article_revisions WHERE content_id=? AND type_id=? AND revision=?"),
				s.id(article), s.id(typeID), in.Revision).Scan(&body)
		}
		if err != nil {
			return ReferenceImpact{}, err
		}
		for _, b := range content.PublicBlocks(body) {
			if b.ID == blockID && b.ImageVersionID == in.TargetID {
				impact.RenditionKind, impact.Alt, impact.Caption, impact.Decorative = "inline", b.Alt, b.Caption, b.Decorative
				break
			}
		}
		if impact.RenditionKind == "" {
			return ReferenceImpact{}, ErrNotFound
		}
	}
	if impact.RenditionKind != "" {
		if !strings.HasPrefix(mediaType, "image/") {
			return ReferenceImpact{}, ErrMediaReferenceUnavailable
		}
		impact.OriginalWidth, impact.OriginalHeight, err = s.referenceRenditionSize(ctx, tx, scope.SiteID, in.TargetID, impact.RenditionKind)
		if err != nil {
			return ReferenceImpact{}, err
		}
		impact.RenditionWidth, impact.RenditionHeight, err = s.referenceRenditionSize(ctx, tx, scope.SiteID, in.ReplacementID, impact.RenditionKind)
		if err != nil {
			return ReferenceImpact{}, err
		}
	}
	return impact, tx.Commit()
}

func (s *Store) mediaOccurrenceField(ctx context.Context, tx *sql.Tx, article, typeID uuid.UUID, in SelectedMediaReplacement, location string) (string, bool, error) {
	var schemaVersion int64
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind("SELECT schema_version,fields FROM article_revisions WHERE content_id=? AND type_id=? AND revision=?"),
		s.id(article), s.id(typeID), in.Revision).Scan(&schemaVersion, &raw)
	if err != nil {
		return "", false, err
	}
	fields, err := s.retainedSchema(ctx, tx, typeID, schemaVersion)
	if err != nil {
		return "", false, err
	}
	values, err := decodeFieldValues(raw)
	if err != nil {
		return "", false, err
	}
	return mediaFieldPlacement(fields, values, in.TargetID, location)
}

// The immutable value ID identifies one gallery row even when the same
// media version appears several times in the same repeatable field.
func mediaFieldPlacement(fields []FieldDefinition, values []FieldValue, source uuid.UUID, location string) (string, bool, error) {
	id, err := uuid.Parse(location[strings.LastIndexByte(location, '/')+1:])
	if err != nil {
		return "", false, ErrNotFound
	}
	for _, value := range values {
		if value.ID != id || value.Reference == nil || *value.Reference != source {
			continue
		}
		for _, f := range fields {
			if f.ID == value.FieldID && (f.ReferenceEditor == "file" || f.ReferenceEditor == "image" || f.ReferenceEditor == "video") {
				return f.ReferenceEditor, publicGalleryFieldIDs(fields)[f.ID], nil
			}
		}
	}
	return "", false, ErrNotFound
}
