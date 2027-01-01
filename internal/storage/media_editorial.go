package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// EditorialMediaVersion is picker metadata for an immutable file version.
type EditorialMediaVersion struct {
	VersionID         uuid.UUID `json:"version_id"`
	FileID            uuid.UUID `json:"file_id"`
	Name              string    `json:"name"`
	DetectedType      string    `json:"detected_type"`
	Bytes             int64     `json:"bytes"`
	GardenID          uuid.UUID `json:"garden_id,omitzero"`
	AllGardens        bool      `json:"all_gardens,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	Editorial         bool      `json:"editorial"`
	FeaturedRendition bool      `json:"featured_rendition"`
	InlineRendition   bool      `json:"inline_rendition"`
	PublicVideo       bool      `json:"public_video"`
}

// AssistantImage is the minimum metadata needed to propose an existing image.
// Placement readiness and visibility are eligibility predicates, not payload.
type AssistantImage struct {
	VersionID   uuid.UUID `json:"version_id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
}

const editorialMediaColumns = `v.version_id,v.file_id,v.display_name,v.detected_type,v.byte_length,v.garden_id,v.all_gardens,v.created_at,v.editorial,
	EXISTS (SELECT 1 FROM public_featured_media f WHERE f.site_id=v.site_id AND f.version_id=v.version_id),
	EXISTS (SELECT 1 FROM public_inline_media f WHERE f.site_id=v.site_id AND f.version_id=v.version_id),
	EXISTS (SELECT 1 FROM public_video_media p WHERE p.site_id=v.site_id AND p.version_id=v.version_id)
`
const editorialMediaSelect = `SELECT ` + editorialMediaColumns + ` FROM private_file_versions v WHERE site_id=?`

func literalMediaPrefix(prefix string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(prefix) + "%"
}

func literalMediaContains(term string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(term)) + "%"
}

// mediaSearchPredicate matches a case-insensitive substring against file name,
// localized alt text, caption, or image description.
const mediaSearchPredicate = ` AND (LOWER(v.display_name) LIKE ? ESCAPE '!'
	OR EXISTS (SELECT 1 FROM media_texts mt WHERE mt.site_id=v.site_id AND mt.version_id=v.version_id
		AND (LOWER(mt.alt) LIKE ? ESCAPE '!' OR LOWER(mt.caption) LIKE ? ESCAPE '!'))
	OR EXISTS (SELECT 1 FROM image_descriptions idesc WHERE idesc.site_id=v.site_id AND idesc.version_id=v.version_id
		AND LOWER(idesc.description) LIKE ? ESCAPE '!'))`

// EditorialMediaVersions pages picker metadata by descending version UUID.
// File includes images, while image selects versions detected as images.
func (s *Store) EditorialMediaVersions(ctx context.Context, siteID, before uuid.UUID, limit int, prefix, kind string, includePrivate bool) ([]EditorialMediaVersion, error) {
	return s.editorialMediaVersions(ctx, s.db, siteID, uuid.Nil, before, limit, prefix, kind, includePrivate)
}

// EditorialMediaVersionsForGarden pages picker metadata visible in gardenID
// (files owned by gardenID or shared across all gardens).
func (s *Store) EditorialMediaVersionsForGarden(ctx context.Context, siteID, gardenID, before uuid.UUID, limit int, prefix, kind string, includePrivate bool) ([]EditorialMediaVersion, error) {
	return s.editorialMediaVersions(ctx, s.db, siteID, gardenID, before, limit, prefix, kind, includePrivate)
}

func (s *Store) editorialMediaVersions(ctx context.Context, q revisionReader, siteID, gardenID, before uuid.UUID, limit int, prefix, kind string, includePrivate bool) ([]EditorialMediaVersion, error) {
	return s.editorialMediaVersionsForAccess(ctx, q, siteID, gardenID, before, limit, prefix, "", kind, includePrivate, nil)
}

