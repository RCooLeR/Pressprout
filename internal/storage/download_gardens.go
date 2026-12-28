package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Every download package belongs to one garden and stays in it. Whoever holds
// the downloads capability there manages it, and it holds files of that garden
// or files shared with all gardens.

// DownloadPackageGarden returns the garden of a package.
func (s *Store) DownloadPackageGarden(ctx context.Context, site, packageID uuid.UUID) (uuid.UUID, error) {
	return s.downloadGarden(ctx, `SELECT garden_id FROM download_packages WHERE site_id=? AND package_id=?`, site, packageID)
}

// DownloadGrantGarden returns the garden of the package that a grant opens.
func (s *Store) DownloadGrantGarden(ctx context.Context, site, grantID uuid.UUID) (uuid.UUID, error) {
	return s.downloadGarden(ctx, `SELECT p.garden_id FROM download_grants g JOIN download_packages p ON p.site_id=g.site_id AND p.package_id=g.package_id
		WHERE g.site_id=? AND g.grant_id=?`, site, grantID)
}

func (s *Store) downloadGarden(ctx context.Context, query string, site, id uuid.UUID) (uuid.UUID, error) {
	if site == uuid.Nil || id == uuid.Nil {
		return uuid.Nil, ErrInvalid
	}
	var garden uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(id)).Scan(&garden)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return garden, err
}

// DownloadGardenFor tells in which garden CreateDownloadPackage would put a
// package, so that the caller can check the right there first.
func (s *Store) DownloadGardenFor(ctx context.Context, in DownloadPackageInput) (uuid.UUID, error) {
	return s.chooseDownloadGarden(ctx, s.db, in)
}

type downloadReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// chooseDownloadGarden takes the named garden, or that of the page, or the one
// garden that the files belong to, or the main garden. It refuses a page or a
// file of another garden.
func (s *Store) chooseDownloadGarden(ctx context.Context, q downloadReader, in DownloadPackageInput) (uuid.UUID, error) {
	garden := in.GardenID
	if garden != uuid.Nil {
		var exists bool
		if err := q.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?)`), s.id(in.SiteID), s.id(garden)).Scan(&exists); err != nil {
			return uuid.Nil, err
		}
		if !exists {
			return uuid.Nil, ErrNotFound
		}
	}
	if in.ContentID != uuid.Nil {
		var page uuid.UUID
		err := q.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM content_items WHERE site_id=? AND content_id=?`), s.id(in.SiteID), s.id(in.ContentID)).Scan(&page)
		if errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, ErrNotFound
		}
		if err != nil {
			return uuid.Nil, err
		}
		if garden != uuid.Nil && garden != page {
			return uuid.Nil, fmt.Errorf("%w: the page belongs to another garden than the download", ErrInvalid)
		}
		garden = page
	}
	args := make([]any, 0, len(in.Versions)+1)
	args = append(args, s.id(in.SiteID))
	for _, version := range in.Versions {
		args = append(args, s.id(version))
	}
	rows, err := q.QueryContext(ctx, s.bind(`SELECT garden_id,display_name FROM private_file_versions
		WHERE site_id=? AND NOT all_gardens AND version_id IN (`+strings.Repeat("?,", len(in.Versions)-1)+`?) ORDER BY version_id`), args...)
	if err != nil {
		return uuid.Nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var own uuid.UUID
		var name string
		if err := rows.Scan(&own, &name); err != nil {
			return uuid.Nil, err
		}
		if garden == uuid.Nil {
			garden = own
		}
		if own != garden {
			return uuid.Nil, foreignDownloadFile(name)
		}
	}
	if err := rows.Err(); err != nil {
		return uuid.Nil, err
	}
	if garden != uuid.Nil {
		return garden, rows.Close()
	}
	if err := rows.Close(); err != nil {
		return uuid.Nil, err
	}
	err = q.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(in.SiteID)).Scan(&garden)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return garden, err
}

func foreignDownloadFile(name string) error {
	return fmt.Errorf("%w: the file %q belongs to another garden; share it with all gardens first", ErrInvalid, name)
}

// downloadGardens limits a query over download_packages p to some gardens. Nil
// means every garden of the site.
func (s *Store) downloadGardens(gardens []uuid.UUID) (string, []any) {
	if gardens == nil {
		return "", nil
	}
	if len(gardens) == 0 {
		return " AND 1=0", nil
	}
	args := make([]any, len(gardens))
	for i, garden := range gardens {
		args[i] = s.id(garden)
	}
	return " AND p.garden_id IN (" + strings.Repeat("?,", len(gardens)-1) + "?)", args
}

// DownloadGardens lists the gardens in which acc manages downloads. Nil means
// all of them, an empty list none.
func (s *Store) DownloadGardens(ctx context.Context, site uuid.UUID, acc Access) ([]uuid.UUID, error) {
	if acc.Site(CapDownloads) {
		return nil, nil
	}
	managed := []uuid.UUID{}
	if !acc.AnyPlace(CapDownloads) {
		return managed, nil
	}
	gardens, err := s.ListGardens(ctx, site)
	if err != nil {
		return nil, err
	}
	for _, garden := range gardens {
		if acc.Place(CapDownloads, PlaceIn(garden.GardenID)) {
			managed = append(managed, garden.GardenID)
		}
	}
	return managed, nil
}
