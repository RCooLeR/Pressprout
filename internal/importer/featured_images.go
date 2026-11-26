package importer

import "github.com/google/uuid"

type featuredImageIssue struct {
	outcome string
	counter string
	reason  string
}

func resolveFeaturedImage(item sourceItem, attachments map[string]verifiedAttachment) (*uuid.UUID, *featuredImageIssue) {
	var raw string
	found := false
	for _, meta := range item.Meta {
		if meta.Key != "_thumbnail_id" {
			continue
		}
		if found {
			return nil, &featuredImageIssue{"rejected", "featured_image_ambiguous", "article contains repeated _thumbnail_id metadata"}
		}
		raw, found = meta.Value, true
	}
	if !found || raw == "0" {
		return nil, nil
	}
	if !attachmentID(raw) {
		return nil, &featuredImageIssue{"rejected", "featured_image_invalid", "_thumbnail_id must be zero or a positive integer attachment ID"}
	}
	attachment, ok := attachments[raw]
	if !ok {
		return nil, &featuredImageIssue{"conflict", "featured_image_unmapped", "featured image attachment ID has no destination media version mapping"}
	}
	if !attachment.image {
		return nil, &featuredImageIssue{"conflict", "featured_image_type_mismatch", "featured image maps to a non-image media version"}
	}
	return &attachment.version, nil
}
