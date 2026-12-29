package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/mp4"
)

// SubtitlesMediaType is the detected type of a WebVTT original.
const SubtitlesMediaType = "text/vtt"

const (
	// MaxVideoSubtitles bounds the WebVTT tracks of one video.
	MaxVideoSubtitles = 32
	// MaxVideoLabel is the length of a subtitle label in characters.
	MaxVideoLabel = 100
)

// ErrVideoPoster reports a poster that is not an image approved for inline delivery.
var ErrVideoPoster = fmt.Errorf("%w: the poster must be an image with an approved inline rendition", ErrInvalid)

// ErrVideoSubtitles reports a subtitle file that is not WebVTT.
var ErrVideoSubtitles = fmt.Errorf("%w: subtitles must be WebVTT files", ErrInvalid)

// PublicVideo is what an approved MP4's own headers declare.
type PublicVideo struct {
	Width      int   `json:"width"`
	Height     int   `json:"height"`
	DurationMS int64 `json:"duration_ms"`
}

// SetPublicVideo lets published articles that select this exact original MP4
// play it, or withdraws that permission when video is nil. Sharing a version
// with editors never grants playback. The byte route and every page read the
// same row, so a withdrawal is visible at the next request.
func (s *Store) SetPublicVideo(ctx context.Context, site, version uuid.UUID, video *PublicVideo) error {
	if site == uuid.Nil || version == uuid.Nil || video != nil && (video.Width < 1 || video.Height < 1 || video.DurationMS < 1) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockVideo(ctx, tx, site, version); err != nil {
			return err
		}
		removed, err := tx.ExecContext(ctx, s.bind(`DELETE FROM public_video_media WHERE site_id=? AND version_id=?`), s.id(site), s.id(version))
		if err != nil {
			return err
		}
		if video == nil {
			if n, err := removed.RowsAffected(); err != nil || n == 0 {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO public_video_media (site_id,version_id,width,height,duration_ms)
			VALUES (?,?,?,?,?)`), s.id(site), s.id(version), video.Width, video.Height, video.DurationMS); err != nil {
			return err
		}
		// A single approval may affect articles and collections in every locale.
		return s.advanceSettingsGeneration(ctx, tx, site)
	})
}

func (s *Store) lockVideo(ctx context.Context, tx *sql.Tx, site, version uuid.UUID) (uuid.UUID, error) {
	var detected string
	var gardenID uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT detected_type,garden_id FROM private_file_versions
		WHERE site_id=? AND version_id=? FOR UPDATE`), s.id(site), s.id(version)).Scan(&detected, &gardenID)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	if detected != mp4.MediaType {
		return uuid.Nil, ErrInvalid
	}
	return gardenID, nil
}

// VideoSubtitles is one WebVTT file shown with a video: Locale is the language
// of its text and Label its name in the player's menu.
type VideoSubtitles struct {
	VersionID uuid.UUID `json:"version_id"`
	Locale    string    `json:"locale"`
	Label     string    `json:"label"`
	Kind      string    `json:"kind,omitempty"`
}

// VideoCompanions are the poster image and the subtitles of one video version.
// They belong to the file, so every article that plays it shows them.
type VideoCompanions struct {
	Revision        string           `json:"revision,omitempty"`
	PosterVersionID *uuid.UUID       `json:"poster_version_id"`
	Subtitles       []VideoSubtitles `json:"subtitles"`
}

