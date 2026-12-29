package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrMediaInUse reports a media file that an article revision, a download
// package or a video still references. Its immutable versions cannot be deleted.
var ErrMediaInUse = errors.New("media file is in use")

// MediaTypes are the library's type filters. Each groups the detected types
// that http.DetectContentType and the importers record; "other" is the rest.
var MediaTypes = []string{"image", "audio", "video", "document", "archive", "other"}

var mediaTypeConditions = map[string]string{
	"image": "v.detected_type LIKE 'image/%'",
	"audio": "(v.detected_type LIKE 'audio/%' OR v.detected_type='application/ogg')",
	"video": "v.detected_type LIKE 'video/%'",
	"document": "(v.detected_type LIKE 'text/%' OR v.detected_type IN ('application/pdf','application/postscript','application/rtf'," +
		"'application/msword','application/vnd.ms-excel','application/vnd.ms-powerpoint')" +
		" OR v.detected_type LIKE 'application/vnd.openxmlformats-officedocument.%'" +
		" OR v.detected_type LIKE 'application/vnd.oasis.opendocument.%')",
	"archive": "v.detected_type IN ('application/zip','application/gzip','application/x-gzip','application/x-tar'," +
		"'application/x-7z-compressed','application/x-rar-compressed','application/vnd.rar','application/x-bzip2','application/x-xz')",
}

func mediaTypeCondition(kind string) (string, bool) {
	if kind == "other" {
		known := make([]string, 0, len(mediaTypeConditions))
		for _, name := range MediaTypes[:len(MediaTypes)-1] {
			known = append(known, mediaTypeConditions[name])
		}
		return "NOT (" + strings.Join(known, " OR ") + ")", true
	}
	condition, ok := mediaTypeConditions[kind]
	return condition, ok
}

// MediaLibraryQuery selects versions of the operator's private library. With
// Files set, each logical file appears once, as its newest version, and the
// type, date and attachment filters apply to that version (attachment: to any
// version of the file). Before pages by version ID in descending order.
type MediaLibraryQuery struct {
	SiteID, FileID, Before uuid.UUID
	GardenID               uuid.UUID
	AllowedGardens         []uuid.UUID
	Limit                  int
	Files                  bool
	Type                   string
	// From and Until bound created_at; Until is exclusive. Zero values are open.
	From, Until time.Time
	Unattached  bool
	Prefix      string
	Search      string
}

// MediaLibraryItem is a version with its attachment state. Attached reports
// a reference from any article revision, download package or video (as its
// poster or subtitles); in the file view it covers every version of the file, and VersionCount counts them.
type MediaLibraryItem struct {
	MediaVersion
	Attached     bool `json:"attached"`
	VersionCount int  `json:"version_count,omitempty"`
	// Only the operator's per-file version list includes deletion reasons.
	UsedByRevision bool `json:"used_by_revision,omitempty"`
	UsedByPackage  bool `json:"used_by_package,omitempty"`
	UsedByVideo    bool `json:"used_by_video,omitempty"`
}

// Keep deletion, filtering and version usage explanations on the same predicates.
const mediaRevisionUsed = `(EXISTS (SELECT 1 FROM revision_reference_uses u WHERE u.site_id=%[1]s.site_id AND u.target_kind='media' AND u.target_id=%[1]s.version_id)
	OR EXISTS (SELECT 1 FROM revision_inline_images ri WHERE ri.site_id=%[1]s.site_id AND ri.version_id=%[1]s.version_id)
	OR EXISTS (SELECT 1 FROM revision_gallery_images rg WHERE rg.site_id=%[1]s.site_id AND rg.version_id=%[1]s.version_id))`
const mediaPackageUsed = `EXISTS (SELECT 1 FROM download_package_files pf WHERE pf.site_id=%[1]s.site_id AND pf.version_id=%[1]s.version_id)`
const mediaVideoUsed = `EXISTS (SELECT 1 FROM video_companions vc WHERE vc.site_id=%[1]s.site_id AND vc.version_id=%[1]s.version_id)`
const mediaVersionUsed = "(" + mediaRevisionUsed + " OR " + mediaPackageUsed + " OR " + mediaVideoUsed + ")"

