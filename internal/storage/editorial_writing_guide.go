package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
)

// EditorialWritingGuide contains the instructions for one exact site locale.
type EditorialWritingGuide struct {
	Locale       string
	Instructions string
	Version      int64
}

func writingGuideLocale(locale string) (string, error) {
	canonical, err := CanonicalLocale(locale)
	if err != nil || canonical == "und" {
		return "", ErrInvalid
	}
	return canonical, nil
}

func scanEditorialWritingGuide(row *sql.Row, locale string) (EditorialWritingGuide, error) {
	guide := EditorialWritingGuide{Locale: locale}
	err := row.Scan(&guide.Instructions, &guide.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return guide, nil
	}
	return guide, err
}

// EditorialWritingGuide reads the requested locale without fallback.
func (s *Store) EditorialWritingGuide(ctx context.Context, siteID uuid.UUID, locale string) (EditorialWritingGuide, error) {
	locale, err := writingGuideLocale(locale)
	if siteID == uuid.Nil || err != nil {
		return EditorialWritingGuide{}, ErrInvalid
	}
	row := s.db.QueryRowContext(ctx, s.bind(`SELECT instructions,version FROM editorial_writing_guides WHERE site_id=? AND locale=?`), s.id(siteID), locale)
	return scanEditorialWritingGuide(row, locale)
}

// SetEditorialWritingGuide changes one locale if the caller's version is current.
func (s *Store) SetEditorialWritingGuide(ctx context.Context, siteID, actorID uuid.UUID, locale, instructions string, expected int64) (EditorialWritingGuide, error) {
	locale, err := writingGuideLocale(locale)
	if siteID == uuid.Nil || actorID == uuid.Nil || err != nil || expected < 0 || expected == math.MaxInt64 || !content.ValidWritingGuide(instructions) {
		return EditorialWritingGuide{}, ErrInvalid
	}
	site := s.id(siteID)
	var result EditorialWritingGuide
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		// An absent guide has no row to lock. Lock the existing access row to
		// serialize first writes and order authorization against grant changes.
		var generation int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT generation FROM dependency_generations
			WHERE site_id=? AND scope='access' AND scope_key='' FOR UPDATE`), site).Scan(&generation)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		grant, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
		if errors.Is(err, ErrNotFound) || err == nil && !grant.Access().Site(CapSettings) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		row := tx.QueryRowContext(ctx, s.bind(`SELECT instructions,version FROM editorial_writing_guides WHERE site_id=? AND locale=?`), site, locale)
		result, err = scanEditorialWritingGuide(row, locale)
		if err != nil {
			return err
		}
		if result.Version != expected {
			return ErrConflict
		}
		if result.Instructions == instructions {
			return nil
		}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO editorial_writing_guides (site_id,locale,instructions,version) VALUES (?,?,?,1)`), site, locale, instructions)
		} else {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE editorial_writing_guides SET instructions=?,version=version+1 WHERE site_id=? AND locale=?`), instructions, site, locale)
		}
		if err == nil {
			result.Instructions = instructions
			result.Version++
		}
		return err
	})
	if err != nil {
		return EditorialWritingGuide{}, err
	}
	return result, nil
}