// SelectionRevision identifies the stored selection independently of image approval.
func (c VideoCompanions) SelectionRevision() string {
	c.Revision = ""
	raw, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func compareVideoTracks(a, b VideoSubtitles) int {
	if a.Locale == b.Locale {
		return strings.Compare(a.Kind, b.Kind)
	}
	return strings.Compare(a.Locale, b.Locale)
}

// Normalized returns the companions in their stored form, or ErrInvalid.
func (c VideoCompanions) Normalized() (VideoCompanions, error) {
	if c.PosterVersionID != nil && *c.PosterVersionID == uuid.Nil || len(c.Subtitles) > MaxVideoSubtitles {
		return VideoCompanions{}, ErrInvalid
	}
	out := VideoCompanions{Revision: c.Revision, PosterVersionID: c.PosterVersionID, Subtitles: make([]VideoSubtitles, 0, len(c.Subtitles))}
	type trackKey struct{ locale, kind string }
	seen := make(map[trackKey]bool, len(c.Subtitles))
	for _, track := range c.Subtitles {
		locale, err := normalizeLocale(track.Locale)
		label := strings.TrimSpace(track.Label)
		if track.Kind == "" {
			track.Kind = "subtitles"
		}
		key := trackKey{locale, track.Kind}
		if err != nil || track.VersionID == uuid.Nil || seen[key] || track.Kind != "subtitles" && track.Kind != "captions" || label == "" || !portableText(label) ||
			utf8.RuneCountInString(label) > MaxVideoLabel || strings.ContainsFunc(label, unicode.IsControl) {
			return VideoCompanions{}, ErrInvalid
		}
		seen[key] = true
		out.Subtitles = append(out.Subtitles, VideoSubtitles{VersionID: track.VersionID, Locale: locale, Label: label, Kind: track.Kind})
	}
	slices.SortFunc(out.Subtitles, compareVideoTracks)
	return out, nil
}

func (c VideoCompanions) equal(other VideoCompanions) bool {
	samePoster := c.PosterVersionID == nil && other.PosterVersionID == nil ||
		c.PosterVersionID != nil && other.PosterVersionID != nil && *c.PosterVersionID == *other.PosterVersionID
	return samePoster && slices.Equal(c.Subtitles, other.Subtitles)
}

// VideoCompanions reads the poster and subtitles chosen for a video version.
func (s *Store) VideoCompanions(ctx context.Context, site, version uuid.UUID) (VideoCompanions, error) {
	if site == uuid.Nil || version == uuid.Nil {
		return VideoCompanions{}, ErrInvalid
	}
	source, err := s.PrivateFileBlob(ctx, site, version)
	if err != nil {
		return VideoCompanions{}, err
	}
	if source.ContentType != mp4.MediaType {
		return VideoCompanions{}, ErrInvalid
	}
	return s.videoCompanions(ctx, s.db, site, version)
}

func (s *Store) videoCompanions(ctx context.Context, q revisionReader, site, version uuid.UUID) (VideoCompanions, error) {
	companions := VideoCompanions{Subtitles: []VideoSubtitles{}}
	rows, err := q.QueryContext(ctx, s.bind(`SELECT kind,locale,label,version_id FROM video_companions
		WHERE site_id=? AND video_version_id=? ORDER BY kind,locale`), s.id(site), s.id(version))
	if err != nil {
		return VideoCompanions{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var track VideoSubtitles
		if err := rows.Scan(&kind, &track.Locale, &track.Label, &track.VersionID); err != nil {
			return VideoCompanions{}, err
		}
		if kind == "poster" {
			companions.PosterVersionID = &track.VersionID
		} else {
			track.Kind = kind
			companions.Subtitles = append(companions.Subtitles, track)
		}
	}
	// Database collations can differ from the ordering used by Normalized.
	slices.SortFunc(companions.Subtitles, compareVideoTracks)
	companions.Revision = companions.SelectionRevision()
	return companions, rows.Err()
}

// SetVideoCompanions replaces the poster and subtitles of a video version. The
// caller checks the content of the subtitle files. Choosing a file here allows
// its public delivery with this video only, while the video itself is approved.
func (s *Store) SetVideoCompanions(ctx context.Context, site, version uuid.UUID, companions VideoCompanions) error {
	companions, err := companions.Normalized()
	if err != nil || site == uuid.Nil || version == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		videoGardenID, err := s.lockVideo(ctx, tx, site, version)
		if err != nil {
			return err
		}
		current, err := s.videoCompanions(ctx, tx, site, version)
		if err != nil {
			return err
		}
		// Older callers replace unconditionally. Desk sends the revision it opened.
		if companions.Revision != "" && companions.Revision != current.Revision {
			return ErrConflict
		}
		if current.equal(companions) {
			return nil
		}
		if err := s.checkVideoCompanions(ctx, tx, site, videoGardenID, companions, current); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM video_companions WHERE site_id=? AND video_version_id=?`), s.id(site), s.id(version)); err != nil {
			return err
		}
		insert := func(kind, locale, label string, file uuid.UUID) error {
			_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO video_companions (site_id,video_version_id,kind,locale,version_id,label)
				VALUES (?,?,?,?,?,?)`), s.id(site), s.id(version), kind, locale, s.id(file), label)
			return err
		}
		if companions.PosterVersionID != nil {
			if err := insert("poster", "", "", *companions.PosterVersionID); err != nil {
				return err
			}
		}
		for _, track := range companions.Subtitles {
			if err := insert(track.Kind, track.Locale, track.Label, track.VersionID); err != nil {
				return err
			}
		}
		return s.advanceSettingsGeneration(ctx, tx, site)
	})
}