func mediaUsed(alias string) string {
	return strings.ReplaceAll(mediaVersionUsed, "%[1]s", alias)
}

// newestMediaVersion keeps only the newest version of each file: the latest
// created_at, with the larger version ID breaking ties.
const newestMediaVersion = " AND " + mediaIsNewest
const mediaIsNewest = `NOT EXISTS (SELECT 1 FROM private_file_versions n WHERE n.site_id=v.site_id AND n.file_id=v.file_id
	AND (n.created_at>v.created_at OR (n.created_at=v.created_at AND n.version_id>v.version_id)))`

// MediaLibrary pages the private library. The site filter is always applied in SQL.
func (s *Store) MediaLibrary(ctx context.Context, q MediaLibraryQuery) ([]MediaLibraryItem, error) {
	if q.SiteID == uuid.Nil || q.Limit < 1 || q.Limit > 101 || (q.Files && q.FileID != uuid.Nil) ||
		(!q.From.IsZero() && !q.Until.IsZero() && !q.From.Before(q.Until)) ||
		(q.Prefix != "" && (!fileText(q.Prefix, 255) || strings.ContainsAny(q.Prefix, "/\\"))) ||
		(q.Search != "" && (!fileText(q.Search, 255) || strings.ContainsAny(q.Search, "/\\"))) {
		return nil, ErrInvalid
	}
	used := mediaUsed("v")
	versionCount := "0"
	if q.Files {
		used = `EXISTS (SELECT 1 FROM private_file_versions w WHERE w.site_id=v.site_id AND w.file_id=v.file_id AND ` + mediaUsed("w") + `)`
		versionCount = `(SELECT COUNT(*) FROM private_file_versions c WHERE c.site_id=v.site_id AND c.file_id=v.file_id)`
	}
	usageColumns := used
	if q.FileID != uuid.Nil {
		usageColumns = strings.ReplaceAll(mediaRevisionUsed+","+mediaPackageUsed+","+mediaVideoUsed, "%[1]s", "v")
	}
	query := `SELECT v.version_id,v.file_id,v.checksum,v.byte_length,v.detected_type,v.display_name,v.garden_id,v.all_gardens,v.uploaded_by,v.created_at,v.editorial,
		EXISTS (SELECT 1 FROM public_featured_media f WHERE f.site_id=v.site_id AND f.version_id=v.version_id),
		EXISTS (SELECT 1 FROM public_inline_media f WHERE f.site_id=v.site_id AND f.version_id=v.version_id),
		EXISTS (SELECT 1 FROM public_video_media p WHERE p.site_id=v.site_id AND p.version_id=v.version_id),
		` + usageColumns + `,` + versionCount + `
		FROM private_file_versions v WHERE v.site_id=?`
	args := []any{s.id(q.SiteID)}
	if q.GardenID != uuid.Nil {
		query += " AND (v.garden_id=? OR v.all_gardens=TRUE)"
		args = append(args, s.id(q.GardenID))
	} else if len(q.AllowedGardens) > 0 {
		query += " AND (v.garden_id IN (" + placeholders(len(q.AllowedGardens)) + ") OR v.all_gardens=TRUE)"
		for _, gid := range q.AllowedGardens {
			args = append(args, s.id(gid))
		}
	}
	if q.FileID != uuid.Nil {
		query += " AND v.file_id=?"
		args = append(args, s.id(q.FileID))
	}
	if q.Files {
		query += newestMediaVersion
	}
	if q.Type != "" {
		condition, ok := mediaTypeCondition(q.Type)
		if !ok {
			return nil, ErrInvalid
		}
		query += " AND " + condition
	}
	if !q.From.IsZero() {
		query += " AND v.created_at>=?"
		args = append(args, q.From.UTC())
	}
	if !q.Until.IsZero() {
		query += " AND v.created_at<?"
		args = append(args, q.Until.UTC())
	}
	if q.Unattached {
		query += " AND NOT " + used
	}
	if q.Prefix != "" {
		query += " AND v.display_name LIKE ? ESCAPE '!'"
		args = append(args, literalMediaPrefix(q.Prefix))
	}
	if q.Search != "" {
		like := literalMediaContains(q.Search)
		query += mediaSearchPredicate
		args = append(args, like, like, like, like)
	}
	if q.Before != uuid.Nil {
		query += " AND v.version_id<?"
		args = append(args, s.id(q.Before))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY v.version_id DESC LIMIT ?"), append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]MediaLibraryItem, 0, q.Limit)
	for rows.Next() {
		var item MediaLibraryItem
		var uploadedBy uuid.NullUUID
		columns := []any{&item.ID, &item.FileID, &item.Checksum, &item.Size, &item.ContentType, &item.Name, &item.GardenID, &item.AllGardens, &uploadedBy, &item.CreatedAt,
			&item.Editorial, &item.FeaturedRendition, &item.InlineRendition, &item.PublicVideo}
		if q.FileID != uuid.Nil {
			columns = append(columns, &item.UsedByRevision, &item.UsedByPackage, &item.UsedByVideo)
		} else {
			columns = append(columns, &item.Attached)
		}
		err = rows.Scan(append(columns, &item.VersionCount)...)
		item.Attached = item.Attached || item.UsedByRevision || item.UsedByPackage || item.UsedByVideo
		if err != nil {
			return nil, err
		}
		item.UploadedBy = uploadedBy.UUID
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}

// MediaMonth counts the logical files whose newest version was created in a UTC month.
type MediaMonth struct {
	Month string `json:"month"`
	Files int    `json:"files"`
}

// MediaLibraryMonths lists the months of the library's date filter, newest
// first. Months are bucketed in Go so every engine uses UTC the same way.
func (s *Store) MediaLibraryMonths(ctx context.Context, site uuid.UUID) ([]MediaMonth, error) {
	return s.MediaLibraryMonthsForGarden(ctx, site, uuid.Nil, nil)
}

// MediaLibraryMonthsForGarden lists the months of the library's date filter
// visible within a garden (or a caller's allowed gardens).
func (s *Store) MediaLibraryMonthsForGarden(ctx context.Context, site, gardenID uuid.UUID, allowedGardens []uuid.UUID) ([]MediaMonth, error) {
	if site == uuid.Nil {
		return nil, ErrInvalid
	}
	query := `SELECT v.created_at FROM private_file_versions v WHERE v.site_id=?`
	args := []any{s.id(site)}
	if gardenID != uuid.Nil {
		query += " AND (v.garden_id=? OR v.all_gardens=TRUE)"
		args = append(args, s.id(gardenID))
	} else if len(allowedGardens) > 0 {
		query += " AND (v.garden_id IN (" + placeholders(len(allowedGardens)) + ") OR v.all_gardens=TRUE)"
		for _, gid := range allowedGardens {
			args = append(args, s.id(gid))
		}
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+newestMediaVersion), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var created time.Time
		if err := rows.Scan(&created); err != nil {
			return nil, err
		}
		counts[created.UTC().Format("2006-01")]++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	months := make([]MediaMonth, 0, len(counts))
	for month, files := range counts {
		months = append(months, MediaMonth{Month: month, Files: files})
	}
	slices.SortFunc(months, func(a, b MediaMonth) int { return strings.Compare(b.Month, a.Month) })
	return months, nil
}

// DeleteMediaFile removes a logical file and all its versions with the records
// they own: rights history, descriptions, library texts, prepared public
// renditions, video playback and the receipts of the image jobs that produced
// them. A file that any revision, download package or video references returns
// ErrMediaInUse.
// The content-addressed bytes stay in the private file store.
func (s *Store) DeleteMediaFile(ctx context.Context, site, file uuid.UUID) error {
	return s.deleteMedia(ctx, site, file, uuid.Nil, true)
}

// RetireMediaVersion checks whether an obsolete version can be removed.
// Only apply removes its records and starts the grace period for its blobs.
func (s *Store) RetireMediaVersion(ctx context.Context, site, file, version uuid.UUID, apply bool) error {
	if version == uuid.Nil {
		return ErrInvalid
	}
	return s.deleteMedia(ctx, site, file, version, apply)
}

func (s *Store) deleteMedia(ctx context.Context, site, file, version uuid.UUID, apply bool) error {
	if site == uuid.Nil || file == uuid.Nil {
		return ErrInvalid
	}
	siteID, fileID := s.id(site), s.id(file)
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		// Draft writes take shared locks on referenced versions in version ID
		// order; lock the file's versions exclusively in the same order.
		table := "private_file_versions"
		if s.engine != PostgreSQL {
			table += " FORCE INDEX (PRIMARY)"
		}
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT version_id FROM `+table+`
			WHERE site_id=? AND file_id=? ORDER BY version_id FOR UPDATE`), siteID, fileID)
		if err != nil {
			return err
		}
		var versions []uuid.UUID
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			versions = append(versions, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(versions) == 0 {
			return ErrNotFound
		}
		slices.SortFunc(versions, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		if err := s.checkReferenceUsageReady(ctx, tx, site); err != nil {
			return err
		}
		filter := "v.site_id=? AND v.file_id=?"
		args := []any{siteID, fileID}
		held := mediaUsed("v")
		if version != uuid.Nil {
			if !slices.Contains(versions, version) {
				return ErrNotFound
			}
			versions = []uuid.UUID{version}
			filter += " AND v.version_id=?"
			args = append(args, s.id(version))
			// Keep the library's current version even when it is unattached.
			held += " OR " + mediaIsNewest
		}
		var used bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM private_file_versions v
			WHERE `+filter+` AND (`+held+`))`), args...).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrMediaInUse
		}
		if !apply {
			return nil
		}
		// The bytes stay; their release time starts the media prune's grace period.
		blobs, err := s.mediaFileBlobs(ctx, tx, filter, args)
		if err != nil {
			return err
		}
		ids := make([]any, 0, len(versions)+1)
		ids = append(ids, siteID)
		for _, id := range versions {
			ids = append(ids, s.id(id))
		}
		in := " IN (" + strings.Repeat("?,", len(versions)-1) + "?)"
		for _, name := range []string{"media_texts", "media_rights", "public_featured_media", "public_inline_media", "public_video_media", "image_jobs"} {
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM `+name+` WHERE site_id=? AND version_id`+in), ids...); err != nil {
				return err
			}
		}
		// Image descriptions, their search terms and a video's companions cascade with the versions.
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM private_file_versions WHERE site_id=? AND version_id`+in), ids...); err != nil {
			return err
		}
		return s.releaseBlobs(ctx, tx, blobs)
	})
}

