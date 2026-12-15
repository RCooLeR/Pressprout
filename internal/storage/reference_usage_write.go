package storage

import (
	"context"
	"database/sql"
	jsonv2 "encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type referenceOccurrence struct {
	kind, path, field string
	target            uuid.UUID
	revision          int64
}

func (s *Store) referenceOccurrences(snap *Snapshot, fields []FieldDefinition, inlineImages map[uuid.UUID]bool) []referenceOccurrence {
	var uses []referenceOccurrence
	if snap.FeaturedImageVersionID != nil {
		uses = append(uses, referenceOccurrence{kind: "media", path: "featured", target: *snap.FeaturedImageVersionID})
	}
	byField := make(map[uuid.UUID]FieldDefinition)
	for _, field := range fields {
		if field.ReferenceEditor != "" {
			byField[field.ID] = field
		}
	}
	if len(byField) > 0 {
		parents := make(map[uuid.UUID]*uuid.UUID, len(snap.Values))
		for _, value := range snap.Values {
			parents[value.ID] = value.ParentID
		}
		for _, value := range snap.Values {
			if value.Reference == nil || *value.Reference == uuid.Nil {
				continue
			}
			field := byField[value.FieldID]
			var kind string
			switch field.ReferenceEditor {
			case "article":
				kind = "article"
			case "image", "file", "video":
				kind = "media"
			default:
				continue
			}
			// Value IDs, including ancestor rows, stay unambiguous even when
			// fields share API keys or a list picks the same target more than once.
			path := []string{value.ID.String()}
			for parent := value.ParentID; parent != nil; parent = parents[*parent] {
				path = append(path, parent.String())
			}
			slices.Reverse(path)
			uses = append(uses, referenceOccurrence{kind: kind, path: "fields/" + strings.Join(path, "/"),
				field: field.Key, target: *value.Reference})
		}
	}
	registry := s.referenceBlocks.Load()
	moduleTargets := make(map[string]uuid.UUID)
	blocks := content.PublicBlocksWithModules(snap.Body, func(block content.ModuleBlock) bool {
		if registry == nil || !block.Leaf || len(block.Attributes) > extension.MaxBlockAttributesBytes {
			return false
		}
		_, spec, known := registry.Block(block.Type, block.Version)
		if !known || spec.TargetType == "" {
			return false
		}
		var ref struct {
			ID uuid.UUID `json:"content_id"`
		}
		if err := jsonv2.Unmarshal(block.Attributes, &ref); err != nil || ref.ID == uuid.Nil {
			return false
		}
		moduleTargets[block.ID.String()] = ref.ID
		return true
	})
	for _, block := range blocks {
		if inlineImages[block.ImageVersionID] {
			uses = append(uses, referenceOccurrence{kind: "media", path: "blocks/" + block.ID, target: block.ImageVersionID})
		}
		if target, ok := moduleTargets[block.ID]; ok {
			uses = append(uses, referenceOccurrence{kind: "article", path: "blocks/" + block.ID, target: target})
		}
		if block.Section != nil {
			uses = append(uses, referenceOccurrence{kind: "article", path: "blocks/" + block.ID,
				target: block.Section.SectionID, revision: block.Section.Revision})
		}
	}
	backgrounds := content.DesignImages(content.ReadDesign(snap.Body))
	for _, id := range slices.Sorted(maps.Keys(backgrounds)) {
		if inlineImages[backgrounds[id]] {
			uses = append(uses, referenceOccurrence{kind: "media", path: "design/" + id, target: backgrounds[id]})
		}
	}
	return uses
}

func (s *Store) recordRevisionReferenceUsage(ctx context.Context, tx *sql.Tx, site uuid.UUID, snap *Snapshot, fields []FieldDefinition, inlineImages map[uuid.UUID]bool, sectionImages []content.SectionImageUse) error {
	uses := s.referenceOccurrences(snap, fields, inlineImages)
	for _, image := range sectionImages {
		uses = append(uses, referenceOccurrence{kind: "media", path: image.Path, target: image.VersionID})
	}
	if len(uses) == 0 {
		return nil
	}
	args := []any{s.id(site), s.id(snap.ContentID), snap.Revision}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO revision_usage_sets
		(site_id,content_id,revision,occurrence_count) VALUES (?,?,?,?)`), append(args, len(uses))...); err != nil {
		return err
	}
	ordinal := 0
	for batch := range slices.Chunk(uses, MaxEditorialSummaryIDs) {
		values := make([]any, 0, 9*len(batch))
		for _, use := range batch {
			values = append(values, args[0], use.kind, s.id(use.target), args[1], args[2], ordinal, use.path, use.field, use.revision)
			ordinal++
		}
		query := `INSERT INTO revision_reference_uses
			(site_id,target_kind,target_id,content_id,revision,ordinal,occurrence_path,field_key,target_revision) VALUES ` +
			strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?,?,?),", len(batch)), ",")
		if _, err := tx.ExecContext(ctx, s.bind(query), values...); err != nil {
			return err
		}
	}
	return nil
}
