package storage

import (
	"context"
	"database/sql"
	"errors"
	"iter"
	"slices"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

func (s *Store) validateFlexiblePreviewRow(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64, rowID uuid.UUID, role string) error {
	_, err := s.flexiblePreviewSelection(ctx, tx, item, schemaVersion, policyVersion, rowID, role)
	return err
}

func (s *Store) loadFlexiblePreviewRow(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64, rowID uuid.UUID, role string) (*content.FlexibleRow, error) {
	selected, err := s.flexiblePreviewSelection(ctx, tx, item, schemaVersion, policyVersion, rowID, role)
	if err != nil {
		return nil, err
	}
	galleries := make(map[uuid.UUID]bool)
	var values []FieldValue
	var versions []uuid.UUID
	for value := range selected.descendants() {
		def := selected.visible[value.FieldID]
		values = append(values, value)
		if value.Reference != nil && def.ReferenceList && def.ReferenceEditor == "image" && !galleries[*value.Reference] {
			galleries[*value.Reference] = true
			versions = append(versions, *value.Reference)
		}
	}
	links, err := s.themeArticleLinks(ctx, tx, item, selected.visible, values)
	if err != nil {
		return nil, err
	}
	images := make(map[uuid.UUID]content.BlockImage, len(versions))
	for batch := range slices.Chunk(versions, 200) {
		resolved, err := s.themeGalleryImages(ctx, tx, item, schemaVersion, policyVersion, batch...)
		if err != nil {
			return nil, err
		}
		for id, image := range resolved {
			images[id] = image
		}
	}
	def := selected.layouts[selected.layout.FieldID]
	fields, order := projectOrderedThemeFields(selected.visible, values, themeReferences{articles: links, images: images, layouts: selected.layouts})
	return &content.FlexibleRow{
		Key: def.Key, Label: def.Label,
		Fields: fields, Order: order,
	}, nil
}

func (s *Store) flexiblePreviewGalleryMember(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64, rowID, version uuid.UUID, role string) (bool, error) {
	selected, err := s.flexiblePreviewSelection(ctx, tx, item, schemaVersion, policyVersion, rowID, role)
	if err != nil {
		return false, err
	}
	for value := range selected.descendants() {
		def := selected.visible[value.FieldID]
		if value.Reference != nil && *value.Reference == version && def.ReferenceList && def.ReferenceEditor == "image" {
			return true, nil
		}
	}
	return false, nil
}

type flexiblePreviewSelection struct {
	layout    FieldValue
	remaining []FieldValue
	visible   map[uuid.UUID]FieldDefinition
	layouts   map[uuid.UUID]FieldDefinition
}

func (selected flexiblePreviewSelection) descendants() iter.Seq[FieldValue] {
	return func(yield func(FieldValue) bool) {
		parents := map[uuid.UUID]bool{selected.layout.ID: true}
		for _, value := range selected.remaining {
			// Validation orders descendants before the next sibling. A private
			// descendant still marks its position, but cannot contribute fields.
			if value.ParentID == nil || !parents[*value.ParentID] {
				return
			}
			if value.State == "container" {
				parents[value.ID] = true
			}
			if _, ok := selected.visible[value.FieldID]; !ok {
				continue
			}
			if *value.ParentID == selected.layout.ID {
				value.ParentID = nil
			}
			if !yield(value) {
				return
			}
		}
	}
}

func (s *Store) flexiblePreviewSelection(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64, rowID uuid.UUID, role string) (flexiblePreviewSelection, error) {
	if rowID == uuid.Nil {
		return flexiblePreviewSelection{}, ErrNotFound
	}
	retained, active, err := s.themeFieldSchemas(ctx, tx, item.TypeID, schemaVersion, policyVersion)
	if err != nil {
		return flexiblePreviewSelection{}, err
	}
	visible, hidden := previewThemeFields(retained, active, role)
	values, err := s.revisionThemeValues(ctx, tx, item, retained, "flexible_preview_fields")
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrInvalid) {
		return flexiblePreviewSelection{}, ErrNotFound
	}
	if err != nil {
		return flexiblePreviewSelection{}, err
	}
	layouts := visibleFlexibleLayouts(visible, active)
	values = omitHiddenFlexibleRows(values, visible, hidden)
	layout, remaining := flexiblePreviewLayout(values, layouts, rowID)
	if layout.ID == uuid.Nil {
		return flexiblePreviewSelection{}, ErrNotFound
	}
	return flexiblePreviewSelection{layout: layout, remaining: remaining, visible: visible, layouts: layouts}, nil
}

func flexiblePreviewLayout(values []FieldValue, layouts map[uuid.UUID]FieldDefinition, rowID uuid.UUID) (FieldValue, []FieldValue) {
	// The retained schema validation guarantees unique row identities and
	// exactly one populated layout occurrence under a OneLayout row.
	for i, value := range values {
		if value.State != "container" {
			continue
		}
		if *value.RowID != rowID {
			continue
		}
		if !layouts[value.FieldID].OneLayout || i+1 == len(values) {
			break
		}
		layout := values[i+1]
		if layouts[layout.FieldID].ID == uuid.Nil || layout.State != "container" || layout.ParentID == nil || *layout.ParentID != value.ID {
			break
		}
		return layout, values[i+2:]
	}
	return FieldValue{}, nil
}
