package storage

import (
	"context"
	"database/sql"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// VerifyContentPromotionSources validates typed import identity and immutable
// repository retirement records before restored data is released. Native site
// promotion wire formats and site purge/reimport behavior stay unchanged.
func (s *Store) VerifyContentPromotionSources(ctx context.Context) error {
	checks := []struct {
		query, problem string
		args           []any
	}{
		{"SELECT EXISTS(SELECT 1 FROM content_promotion_links WHERE source_kind NOT IN ('site','repository') OR source_site_id=? OR source_content_id=? OR source_revision<1)", "invalid typed content source", []any{s.id(uuid.Nil), s.id(uuid.Nil)}},
		{"SELECT EXISTS(SELECT 1 FROM content_promotion_links l LEFT JOIN content_items c ON c.site_id=l.site_id AND c.content_id=l.target_content_id WHERE c.content_id IS NULL)", "missing content source destination", nil},
		{"SELECT EXISTS(SELECT 1 FROM content_purges WHERE CASE WHEN source_kind IS NULL AND source_id IS NULL AND source_content_id IS NULL AND source_revision IS NULL THEN FALSE WHEN source_kind='repository' AND source_id IS NOT NULL AND source_id<>? AND source_content_id IS NOT NULL AND source_content_id<>? AND source_revision IS NOT NULL AND source_revision>0 THEN FALSE ELSE TRUE END)", "invalid repository purge source", []any{s.id(uuid.Nil), s.id(uuid.Nil)}},
		{"SELECT EXISTS(SELECT 1 FROM content_promotion_links l JOIN content_purges p ON p.site_id=l.site_id AND (p.content_id=l.target_content_id OR (p.source_kind=l.source_kind AND p.source_id=l.source_site_id AND p.source_content_id=l.source_content_id)) WHERE l.source_kind='repository')", "retired repository source is attached", nil},
	}
	for _, check := range checks {
		var invalid bool
		if err := s.db.QueryRowContext(ctx, s.bind(check.query), check.args...).Scan(&invalid); err != nil {
			return err
		}
		if invalid {
			return fmt.Errorf("%w: %s", ErrInvalid, check.problem)
		}
	}
	// One bounded row at a time avoids retaining a catalog of source bodies or
	// multiplying the 16 MiB document bound by a metadata page size.
	var site, source, entry uuid.UUID
	for {
		var nextSite, nextSource, nextEntry uuid.UUID
		var size, overrideSize int64
		var document, overrides []byte
		query := "SELECT site_id,source_site_id,source_content_id,OCTET_LENGTH(source_document),CASE WHEN OCTET_LENGTH(source_document)<=? THEN source_document ELSE NULL END,OCTET_LENGTH(override_paths),CASE WHEN OCTET_LENGTH(override_paths)<=? THEN override_paths ELSE NULL END FROM content_promotion_links WHERE source_kind='repository' AND (site_id,source_site_id,source_content_id)>(?,?,?) ORDER BY site_id,source_site_id,source_content_id LIMIT 1"
		err := s.db.QueryRowContext(ctx, s.bind(query), MaxContentPackageBytes, MaxContentPackageBytes, s.id(site), s.id(source), s.id(entry)).Scan(&nextSite, &nextSource, &nextEntry, &size, &document, &overrideSize, &overrides)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if size < 1 || size > MaxContentPackageBytes || overrideSize < 1 || overrideSize > MaxContentPackageBytes || document == nil || overrides == nil {
			return fmt.Errorf("%w: oversized repository source baseline", ErrInvalid)
		}
		var doc ContentPromotionDocument
		if err := jsonv2.Unmarshal(document, &doc, jsonv2.RejectUnknownMembers(true)); err != nil {
			return fmt.Errorf("%w: invalid repository source baseline", ErrInvalid)
		}
		if doc.Assignments == nil || len(doc.Values) > MaxFieldValues {
			return fmt.Errorf("%w: invalid repository source baseline", ErrInvalid)
		}
		if _, err := normalizePromotionDocument(doc); err != nil {
			return fmt.Errorf("%w: invalid repository source baseline", ErrInvalid)
		}
		var paths []string
		if err := jsonv2.Unmarshal(overrides, &paths); err != nil {
			return fmt.Errorf("%w: invalid repository source overrides", ErrInvalid)
		}
		for _, path := range paths {
			if len(path) == 0 || len(path) > 100 || !portableText(path) {
				return fmt.Errorf("%w: invalid repository source overrides", ErrInvalid)
			}
		}
		site, source, entry = nextSite, nextSource, nextEntry
	}
}
