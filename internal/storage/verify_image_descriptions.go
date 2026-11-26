package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
)

type imageDescriptionKey struct {
	site, version uuid.UUID
}

func (s *Store) verifyImageDescriptions(ctx context.Context) error {
	var cursor imageDescriptionKey
	for {
		next, err := s.verifyImageDescriptionPage(ctx, cursor)
		if err != nil || next == cursor {
			return err
		}
		cursor = next
	}
}

func (s *Store) verifyImageDescriptionPage(ctx context.Context, after imageDescriptionKey) (imageDescriptionKey, error) {
	// Page by authored descriptions and resolve terms through their site/version key.
	// This avoids paging the underlying media inventory or fetching terms per image.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT d.site_id,d.version_id,d.description,v.detected_type,t.term
		FROM (SELECT site_id,version_id,description FROM image_descriptions
			WHERE site_id>? OR (site_id=? AND version_id>?) ORDER BY site_id,version_id LIMIT ?) d
		LEFT JOIN private_file_versions v ON v.site_id=d.site_id AND v.version_id=d.version_id
		LEFT JOIN image_description_terms t ON t.site_id=d.site_id AND t.version_id=d.version_id
		ORDER BY d.site_id,d.version_id`), s.id(after.site), s.id(after.site), s.id(after.version), verifyPageSize)
	if err != nil {
		return after, err
	}
	defer rows.Close()
	current := after
	expected := make(map[string]bool)
	for rows.Next() {
		var key imageDescriptionKey
		var description string
		var detectedType, term sql.NullString
		if err := rows.Scan(&key.site, &key.version, &description, &detectedType, &term); err != nil {
			return after, err
		}
		if key != current {
			if len(expected) != 0 {
				return after, errors.New("missing image description term")
			}
			if !IsEditorialImage(detectedType.String) || !validImageDescription(description) || strings.TrimSpace(description) != description {
				return after, errors.New("invalid retained image description")
			}
			current = key
			for _, token := range imageDescriptionTerms(description) {
				expected[token] = true
			}
		}
		if term.Valid {
			if !expected[term.String] {
				return after, errors.New("unexpected image description term")
			}
			delete(expected, term.String)
		}
	}
	if err := rows.Err(); err != nil {
		return after, err
	}
	if len(expected) != 0 {
		return after, errors.New("missing image description term")
	}
	return current, nil
}