const (
	MaxMediaAltBytes     = 2048
	MaxMediaCaptionBytes = 8192
)

// MediaTexts are a version's library defaults for one content language: the
// alt text and caption an editor starts from when inserting the image. Each
// occurrence in an article keeps its own copy.
type MediaTexts struct {
	Locale   string `json:"locale"`
	Alt      string `json:"alt"`
	Caption  string `json:"caption"`
	Revision int64  `json:"revision"`
}

func validMediaText(text string, limit int) bool {
	return len(text) <= limit && portableText(text) && strings.IndexFunc(text, func(r rune) bool {
		return r < 0x20 && r != '\n' && r != '\r' && r != '\t' || r == 0x7f
	}) < 0
}

// GetMediaTexts returns revision zero when the version has no texts for the locale.
// The version may be any file type, so documents can keep captions too.
func (s *Store) GetMediaTexts(ctx context.Context, site, version uuid.UUID, locale string) (MediaTexts, error) {
	return s.getMediaTexts(ctx, s.db, site, version, locale)
}

func (s *Store) getMediaTexts(ctx context.Context, reader rowQueryer, site, version uuid.UUID, locale string) (MediaTexts, error) {
	locale, err := normalizeLocale(locale)
	if err != nil || site == uuid.Nil || version == uuid.Nil {
		return MediaTexts{}, ErrInvalid
	}
	result := MediaTexts{Locale: locale}
	var found int
	err = reader.QueryRowContext(ctx, s.bind(`SELECT 1,COALESCE(t.alt,''),COALESCE(t.caption,''),COALESCE(t.revision,0)
		FROM private_file_versions v LEFT JOIN media_texts t
		ON t.site_id=v.site_id AND t.version_id=v.version_id AND t.locale=?
		WHERE v.site_id=? AND v.version_id=?`), locale, s.id(site), s.id(version)).
		Scan(&found, &result.Alt, &result.Caption, &result.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return MediaTexts{}, ErrNotFound
	}
	return result, err
}

