package storage

import (
	"context"
	"strconv"

	"github.com/google/uuid"
)

// PublishedContentVersion changes with everything that lists of published
// content can show: publications, menus, sections, categories, pictures and
// site settings. The counters only grow, so their sum tells every change.
func (s *Store) PublishedContentVersion(ctx context.Context, site uuid.UUID) (string, error) {
	if site == uuid.Nil {
		return "", ErrInvalid
	}
	var sum int64
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COALESCE(SUM(generation),0) FROM dependency_generations
		WHERE site_id=? AND scope IN ('alternates','content','terms','navigation','`+pageTreeScope+`','inline-images','settings')`), s.id(site)).Scan(&sum)
	return strconv.FormatInt(sum, 10), err
}
