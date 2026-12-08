package importer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A gallery uses the image picker with list cardinality. WXR stores attachment
// IDs regardless of the return format configured for WordPress templates.
func acfAttachmentEditor(kind string) string {
	switch kind {
	case "image", "gallery":
		return "image"
	case "file":
		return "file"
	}
	return ""
}

func acfAttachment(kind string) bool { return acfAttachmentEditor(kind) != "" }

// The importer can pin the selected bytes even when WordPress used a library
// or upload rule that the destination editor cannot yet enforce.
func (out *ACFCompilation) reviewAttachmentSettings(field acfField) {
	review := func(reason string, settings ...[]byte) {
		for _, raw := range settings {
			switch string(bytes.TrimSpace(raw)) {
			case "", "null", "false", "0", `"0"`, `""`:
				continue
			}
			out.issue(field.Path, "media_restriction", reason)
			out.Review.MediaRestrictionsForReview++
			return
		}
	}
	if string(bytes.TrimSpace(field.MediaLibrary)) != `"all"` {
		review("source_library", field.MediaLibrary)
	}
	review("allowed_file_types", field.MediaTypes)
	review("byte_limits", field.MinFileSize, field.MaxFileSize)
	review("image_dimensions", field.MinImageWidth, field.MaxImageWidth, field.MinImageHeight, field.MaxImageHeight)
}

func attachmentID(raw string) bool {
	id, err := strconv.ParseInt(raw, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == raw
}

type verifiedAttachment struct {
	version uuid.UUID
	image   bool
}

// A version's content type is immutable. Resolve it once per distinct version
// so thousands of image fields can validate their selections without more SQL.
func resolveAttachmentMappings(ctx context.Context, target Target, site uuid.UUID, mappings map[string]uuid.UUID) (map[string]verifiedAttachment, error) {
	if len(mappings) == 0 {
		return nil, nil
	}
	versions, ok := target.(interface {
		EditorialMediaSummaries(context.Context, uuid.UUID, []uuid.UUID, bool) ([]storage.EditorialMediaVersion, error)
	})
	if !ok {
		return nil, errors.New("import target cannot verify immutable attachment versions")
	}
	byVersion := make(map[uuid.UUID]bool)
	var ids []uuid.UUID
	for source, version := range mappings {
		if !attachmentID(source) || version == uuid.Nil {
			return nil, errors.New("attachment mappings require positive integer source IDs and nonzero media version UUIDs")
		}
		if _, seen := byVersion[version]; !seen {
			ids = append(ids, version)
			byVersion[version] = false
		}
	}
	for batch := range slices.Chunk(ids, storage.MaxEditorialSummaryIDs) {
		items, err := versions.EditorialMediaSummaries(ctx, site, batch, true)
		if err != nil {
			return nil, fmt.Errorf("verify mapped attachment versions: %w", err)
		}
		if len(items) != len(batch) {
			return nil, fmt.Errorf("verify mapped attachment versions in the destination site: %w", storage.ErrNotFound)
		}
		for _, item := range items {
			byVersion[item.VersionID] = storage.IsEditorialImage(item.DetectedType)
		}
	}
	verified := make(map[string]verifiedAttachment, len(mappings))
	for source, version := range mappings {
		verified[source] = verifiedAttachment{version: version, image: byVersion[version]}
	}
	return verified, nil
}

var errACFAttachmentUnmapped = errors.New("ACF attachment ID has no destination media version mapping")
var errACFAttachmentKind = errors.New("ACF image field maps to a non-image media version")

func materializeACFGallery(value storage.FieldValue, field acfField, raw string, mappings map[string]verifiedAttachment, conditional bool) ([]storage.FieldValue, error) {
	return materializeACFReferenceList(value, field, raw, conditional, func(selection *storage.FieldValue, id string) error {
		return materializeACFAttachment(selection, "image", id, mappings)
	})
}

func materializeACFAttachment(value *storage.FieldValue, kind, raw string, mappings map[string]verifiedAttachment) error {
	// WordPress uses empty metadata or zero for a cleared selection. The
	// caller leaves absent metadata out of the snapshot entirely.
	if raw == "" || raw == "0" {
		value.State = "null"
		return nil
	}
	if !attachmentID(raw) {
		return errors.New("ACF attachment value must be an integer attachment ID")
	}
	attachment, ok := mappings[raw]
	if !ok {
		return errACFAttachmentUnmapped
	}
	if kind == "image" && !attachment.image {
		return errACFAttachmentKind
	}
	value.Reference = &attachment.version
	return nil
}