// SetMediaTexts replaces a version's texts for one locale when expectedRevision
// matches. A conflict returns ErrConflict with the current revision. Clearing
// both texts keeps the revision for later conflict checks.
func (s *Store) setMediaTextsTx(ctx context.Context, tx *sql.Tx, site, version uuid.UUID, locale string, expectedRevision int64, alt, caption string) (MediaTexts, error) {
	alt, caption = strings.TrimSpace(alt), strings.TrimSpace(caption)
	locale, err := normalizeLocale(locale)
	if err != nil || site == uuid.Nil || version == uuid.Nil || expectedRevision < 0 ||
		!validMediaText(alt, MaxMediaAltBytes) || !validMediaText(caption, MaxMediaCaptionBytes) {
		return MediaTexts{}, ErrInvalid
	}
	siteID, versionID := s.id(site), s.id(version)
	// The parent row serializes even the first write for a locale.
	var found int
	err = tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM private_file_versions
			WHERE site_id=? AND version_id=? FOR UPDATE`), siteID, versionID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return MediaTexts{}, ErrNotFound
	}
	if err != nil {
		return MediaTexts{}, err
	}
	previous := MediaTexts{Locale: locale}
	err = tx.QueryRowContext(ctx, s.bind(`SELECT alt,caption,revision FROM media_texts
			WHERE site_id=? AND version_id=? AND locale=?`), siteID, versionID, locale).
		Scan(&previous.Alt, &previous.Caption, &previous.Revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return MediaTexts{}, err
	}
	if previous.Revision != expectedRevision {
		result := MediaTexts{Locale: locale, Revision: previous.Revision}
		return result, ErrConflict
	}
	if previous.Revision > 0 && previous.Alt == alt && previous.Caption == caption {
		return previous, nil
	}
	result := MediaTexts{Locale: locale, Alt: alt, Caption: caption, Revision: previous.Revision + 1}
	if previous.Revision == 0 {
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO media_texts (site_id,version_id,locale,alt,caption,revision)
				VALUES (?,?,?,?,?,?)`), siteID, versionID, locale, alt, caption, result.Revision)
	} else {
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE media_texts SET alt=?,caption=?,revision=?
				WHERE site_id=? AND version_id=? AND locale=?`), alt, caption, result.Revision, siteID, versionID, locale)
	}
	return result, err
}

// SetMediaTexts replaces a version's localized alt text and caption under native CAS.
func (s *Store) SetMediaTexts(ctx context.Context, site, version uuid.UUID, locale string, expectedRevision int64, alt, caption string) (MediaTexts, error) {
	var result MediaTexts
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.setMediaTextsTx(ctx, tx, site, version, locale, expectedRevision, alt, caption)
		return err
	})
	if err != nil && !errors.Is(err, ErrConflict) {
		return MediaTexts{}, err
	}
	return result, err
}