// checkVideoCompanions locks the chosen files against deletion in version ID order.
func (s *Store) checkVideoCompanions(ctx context.Context, tx *sql.Tx, site, videoGardenID uuid.UUID, companions, current VideoCompanions) error {
	subtitles := make(map[uuid.UUID]bool, len(companions.Subtitles)+1)
	for _, track := range companions.Subtitles {
		subtitles[track.VersionID] = true
	}
	if poster := companions.PosterVersionID; poster != nil {
		if subtitles[*poster] {
			return ErrVideoPoster
		}
		subtitles[*poster] = false
	}
	existing := make(map[uuid.UUID]bool, len(current.Subtitles)+1)
	if current.PosterVersionID != nil {
		existing[*current.PosterVersionID] = true
	}
	for _, track := range current.Subtitles {
		existing[track.VersionID] = true
	}
	ids := slices.SortedFunc(maps.Keys(subtitles), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for _, id := range ids {
		var detected string
		var compGardenID uuid.UUID
		var allGardens, approved bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT v.detected_type,v.garden_id,v.all_gardens,
			EXISTS (SELECT 1 FROM public_inline_media f WHERE f.site_id=v.site_id AND f.version_id=v.version_id)
			FROM private_file_versions v WHERE v.site_id=? AND v.version_id=? FOR UPDATE`), s.id(site), s.id(id)).
			Scan(&detected, &compGardenID, &allGardens, &approved)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if subtitles[id] && detected != SubtitlesMediaType {
			return ErrVideoSubtitles
		}
		// Keeping a withdrawn poster does not restore its inline approval.
		if !subtitles[id] && !approved && (current.PosterVersionID == nil || *current.PosterVersionID != id) {
			return ErrVideoPoster
		}
		// Newly attached companion files must belong to the video's garden or be shared across all gardens.
		if !existing[id] && !allGardens && compGardenID != videoGardenID {
			return ErrForbidden
		}
	}
	return nil
}

// advancePosterGeneration renews cached pages whose video shows this image as
// its poster after the image's inline approval changes.
func (s *Store) advancePosterGeneration(ctx context.Context, tx *sql.Tx, site, image uuid.UUID) error {
	var poster bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM video_companions
		WHERE site_id=? AND version_id=? AND kind='poster')`), s.id(site), s.id(image)).Scan(&poster)
	if err != nil || !poster {
		return err
	}
	return s.advanceSettingsGeneration(ctx, tx, site)
}

// videoTargets lists the distinct versions that values select in video fields.
func videoTargets(fields map[uuid.UUID]FieldDefinition, values []FieldValue) []uuid.UUID {
	var targets []uuid.UUID
	for _, v := range values {
		if v.Reference != nil && fields[v.FieldID].ReferenceEditor == "video" && !slices.Contains(targets, *v.Reference) {
			targets = append(targets, *v.Reference)
		}
	}
	return targets
}

