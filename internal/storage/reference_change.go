package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

// ReferenceChange names one indexed occurrence in an exact source draft. An
// article reference is eligible only when it is a pinned reusable section.
type ReferenceChange struct {
	Kind            string    `json:"kind"`
	TargetID        uuid.UUID `json:"target_id"`
	SourceRevision  int64     `json:"source_revision"`
	Ordinal         int       `json:"ordinal"`
	ReplacementID   uuid.UUID `json:"replacement_id,omitempty"`
	SectionRevision int64     `json:"section_revision,omitempty"`
}

// ReferenceChangePreview describes the exact draft base and proposed change.
// The same plan is rebuilt on apply and the normal save checks its version.
type ReferenceChangePreview struct {
	ReferenceImpact
	Version         int64         `json:"version"`
	SectionRevision int64         `json:"previous_section_revision,omitempty"`
	OutputStatus    ContentStatus `json:"-"`
}

// ReferenceImpact describes one occurrence. Renditions are approvals for an
// exact placement and version. A missing size means that approval is absent.
type ReferenceImpact struct {
	Location        string                  `json:"location"`
	Alt             string                  `json:"alt,omitempty"`
	Caption         string                  `json:"caption,omitempty"`
	Decorative      bool                    `json:"decorative,omitempty"`
	ReplacementName string                  `json:"replacement_name,omitempty"`
	RenditionKind   string                  `json:"rendition_kind,omitempty"`
	RenditionWidth  int                     `json:"rendition_width,omitempty"`
	RenditionHeight int                     `json:"rendition_height,omitempty"`
	OriginalWidth   int                     `json:"original_rendition_width,omitempty"`
	OriginalHeight  int                     `json:"original_rendition_height,omitempty"`
	Section         *ReferenceSectionOrigin `json:"section,omitempty"`
}