func (s *Store) editorialMediaVersionsForAccess(ctx context.Context, q revisionReader, siteID, gardenID, before uuid.UUID, limit int, prefix, search, kind string, allPrivate bool, privateGardens []uuid.UUID) ([]EditorialMediaVersion, error) {
	if siteID == uuid.Nil || limit < 1 || limit > MaxEditorialSummaryIDs+1 ||
		(prefix != "" && (!fileText(prefix, 255) || strings.ContainsAny(prefix, "/\\"))) ||
		(search != "" && (!fileText(search, 255) || strings.ContainsAny(search, "/\\"))) ||
		(kind != "" && kind != "file" && kind != "image" && kind != "video") {
		return nil, ErrInvalid
	}
	query := editorialMediaSelect
	args := []any{s.id(siteID)}
	if gardenID != uuid.Nil {
		query += " AND (v.garden_id=? OR v.all_gardens=TRUE)"
		args = append(args, s.id(gardenID))
	}
	if !allPrivate {
		if len(privateGardens) > 0 {
			query += " AND (v.editorial=TRUE OR v.garden_id IN (" + placeholders(len(privateGardens)) + ") OR v.all_gardens=TRUE)"
			for _, gid := range privateGardens {
				args = append(args, s.id(gid))
			}
		} else {
			query += " AND editorial=TRUE"
		}
	}
	if before != uuid.Nil {
		query += " AND version_id<?"
		args = append(args, s.id(before))
	}
	if prefix != "" {
		// Escape SQL pattern characters so every supplied character is literal.
		query += " AND display_name LIKE ? ESCAPE '!'"
		args = append(args, literalMediaPrefix(prefix))
	}
	if search != "" {
		like := literalMediaContains(search)
		query += mediaSearchPredicate
		args = append(args, like, like, like, like)
	}
	if kind == "video" {
		query += " AND EXISTS (SELECT 1 FROM public_video_media p WHERE p.site_id=v.site_id AND p.version_id=v.version_id)"
	}
	if kind == "image" {
		query += " AND LOWER(detected_type) LIKE 'image/%'"
	}
	return s.readEditorialMedia(ctx, q, query+" ORDER BY version_id DESC LIMIT ?", append(args, limit))
}

// assistantMediaSelect starts from placement-ready versions, rather than
// limiting the general picker before finding images the editor can actually use.
func assistantMediaSelect(site uuid.UUID, placement string, includePrivate bool) (string, error) {
	from, err := assistantMediaFrom(site, placement, includePrivate)
	if err != nil {
		return "", err
	}
	return "SELECT v.version_id,v.display_name" + from, nil
}

// Library listings and proposal previews apply the same sharing, image format
// and rendition approval checks, even though their responses use different columns.
func assistantMediaFrom(site uuid.UUID, placement string, includePrivate bool) (string, error) {
	return assistantMediaSource(site, placement, includePrivate, false)
}

func assistantMediaSource(site uuid.UUID, placement string, includePrivate, searchDescriptions bool) (string, error) {
	if site == uuid.Nil {
		return "", ErrInvalid
	}
	var readiness string
	switch placement {
	case "featured":
		readiness = "public_featured_media"
	case "inline":
		readiness = "public_inline_media"
	default:
		return "", ErrInvalid
	}
	query := ` FROM ` + readiness + ` r
		JOIN private_file_versions v ON v.site_id=r.site_id AND v.version_id=r.version_id
		WHERE r.site_id=?`
	if searchDescriptions {
		query = ` FROM image_description_terms t
		JOIN image_descriptions d ON d.site_id=t.site_id AND d.version_id=t.version_id
		JOIN ` + readiness + ` r ON r.site_id=t.site_id AND r.version_id=t.version_id
		JOIN private_file_versions v ON v.site_id=t.site_id AND v.version_id=t.version_id
		WHERE t.site_id=? AND t.term=?`
	}
	query += ` AND v.detected_type IN ('image/jpeg','image/png','image/gif','image/webp','image/avif')`
	if !includePrivate {
		query += " AND v.editorial=TRUE"
	}
	return query, nil
}

// AssistantMediaCandidates returns at most twelve eligible immutable images.
// Placement readiness, sharing and literal prefix filtering all precede LIMIT.
func (s *Store) AssistantMediaCandidates(ctx context.Context, site uuid.UUID, prefix, placement string, includePrivate bool, limit int) ([]AssistantImage, error) {
	return s.assistantMediaCandidates(ctx, s.db, site, prefix, placement, includePrivate, limit)
}

