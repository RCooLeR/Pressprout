package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	MaxImageDescriptionBytes      = 1024
	MaxImageDescriptionQueryBytes = 256
	MaxImageDescriptionQueryTerms = 8
)

// ImageDescription holds editorial text and its revision for an immutable image version.
type ImageDescription struct {
	Description string `json:"description"`
	Revision    int64  `json:"revision"`
}

// GetImageDescription returns revision zero for an image without description history.
func (s *Store) GetImageDescription(ctx context.Context, site, version uuid.UUID) (ImageDescription, error) {
	if site == uuid.Nil || version == uuid.Nil {
		return ImageDescription{}, ErrInvalid
	}
	var detectedType string
	var result ImageDescription
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT v.detected_type,COALESCE(d.description,''),COALESCE(d.revision,0)
		FROM private_file_versions v LEFT JOIN image_descriptions d
		ON d.site_id=v.site_id AND d.version_id=v.version_id
		WHERE v.site_id=? AND v.version_id=?`), s.id(site), s.id(version)).
		Scan(&detectedType, &result.Description, &result.Revision)
	if err := imageDescriptionVersionError(detectedType, err); err != nil {
		return ImageDescription{}, err
	}
	return result, nil
}

func imageDescriptionVersionError(detectedType string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err == nil && !IsEditorialImage(detectedType) {
		return ErrInvalid
	}
	return err
}

func validImageDescription(description string) bool {
	return len(description) <= MaxImageDescriptionBytes && portableText(description) &&
		strings.IndexFunc(description, func(r rune) bool {
			return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
		}) < 0
}

// SetImageDescription changes one site's image description and its search terms atomically.
// An empty description clears the terms and retains the revision for conflict checks.
// A revision conflict returns the current revision.
func (s *Store) SetImageDescription(ctx context.Context, site, version uuid.UUID, expectedRevision int64, description string) (ImageDescription, error) {
	var result ImageDescription
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.setImageDescriptionTx(ctx, tx, site, version, expectedRevision, description)
		return err
	})
	return result, err
}

func (s *Store) setImageDescriptionTx(ctx context.Context, tx *sql.Tx, site, version uuid.UUID, expectedRevision int64, description string) (ImageDescription, error) {
	if site == uuid.Nil || version == uuid.Nil || expectedRevision < 0 || expectedRevision == math.MaxInt64 || !validImageDescription(description) {
		return ImageDescription{}, ErrInvalid
	}
	description = strings.TrimSpace(description)
	terms := imageDescriptionTerms(description)
	siteID, versionID := s.id(site), s.id(version)
	var result ImageDescription
	err := func() error {
		var detectedType string
		// The parent row serializes even the first write, when the description does not exist.
		err := tx.QueryRowContext(ctx, s.bind(`SELECT detected_type FROM private_file_versions
			WHERE site_id=? AND version_id=? FOR UPDATE`), siteID, versionID).Scan(&detectedType)
		if err := imageDescriptionVersionError(detectedType, err); err != nil {
			return err
		}
		var previous ImageDescription
		err = tx.QueryRowContext(ctx, s.bind(`SELECT description,revision FROM image_descriptions
			WHERE site_id=? AND version_id=?`), siteID, versionID).Scan(&previous.Description, &previous.Revision)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if previous.Revision != expectedRevision {
			result = ImageDescription{Revision: previous.Revision}
			return ErrConflict
		}
		if previous.Description == description {
			result = previous
			return nil
		}
		result = ImageDescription{Description: description, Revision: previous.Revision + 1}
		if previous.Revision == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO image_descriptions
				(site_id,version_id,description,revision) VALUES (?,?,?,?)`), siteID, versionID, result.Description, result.Revision)
		} else {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE image_descriptions SET description=?,revision=?
				WHERE site_id=? AND version_id=?`), result.Description, result.Revision, siteID, versionID)
			if err == nil {
				_, err = tx.ExecContext(ctx, s.bind(`DELETE FROM image_description_terms
					WHERE site_id=? AND version_id=?`), siteID, versionID)
			}
		}
		if err != nil || len(terms) == 0 {
			return err
		}
		query := `INSERT INTO image_description_terms (site_id,version_id,term) VALUES ` +
			strings.Repeat("(?,?,?),", len(terms)-1) + "(?,?,?)"
		args := make([]any, 0, len(terms)*3)
		for _, term := range terms {
			args = append(args, siteID, versionID, []byte(term))
		}
		_, err = tx.ExecContext(ctx, s.bind(query), args...)
		return err
	}()
	if err != nil && !errors.Is(err, ErrConflict) {
		return ImageDescription{}, err
	}
	return result, err
}

func imageDescriptionTerms(text string) []string {
	// Store normalized UTF-8 bytes so all three engines compare terms identically.
	fold := cases.Fold()
	var terms []string
	seen := map[string]bool{}
	start := -1
	add := func(word string) {
		term := norm.NFC.String(fold.String(word))
		if !seen[term] {
			seen[term] = true
			terms = append(terms, term)
		}
	}
	for offset, r := range text {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			if start < 0 {
				start = offset
			}
		case start >= 0 && unicode.IsMark(r):
		case start >= 0:
			add(text[start:offset])
			start = -1
		}
	}
	if start >= 0 {
		add(text[start:])
	}
	return terms
}