func (s *Store) PlanReferenceChange(ctx context.Context, status ContentStatus, scope EditorialScope, actor uuid.UUID, privateMedia bool, change ReferenceChange, fieldEditRole ...string) (SaveDraftInput, ReferenceChangePreview, error) {
	var in SaveDraftInput
	var preview ReferenceChangePreview
	if scope.SiteID == uuid.Nil || actor == uuid.Nil || change.TargetID == uuid.Nil || change.SourceRevision < 1 ||
		change.Ordinal < 0 || (scope.ContentID != uuid.Nil && scope.ContentID != status.ContentID) ||
		(scope.Locale != "" && scope.Locale != status.Locale) {
		return in, preview, ErrInvalid
	}
	if status.DraftRevision != change.SourceRevision {
		return in, preview, ErrConflict
	}
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT occurrence_path,target_revision FROM revision_reference_uses
		WHERE site_id=? AND target_kind=? AND target_id=? AND content_id=? AND revision=? AND ordinal=?`),
		s.id(scope.SiteID), change.Kind, s.id(change.TargetID), s.id(status.ContentID), change.SourceRevision, change.Ordinal).
		Scan(&preview.Location, &preview.SectionRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return in, preview, ErrNotFound
	}
	if err != nil {
		return in, preview, err
	}
	preview.Version = status.Version
	preview.OutputStatus = status
	preview.Section = referenceSectionOrigin(preview.Location)
	if preview.Section != nil {
		if change.Kind != "media" || scope.ContentID != uuid.Nil {
			return in, preview, ErrNotFound
		}
		owner, err := s.ContentStatus(ctx, scope.SiteID, preview.Section.ContentID)
		if err != nil {
			return in, preview, err
		}
		if owner.Trashed || owner.Locale != status.Locale || owner.TypeID != SectionTypeID(scope.SiteID) {
			return in, preview, ErrNotFound
		}
		if owner.DraftRevision != preview.Section.Revision {
			return in, preview, fmt.Errorf("%w: the section has a newer working revision", ErrConflict)
		}
		preview.OutputStatus = owner
	}
	owner := preview.OutputStatus
	snap, err := s.GetRevision(ctx, owner.ContentID, owner.TypeID, owner.DraftRevision)
	if err != nil {
		return in, preview, err
	}
	in = SaveDraftInput{ContentID: snap.ContentID, TypeID: snap.TypeID, ExpectedVersion: owner.Version, EditorID: actor,
		Title: snap.Title, Slug: snap.Slug, Body: snap.Body, Values: snap.Values, ReferenceScope: &scope, CanSelectPrivateMedia: privateMedia,
		FieldEditRole: scope.FieldRole}
	if len(fieldEditRole) != 0 {
		in.FieldEditRole = fieldEditRole[0]
	}
	if in.FieldEditRole != "" && in.FieldEditRole != "admin" && strings.HasPrefix(preview.Location, "fields/") {
		_, active, _, err := s.draftSchema(ctx, s.db, snap.TypeID, uuid.Nil, 0)
		if err != nil {
			return in, preview, err
		}
		id, err := uuid.Parse(preview.Location[strings.LastIndexByte(preview.Location, '/')+1:])
		if err != nil {
			return in, preview, ErrNotFound
		}
		for _, value := range snap.Values {
			if value.ID != id {
				continue
			}
			if HiddenEditorialFields(active, in.FieldEditRole)[value.FieldID] {
				return SaveDraftInput{}, ReferenceChangePreview{}, ErrNotFound
			}
			if restrictedEditFields(active, in.FieldEditRole)[value.FieldID] {
				return in, preview, ErrForbidden
			}
			break
		}
	}
	switch change.Kind {
	case "article":
		if change.SectionRevision <= preview.SectionRevision || preview.SectionRevision == 0 || change.ReplacementID != uuid.Nil {
			return in, preview, ErrInvalid
		}
		sel := sectionRead{site: scope.SiteID, locale: status.Locale, approveOnly: true, allow: sectionPermission(&scope, scope.SiteID, status.Locale)}
		pin := content.SectionPin{SectionID: change.TargetID, Revision: change.SectionRevision}
		if _, err := s.sectionBody(ctx, s.db, sel, pin); err != nil {
			return in, preview, err
		}
		in.Body, err = changeReferenceBlock(snap.Body, preview.Location, "core.section", "revision", preview.SectionRevision, change.SectionRevision, &preview)
		if err == nil {
			_, err = s.validateDraftSections(ctx, s.db, scope.SiteID, snap.ContentID, snap.TypeID, status.Locale, snap.Revision, in.Body, &scope)
		}
	case "media":
		if change.SectionRevision != 0 || change.ReplacementID == uuid.Nil || change.ReplacementID == change.TargetID {
			return in, preview, ErrInvalid
		}
		items, err := s.EditorialMediaSummaries(ctx, scope.SiteID, []uuid.UUID{change.ReplacementID}, privateMedia)
		if err != nil {
			return in, preview, err
		}
		if len(items) != 1 {
			return in, preview, ErrMediaReferenceUnavailable
		}
		preview.ReplacementName = items[0].Name
		if preview.Location == "featured" {
			preview.RenditionKind = "featured"
		} else if strings.HasPrefix(preview.Location, "blocks/") || preview.Section != nil {
			preview.RenditionKind = "inline"
		} else if strings.HasPrefix(preview.Location, "fields/") {
			fields, err := s.retainedSchema(ctx, s.db, snap.TypeID, snap.SchemaVersion)
			if err != nil {
				return in, preview, err
			}
			kind, gallery, err := mediaFieldPlacement(fields, snap.Values, change.TargetID, preview.Location)
			if err != nil {
				return in, preview, err
			}
			if kind == "image" && !strings.HasPrefix(items[0].DetectedType, "image/") {
				return in, preview, ErrMediaReferenceUnavailable
			}
			if gallery {
				preview.RenditionKind = "gallery"
			}
		}
		if preview.RenditionKind != "" && !strings.HasPrefix(items[0].DetectedType, "image/") {
			return in, preview, ErrMediaReferenceUnavailable
		}
		preview.RenditionWidth, preview.RenditionHeight, err = s.referenceRenditionSize(ctx, s.db, scope.SiteID, change.ReplacementID, preview.RenditionKind)
		if err != nil {
			return in, preview, err
		}
		return planMediaReference(in, preview, snap, change)
	default:
		return in, preview, ErrInvalid
	}
	return in, preview, err
}

func (s *Store) referenceRenditionSize(ctx context.Context, q rowQueryer, site, version uuid.UUID, kind string) (int, int, error) {
	var table string
	switch kind {
	case "featured":
		table = "public_featured_media"
	case "inline", "gallery":
		table = "public_inline_media"
	default:
		return 0, 0, nil
	}
	var width, height int
	err := q.QueryRowContext(ctx, s.bind(`SELECT width,height FROM `+table+` WHERE site_id=? AND version_id=?`),
		s.id(site), s.id(version)).Scan(&width, &height)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return width, height, err
}

func planMediaReference(in SaveDraftInput, preview ReferenceChangePreview, snap Snapshot, change ReferenceChange) (SaveDraftInput, ReferenceChangePreview, error) {
	switch {
	case preview.Section != nil:
		var err error
		in.Body, err = changeReferenceBlock(snap.Body, "blocks/"+preview.Section.BlockID.String(), "core.image", "version_id", change.TargetID, change.ReplacementID, &preview)
		return in, preview, err
	case preview.Location == "featured":
		if snap.FeaturedImageVersionID != nil && *snap.FeaturedImageVersionID == change.TargetID {
			in.FeaturedImageVersionID = &change.ReplacementID
			return in, preview, nil
		}
	case strings.HasPrefix(preview.Location, "fields/"):
		// The usage path includes all parents, but the immutable value ID is
		// unique within the revision and identifies repeated rows precisely.
		fieldID := preview.Location[strings.LastIndexByte(preview.Location, '/')+1:]
		for index, value := range in.Values {
			if value.ID.String() == fieldID && value.Reference != nil && *value.Reference == change.TargetID {
				in.Values[index].Reference = &change.ReplacementID
				return in, preview, nil
			}
		}
	case strings.HasPrefix(preview.Location, "blocks/"):
		var err error
		in.Body, err = changeReferenceBlock(snap.Body, preview.Location, "core.image", "version_id", change.TargetID, change.ReplacementID, &preview)
		return in, preview, err
	}
	return in, preview, ErrConflict
}

// Rewrite only the selected attribute. The rest of the block and document,
// including opaque extensions and numeric lexemes, remain in raw JSON.
func changeReferenceBlock[T comparable](raw json.RawMessage, location, blockType, key string, before, after T, preview *ReferenceChangePreview) (json.RawMessage, error) {
	id, found := strings.CutPrefix(location, "blocks/")
	if !found {
		return nil, ErrInvalid
	}
	blockID, err := uuid.Parse(id)
	if err != nil {
		return nil, ErrInvalid
	}
	var doc map[string]json.RawMessage
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &doc) != nil || json.Unmarshal(doc["blocks"], &blocks) != nil {
		return nil, ErrConflict
	}
	for index, rawBlock := range blocks {
		var identity struct {
			ID   uuid.UUID `json:"id"`
			Type string    `json:"type"`
		}
		if json.Unmarshal(rawBlock, &identity) != nil || identity.ID != blockID || identity.Type != blockType {
			continue
		}
		var block, attrs map[string]json.RawMessage
		var current T
		if json.Unmarshal(rawBlock, &block) != nil || json.Unmarshal(block["attrs"], &attrs) != nil ||
			json.Unmarshal(attrs[key], &current) != nil || current != before {
			return nil, ErrConflict
		}
		if blockType == "core.image" {
			_ = json.Unmarshal(attrs["alt"], &preview.Alt)
			_ = json.Unmarshal(attrs["caption"], &preview.Caption)
			_ = json.Unmarshal(attrs["decorative"], &preview.Decorative)
		}
		var err error
		if attrs[key], err = json.Marshal(after); err != nil {
			return nil, err
		}
		if block["attrs"], err = json.Marshal(attrs); err != nil {
			return nil, err
		}
		if blocks[index], err = json.Marshal(block); err != nil {
			return nil, err
		}
		if doc["blocks"], err = json.Marshal(blocks); err != nil {
			return nil, err
		}
		return json.Marshal(doc)
	}
	return nil, fmt.Errorf("%w: reference is no longer in the selected block", ErrConflict)
}