func (s *Store) assistantMediaCandidates(ctx context.Context, q revisionReader, site uuid.UUID, prefix, placement string, includePrivate bool, limit int) ([]AssistantImage, error) {
	return s.searchAssistantMediaCandidates(ctx, q, site, prefix, "", placement, includePrivate, limit)
}

// SearchAssistantMediaCandidates applies exact description word matching before LIMIT.
// An empty description query preserves the filename-only response.
func (s *Store) SearchAssistantMediaCandidates(ctx context.Context, site uuid.UUID, prefix, descriptionQuery, placement string, includePrivate bool, limit int) ([]AssistantImage, error) {
	return s.searchAssistantMediaCandidates(ctx, s.db, site, prefix, descriptionQuery, placement, includePrivate, limit)
}

func (s *Store) searchAssistantMediaCandidates(ctx context.Context, q revisionReader, site uuid.UUID, prefix, descriptionQuery, placement string, includePrivate bool, limit int) ([]AssistantImage, error) {
	if limit < 1 || limit > 12 {
		return nil, ErrInvalid
	}
	query, args, err := s.assistantMediaQuery(site, prefix, descriptionQuery, placement, includePrivate)
	if err != nil {
		return nil, err
	}
	return s.readAssistantImages(ctx, q, query, args, descriptionQuery != "", limit)
}