// validateVideoFields checks the immutable detected type of every selected
// video, also for imports, restored revisions and copied fields. Playback
// permission is not required: withdrawing it hides a player but keeps the
// draft editable.
func (s *Store) validateVideoFields(ctx context.Context, tx *sql.Tx, site uuid.UUID, fields []FieldDefinition, values []FieldValue) error {
	videos := make(map[uuid.UUID]FieldDefinition)
	for _, f := range fields {
		if f.ReferenceEditor == "video" {
			videos[f.ID] = f
		}
	}
	for batch := range slices.Chunk(videoTargets(videos, values), MaxEditorialSummaryIDs) {
		args := make([]any, 0, len(batch)+2)
		args = append(args, s.id(site), mp4.MediaType)
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		var found int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM private_file_versions WHERE site_id=?
			AND detected_type=? AND version_id IN (`+strings.Repeat("?,", len(batch)-1)+"?)"), args...).Scan(&found); err != nil {
			return err
		}
		if found != len(batch) {
			return ErrMediaReferenceUnavailable
		}
	}
	return nil
}

// themeVideos resolves the approved videos that values select, with the
// posters and subtitles public pages may show. Others are left out.
func (s *Store) themeVideos(ctx context.Context, tx *sql.Tx, item PublishedItem, visible map[uuid.UUID]FieldDefinition, values []FieldValue) (map[uuid.UUID]content.BlockVideo, error) {
	videos := make(map[uuid.UUID]content.BlockVideo)
	for batch := range slices.Chunk(videoTargets(visible, values), MaxEditorialSummaryIDs) {
		args := make([]any, 0, len(batch)+1)
		args = append(args, s.id(item.SiteID))
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		query := `SELECT p.version_id,p.width,p.height,p.duration_ms,COALESCE(c.kind,''),COALESCE(c.locale,''),COALESCE(c.label,''),
			c.version_id,COALESCE(f.media_type,'')
			FROM public_video_media p
			LEFT JOIN video_companions c ON c.site_id=p.site_id AND c.video_version_id=p.version_id
			LEFT JOIN public_inline_media f ON c.kind='poster' AND f.site_id=c.site_id AND f.version_id=c.version_id
			WHERE p.site_id=? AND p.version_id IN (` + strings.Repeat("?,", len(batch)-1) + `?) ORDER BY p.version_id,c.kind,c.locale`
		started := time.Now()
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		diagnostics.SQL(ctx, "public_videos", query, started)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id uuid.UUID
			var companion uuid.NullUUID
			var video content.BlockVideo
			var durationMS int64
			var kind, locale, label, posterType string
			if err := rows.Scan(&id, &video.Width, &video.Height, &durationMS, &kind, &locale, &label, &companion, &posterType); err != nil {
				rows.Close()
				return nil, err
			}
			if known, ok := videos[id]; ok {
				video = known
			} else {
				video.URL, video.Duration = content.VideoPath(item.ContentID, id), time.Duration(durationMS)*time.Millisecond
			}
			switch {
			case kind == "poster" && posterType != "":
				video.PosterURL = content.VideoPosterPath(item.ContentID, id, companion.UUID, posterType)
			case kind == "subtitles" || kind == "captions":
				track := content.VideoSubtitles{Kind: kind, URL: content.VideoSubtitlesPath(item.ContentID, id, companion.UUID), Locale: locale, Label: label}
				// The language of the page comes first in the player's menu.
				if locale == item.Locale {
					video.Subtitles = slices.Insert(video.Subtitles, 0, track)
				} else {
					video.Subtitles = append(video.Subtitles, track)
				}
			}
			videos[id] = video
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return videos, nil
}

// PublishedVideo authorizes one request for a video's bytes, including every
// seek: the article's current publication must select this exact version in a
// public field, and the operator must allow its playback. A draft, an ordinary
// file field or a hidden row grants nothing.
func (s *Store) PublishedVideo(ctx context.Context, site, host, article, version uuid.UUID) (PrivateFileVersion, error) {
	var file PrivateFileVersion
	err := s.publishedVideo(ctx, site, host, article, version, func(tx *sql.Tx) error {
		file = PrivateFileVersion{ID: version}
		return tx.QueryRowContext(ctx, s.bind(`SELECT checksum,byte_length,detected_type FROM private_file_versions
			WHERE site_id=? AND version_id=?`), s.id(site), s.id(version)).Scan(&file.Checksum, &file.Size, &file.ContentType)
	})
	if err != nil {
		return PrivateFileVersion{}, err
	}
	return file, nil
}

// PublishedVideoPoster authorizes the approved inline rendition of a published
// video's poster.
func (s *Store) PublishedVideoPoster(ctx context.Context, site, host, article, video, poster uuid.UUID) (FeaturedRendition, error) {
	var rendition FeaturedRendition
	err := s.publishedVideo(ctx, site, host, article, video, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, s.bind(`SELECT f.checksum,f.byte_length,f.width,f.height,f.media_type FROM video_companions c
			JOIN public_inline_media f ON f.site_id=c.site_id AND f.version_id=c.version_id
			WHERE c.site_id=? AND c.video_version_id=? AND c.kind='poster' AND c.version_id=?`), s.id(site), s.id(video), s.id(poster)).
			Scan(&rendition.Checksum, &rendition.Size, &rendition.Width, &rendition.Height, &rendition.MediaType)
	})
	if err != nil {
		return FeaturedRendition{}, err
	}
	return rendition, nil
}

// PublishedVideoSubtitles authorizes a subtitle file of a published video.
func (s *Store) PublishedVideoSubtitles(ctx context.Context, site, host, article, video, subtitles uuid.UUID) (PrivateFileVersion, error) {
	var file PrivateFileVersion
	err := s.publishedVideo(ctx, site, host, article, video, func(tx *sql.Tx) error {
		file = PrivateFileVersion{ID: subtitles}
		return tx.QueryRowContext(ctx, s.bind(`SELECT v.checksum,v.byte_length,v.detected_type FROM private_file_versions v
			WHERE v.site_id=? AND v.version_id=? AND EXISTS (SELECT 1 FROM video_companions c WHERE c.site_id=v.site_id
				AND c.video_version_id=? AND c.kind IN ('subtitles','captions') AND c.version_id=v.version_id)`), s.id(site), s.id(subtitles), s.id(video)).
			Scan(&file.Checksum, &file.Size, &file.ContentType)
	})
	if err != nil {
		return PrivateFileVersion{}, err
	}
	return file, nil
}

// publishedVideo runs read in the snapshot that authorized the video: the
// canonical publication, the playback permission, and both the retained and
// the active field policy.
func (s *Store) publishedVideo(ctx context.Context, site, host, article, version uuid.UUID, read func(*sql.Tx) error) error {
	if site == uuid.Nil || host == uuid.Nil || article == uuid.Nil || version == uuid.Nil {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	item := PublishedItem{SiteID: site, ContentID: article}
	var retained, active int64
	err = tx.QueryRowContext(ctx, s.bind(`SELECT p.host_id,p.type_id,a.revision,a.schema_version,t.active_schema_version FROM published_items p`+
		canonicalPublicationJoins+`
		JOIN public_video_media v ON v.site_id=p.site_id AND v.version_id=?
		WHERE p.site_id=? AND `+publicMediaHostSQL+` AND p.content_id=? AND p.visibility='public'`), s.id(version), s.id(site), s.id(host), s.id(host), s.id(article)).
		Scan(&item.HostID, &item.TypeID, &item.Revision, &retained, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	before, now, err := s.themeFieldSchemas(ctx, tx, item.TypeID, retained, active)
	if err != nil {
		return err
	}
	values, err := s.revisionThemeValues(ctx, tx, item, before, "public_video_fields")
	if err != nil {
		return err
	}
	if !slices.Contains(videoTargets(visibleThemeFields(before, now), values), version) {
		return ErrNotFound
	}
	if err := read(tx); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return tx.Commit()
}
