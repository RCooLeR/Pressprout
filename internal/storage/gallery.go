package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/google/uuid"
)

func (f FieldDefinition) isImageGallery() bool {
	return f.Kind == "reference" && f.ReferenceEditor == "image" && f.ReferenceList
}

// galleryMediaTargets collects versions for trusted writes that bypass initial
// picker validation, including imports of private attachments.
func galleryMediaTargets(fields []FieldDefinition, values []FieldValue) map[uuid.UUID]bool {
	fieldsByID := make(map[uuid.UUID]bool)
	for _, f := range fields {
		if f.isImageGallery() {
			fieldsByID[f.ID] = true
		}
	}
	if len(fieldsByID) == 0 {
		return nil
	}
	targets := make(map[uuid.UUID]bool)
	for _, value := range values {
		if value.Reference != nil && fieldsByID[value.FieldID] {
			targets[*value.Reference] = true
		}
	}
	return targets
}

// publicGalleryFieldIDs only admits galleries whose full schema path is public.
// A separate active policy check is required before serving a retained image.
func publicGalleryFieldIDs(fields []FieldDefinition) map[uuid.UUID]bool {
	if !slices.ContainsFunc(fields, func(f FieldDefinition) bool { return f.VisibleInTheme() && f.isImageGallery() }) {
		return nil
	}
	parents := make(map[uuid.UUID]uuid.UUID, len(fields))
	for _, f := range fields {
		if f.VisibleInTheme() && f.Kind == "container" {
			parents[f.ID] = f.ParentID
		}
	}
	public := make(map[uuid.UUID]bool)
	for _, f := range fields {
		if !f.VisibleInTheme() || !f.isImageGallery() {
			continue
		}
		parent := f.ParentID
		for parent != uuid.Nil {
			ancestor, found := parents[parent]
			if !found {
				break
			}
			parent = ancestor
		}
		if parent == uuid.Nil {
			public[f.ID] = true
		}
	}
	return public
}

func (s *Store) insertSchemaGalleryFields(ctx context.Context, tx *sql.Tx, typeID uuid.UUID, version int64, fields []FieldDefinition) error {
	public := publicGalleryFieldIDs(fields)
	if len(public) == 0 {
		return nil
	}
	args := make([]any, 0, 3*len(public))
	for _, field := range fields {
		if public[field.ID] {
			args = append(args, s.id(typeID), version, s.id(field.ID))
		}
	}
	query := `INSERT INTO schema_gallery_fields (type_id,schema_version,field_id) VALUES ` +
		strings.TrimSuffix(strings.Repeat("(?,?,?),", len(public)), ",")
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}

type galleryImage struct {
	version, field uuid.UUID
}

// The join table authorizes a version per gallery field. Several parent
// occurrences of that field can select the same version independently.
func (s *Store) insertRevisionGalleryImages(ctx context.Context, tx *sql.Tx, site uuid.UUID, snap *Snapshot, fields []FieldDefinition) error {
	public := publicGalleryFieldIDs(fields)
	if len(public) == 0 {
		return nil
	}
	seen := make(map[galleryImage]bool)
	var images []galleryImage
	for _, value := range snap.Values {
		if value.Reference == nil || !public[value.FieldID] {
			continue
		}
		image := galleryImage{*value.Reference, value.FieldID}
		if !seen[image] {
			seen[image] = true
			images = append(images, image)
		}
	}
	for batch := range slices.Chunk(images, MaxEditorialSummaryIDs) {
		args := make([]any, 0, 5*len(batch))
		for _, image := range batch {
			args = append(args, s.id(snap.ContentID), snap.Revision, s.id(site), s.id(image.version), s.id(image.field))
		}
		query := `INSERT INTO revision_gallery_images (content_id,revision,site_id,version_id,field_id) VALUES ` +
			strings.TrimSuffix(strings.Repeat("(?,?,?,?,?),", len(batch)), ",")
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}