func (s *Store) readAssistantImages(ctx context.Context, q revisionReader, query string, args []any, description bool, limit int) ([]AssistantImage, error) {
	order := " ORDER BY r.version_id DESC LIMIT ?"
	if description {
		order = " ORDER BY t.version_id DESC LIMIT ?"
	}
	rows, err := q.QueryContext(ctx, s.bind(query+order), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AssistantImage{}
	for rows.Next() {
		item, err := scanAssistantImage(rows, description)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// AssistantMediaCandidate rechecks the exact proposed version against the same
// current permissions and placement approval; it never substitutes another ID.
func (s *Store) AssistantMediaCandidate(ctx context.Context, site, id uuid.UUID, placement string, includePrivate bool) (AssistantImage, error) {
	return s.SearchAssistantMediaCandidate(ctx, site, id, "", "", placement, includePrivate)
}

// AssistantMediaRendition returns an eligible version's approved rendition for an editorial preview.
func (s *Store) AssistantMediaRendition(ctx context.Context, site, id uuid.UUID, placement string, includePrivate bool) (FeaturedRendition, error) {
	if id == uuid.Nil {
		return FeaturedRendition{}, ErrInvalid
	}
	from, err := assistantMediaFrom(site, placement, includePrivate)
	if err != nil {
		return FeaturedRendition{}, err
	}
	query := "SELECT r.checksum,r.byte_length,r.width,r.height,r.media_type" + from + " AND v.version_id=?"
	var rendition FeaturedRendition
	err = s.db.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(id)).
		Scan(&rendition.Checksum, &rendition.Size, &rendition.Width, &rendition.Height, &rendition.MediaType)
	if errors.Is(err, sql.ErrNoRows) {
		return FeaturedRendition{}, ErrNotFound
	}
	return rendition, err
}

// SearchAssistantMediaCandidate rechecks search predicates and current eligibility for one version.
func (s *Store) SearchAssistantMediaCandidate(ctx context.Context, site, id uuid.UUID, prefix, descriptionQuery, placement string, includePrivate bool) (AssistantImage, error) {
	if id == uuid.Nil {
		return AssistantImage{}, ErrInvalid
	}
	query, args, err := s.assistantMediaQuery(site, prefix, descriptionQuery, placement, includePrivate)
	if err != nil {
		return AssistantImage{}, err
	}
	row := s.db.QueryRowContext(ctx, s.bind(query+" AND v.version_id=?"), append(args, s.id(id))...)
	item, err := scanAssistantImage(row, descriptionQuery != "")
	if errors.Is(err, sql.ErrNoRows) {
		return item, ErrNotFound
	}
	return item, err
}

func (s *Store) assistantMediaQuery(site uuid.UUID, prefix, descriptionQuery, placement string, includePrivate bool) (string, []any, error) {
	if prefix != "" && (!fileText(prefix, 255) || strings.ContainsAny(prefix, "/\\")) {
		return "", nil, ErrInvalid
	}
	var terms []string
	if descriptionQuery != "" {
		if !fileText(descriptionQuery, MaxImageDescriptionQueryBytes) {
			return "", nil, ErrInvalid
		}
		terms = imageDescriptionTerms(descriptionQuery)
		if len(terms) == 0 || len(terms) > MaxImageDescriptionQueryTerms {
			return "", nil, ErrInvalid
		}
	}
	from, err := assistantMediaSource(site, placement, includePrivate, len(terms) > 0)
	if err != nil {
		return "", nil, err
	}
	columns := "v.version_id,v.display_name"
	args := []any{s.id(site)}
	if len(terms) > 0 {
		columns += ",d.description"
		args = append(args, []byte(terms[0]))
		for _, term := range terms[1:] {
			from += ` AND EXISTS (SELECT 1 FROM image_description_terms additional
				WHERE additional.site_id=t.site_id AND additional.version_id=t.version_id AND additional.term=?)`
			args = append(args, []byte(term))
		}
	}
	if prefix != "" {
		from += " AND v.display_name LIKE ? ESCAPE '!'"
		args = append(args, literalMediaPrefix(prefix))
	}
	return "SELECT " + columns + from, args, nil
}

func scanAssistantImage(row interface{ Scan(...any) error }, includeDescription bool) (AssistantImage, error) {
	var item AssistantImage
	fields := []any{&item.VersionID, &item.Name}
	if includeDescription {
		fields = append(fields, &item.Description)
	}
	err := row.Scan(fields...)
	return item, err
}

// EditorialMediaSummaries resolves at most 100 requested versions in one query.
// Missing, foreign and inaccessible versions are omitted.
func (s *Store) EditorialMediaSummaries(ctx context.Context, siteID uuid.UUID, ids []uuid.UUID, includePrivate bool) ([]EditorialMediaVersion, error) {
	return s.editorialMediaSummaries(ctx, s.db, siteID, ids, includePrivate)
}

// EditorialImagesAvailable reports whether every version is an image of the
// site that an editor can place inline; private versions count only when
// includePrivate is set.
func (s *Store) EditorialImagesAvailable(ctx context.Context, siteID uuid.UUID, versions []uuid.UUID, includePrivate bool) (bool, error) {
	seen := make(map[uuid.UUID]bool, len(versions))
	ids := make([]uuid.UUID, 0, len(versions))
	for _, id := range versions {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for batch := range slices.Chunk(ids, MaxEditorialSummaryIDs) {
		items, err := s.EditorialMediaSummaries(ctx, siteID, batch, includePrivate)
		if err != nil {
			return false, err
		}
		if len(items) != len(batch) {
			return false, nil
		}
		for _, item := range items {
			if !IsEditorialImage(item.DetectedType) {
				return false, nil
			}
		}
	}
	return true, nil
}

func (s *Store) editorialMediaSummaries(ctx context.Context, q revisionReader, siteID uuid.UUID, ids []uuid.UUID, includePrivate bool) ([]EditorialMediaVersion, error) {
	return s.editorialMediaSummariesForAccess(ctx, q, siteID, ids, includePrivate, nil)
}

func (s *Store) editorialMediaSummariesForAccess(ctx context.Context, q revisionReader, siteID uuid.UUID, ids []uuid.UUID, allPrivate bool, privateGardens []uuid.UUID) ([]EditorialMediaVersion, error) {
	if siteID == uuid.Nil || len(ids) < 1 || len(ids) > MaxEditorialSummaryIDs {
		return nil, ErrInvalid
	}
	args := make([]any, 1, len(ids)+len(privateGardens)+1)
	args[0] = s.id(siteID)
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, ErrInvalid
		}
		if !seen[id] {
			seen[id] = true
			args = append(args, s.id(id))
		}
	}
	query := editorialMediaSelect + " AND version_id IN (" + strings.Repeat("?,", len(seen)-1) + "?)"
	if !allPrivate {
		if len(privateGardens) > 0 {
			query += " AND (v.editorial=TRUE OR v.garden_id IN (" + placeholders(len(privateGardens)) + ") OR v.all_gardens=TRUE)"
			for _, gid := range privateGardens {
				args = append(args, s.id(gid))
			}
		} else {
			query += " AND editorial=TRUE"
		}
	}
	return s.readEditorialMedia(ctx, q, query+" ORDER BY version_id DESC", args)
}

func (s *Store) readEditorialMedia(ctx context.Context, q revisionReader, query string, args []any) ([]EditorialMediaVersion, error) {
	rows, err := q.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []EditorialMediaVersion{}
	for rows.Next() {
		var item EditorialMediaVersion
		if err := rows.Scan(&item.VersionID, &item.FileID, &item.Name, &item.DetectedType, &item.Bytes, &item.GardenID, &item.AllGardens, &item.CreatedAt,
			&item.Editorial, &item.FeaturedRendition, &item.InlineRendition, &item.PublicVideo); err != nil {
			return nil, err
		}
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}

// SetMediaEditorial changes picker visibility for one site-owned version.
func (s *Store) SetMediaEditorial(ctx context.Context, siteID, versionID uuid.UUID, editorial bool) error {
	if siteID == uuid.Nil || versionID == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var current bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT editorial FROM private_file_versions
			WHERE site_id=? AND version_id=? FOR UPDATE`), s.id(siteID), s.id(versionID)).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || current == editorial {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE private_file_versions SET editorial=?
			WHERE site_id=? AND version_id=?`), editorial, s.id(siteID), s.id(versionID))
		return err
	})
}

// IsEditorialImage reports whether the detected MIME type is an image.
func IsEditorialImage(detectedType string) bool {
	return strings.HasPrefix(strings.ToLower(detectedType), "image/")
}

// checkDraftMediaTargets locks referenced version rows during draft writes so
// sharing and retraction cannot race the decision to persist a reference.
func (s *Store) checkDraftMediaTargets(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, includePrivate bool, targets map[uuid.UUID]bool) error {
	return s.checkDraftMediaTargetsForGarden(ctx, tx, siteID, uuid.Nil, includePrivate, targets)
}

// checkDraftMediaTargetsForGarden additionally enforces that newly attached media
// versions belong to gardenID or are shared across all gardens (when gardenID != uuid.Nil).
func (s *Store) checkDraftMediaTargetsForGarden(ctx context.Context, tx *sql.Tx, siteID, gardenID uuid.UUID, includePrivate bool, targets map[uuid.UUID]bool) error {
	if _, hasNil := targets[uuid.Nil]; siteID == uuid.Nil || hasNil {
		return ErrInvalid
	}
	ids := slices.Collect(maps.Keys(targets))
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	table := "private_file_versions"
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		// InnoDB locks records in access order. Use the site/version key
		// so the scan locks versions in the same order as our batches.
		table += " FORCE INDEX (PRIMARY)"
	}
	if s.engine == MariaDB {
		lock = " LOCK IN SHARE MODE"
	}
	for batch := range slices.Chunk(ids, MaxEditorialSummaryIDs) {
		args := make([]any, 1, len(batch)+1)
		args[0] = s.id(siteID)
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		query := "SELECT version_id,editorial,detected_type,garden_id,all_gardens FROM " + table +
			" WHERE site_id=? AND version_id IN (" + strings.Repeat("?,", len(batch)-1) + "?) ORDER BY version_id" + lock
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		err = validateEditorialMediaTargets(rows, len(batch), gardenID, targets, includePrivate)
		rows.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func validateEditorialMediaTargets(rows *sql.Rows, want int, gardenID uuid.UUID, targets map[uuid.UUID]bool, includePrivate bool) error {
	found := 0
	for rows.Next() {
		var id, ownerGarden uuid.UUID
		var editorial, allGardens bool
		var detectedType string
		if err := rows.Scan(&id, &editorial, &detectedType, &ownerGarden, &allGardens); err != nil {
			return err
		}
		if (!editorial && !includePrivate) || (targets[id] && !IsEditorialImage(detectedType)) {
			return ErrMediaReferenceUnavailable
		}
		if gardenID != uuid.Nil && !allGardens && ownerGarden != gardenID {
			return ErrMediaReferenceUnavailable
		}
		found++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if found != want {
		return ErrMediaReferenceUnavailable
	}
	return nil
}
