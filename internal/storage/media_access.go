package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// AuthorizeMediaVersionChange checks whether acc (acting as actorID) may mutate
// a media version's non-localized state (description, editorial sharing, video
// companions):
//   - An unrestricted media manager for the file's garden (Place(CapMedia, PlaceIn(garden)))
//     is always allowed.
//   - A language- or content-type-limited media account may change only its own
//     upload (uploaded_by == actorID), and only while no page outside its limits
//     (and no download package or site SEO setting) uses that version.
func (s *Store) AuthorizeMediaVersionChange(ctx context.Context, siteID, versionID, actorID uuid.UUID, acc Access) error {
	if siteID == uuid.Nil || versionID == uuid.Nil {
		return ErrInvalid
	}
	return s.authorizeMediaVersionChange(ctx, s.db, siteID, versionID, actorID, acc, "")
}

func (s *Store) authorizeMediaVersionChangeTx(ctx context.Context, tx *sql.Tx, siteID, versionID, actorID uuid.UUID, acc Access) error {
	return s.authorizeMediaVersionChange(ctx, tx, siteID, versionID, actorID, acc, " FOR UPDATE")
}

func (s *Store) authorizeMediaVersionChange(ctx context.Context, q revisionReader, siteID, versionID, actorID uuid.UUID, acc Access, lock string) error {
	var gardenID uuid.UUID
	var uploadedBy uuid.NullUUID
	err := q.QueryRowContext(ctx, s.bind(`SELECT garden_id,uploaded_by FROM private_file_versions
		WHERE site_id=? AND version_id=?`+lock), s.id(siteID), s.id(versionID)).Scan(&gardenID, &uploadedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if acc.Place(CapMedia, PlaceIn(gardenID)) {
		return nil
	}
	if !acc.MediaIn(PlaceIn(gardenID)) {
		return ErrForbidden
	}
	if actorID == uuid.Nil || !uploadedBy.Valid || uploadedBy.UUID != actorID {
		return ErrForbidden
	}
	outside, err := s.mediaVersionOutsideAccess(ctx, q, siteID, versionID, actorID, acc)
	if err != nil {
		return err
	}
	if outside {
		return ErrForbidden
	}
	return nil
}

// AuthorizeMediaFileChange checks whether acc (acting as actorID) may replace or
// delete a logical media file:
//   - An unrestricted media manager for the file's garden is always allowed.
//   - A language- or content-type-limited media account may replace or delete only
//     a file whose versions were all uploaded by actorID and where no version is
//     used by any page outside its limits (or by a download package / site SEO).
func (s *Store) AuthorizeMediaFileChange(ctx context.Context, siteID, fileID, actorID uuid.UUID, acc Access) error {
	if siteID == uuid.Nil || fileID == uuid.Nil {
		return ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT version_id,garden_id,uploaded_by FROM private_file_versions
		WHERE site_id=? AND file_id=?`), s.id(siteID), s.id(fileID))
	if err != nil {
		return err
	}
	defer rows.Close()
	var gardenID uuid.UUID
	var versions []uuid.UUID
	allOwn := actorID != uuid.Nil
	for rows.Next() {
		var vid, gid uuid.UUID
		var uploadedBy uuid.NullUUID
		if err := rows.Scan(&vid, &gid, &uploadedBy); err != nil {
			return err
		}
		gardenID = gid
		versions = append(versions, vid)
		if !uploadedBy.Valid || uploadedBy.UUID != actorID {
			allOwn = false
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(versions) == 0 {
		return ErrNotFound
	}
	if acc.Place(CapMedia, PlaceIn(gardenID)) {
		return nil
	}
	if !acc.MediaIn(PlaceIn(gardenID)) || !allOwn {
		return ErrForbidden
	}
	for _, vid := range versions {
		outside, err := s.mediaVersionOutsideAccess(ctx, s.db, siteID, vid, actorID, acc)
		if err != nil {
			return err
		}
		if outside {
			return ErrForbidden
		}
	}
	return nil
}

func (s *Store) mediaVersionOutsideAccess(ctx context.Context, q revisionReader, siteID, versionID, actorID uuid.UUID, acc Access) (bool, error) {
	// Download packages belong to the whole site, outside any language/type limit.
	var inPackage bool
	if err := q.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM download_package_files WHERE site_id=? AND version_id=?)`),
		s.id(siteID), s.id(versionID)).Scan(&inPackage); err != nil {
		return false, err
	}
	if inPackage {
		return true, nil
	}
	// Site SEO defaults belong to the whole site.
	seo, err := scanSiteSEO(q.QueryRowContext(ctx, s.bind(`SELECT version,definition FROM site_seo_settings WHERE site_id=?`), s.id(siteID)))
	if err != nil {
		return false, err
	}
	if slices.Contains(seo.Settings.Images(), versionID.String()) {
		return true, nil
	}
	// If used as a video companion (poster/subtitles), require the parent video
	// to be own upload and not used outside limits.
	compRows, err := q.QueryContext(ctx, s.bind(`SELECT vc.video_version_id,v.uploaded_by FROM video_companions vc
		JOIN private_file_versions v ON v.site_id=vc.site_id AND v.version_id=vc.video_version_id
		WHERE vc.site_id=? AND vc.version_id=?`), s.id(siteID), s.id(versionID))
	if err != nil {
		return false, err
	}
	var parentVideos []uuid.UUID
	for compRows.Next() {
		var pvid uuid.UUID
		var pUploaded uuid.NullUUID
		if err := compRows.Scan(&pvid, &pUploaded); err != nil {
			compRows.Close()
			return false, err
		}
		if actorID == uuid.Nil || !pUploaded.Valid || pUploaded.UUID != actorID {
			compRows.Close()
			return true, nil
		}
		parentVideos = append(parentVideos, pvid)
	}
	if err := compRows.Err(); err != nil {
		compRows.Close()
		return false, err
	}
	compRows.Close()
	for _, pvid := range parentVideos {
		if outside, err := s.mediaVersionArticlesOutsideAccess(ctx, q, siteID, pvid, acc); err != nil || outside {
			return outside, err
		}
	}
	return s.mediaVersionArticlesOutsideAccess(ctx, q, siteID, versionID, acc)
}

func (s *Store) mediaVersionArticlesOutsideAccess(ctx context.Context, q revisionReader, siteID, versionID uuid.UUID, acc Access) (bool, error) {
	vid := s.id(versionID)
	sid := s.id(siteID)
	like := "%" + versionID.String() + "%"
	// Check every article referencing versionID across reference uses, inline
	// images, gallery images, featured cover, and SEO image overrides.
	rows, err := q.QueryContext(ctx, s.bind(`SELECT DISTINCT i.garden_id,i.locale,i.type_id FROM content_items i
		WHERE i.site_id=? AND (
			EXISTS (SELECT 1 FROM revision_reference_uses u WHERE u.site_id=i.site_id AND u.content_id=i.content_id AND u.target_kind='media' AND u.target_id=?)
			OR EXISTS (SELECT 1 FROM revision_inline_images ri WHERE ri.site_id=i.site_id AND ri.content_id=i.content_id AND ri.version_id=?)
			OR EXISTS (SELECT 1 FROM revision_gallery_images rg WHERE rg.site_id=i.site_id AND rg.content_id=i.content_id AND rg.version_id=?)
			OR EXISTS (SELECT 1 FROM article_revisions a WHERE a.content_id=i.content_id AND a.featured_image_version_id=?)
		)`), sid, vid, vid, vid, vid)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var gid, tid uuid.UUID
		var locale string
		if err := rows.Scan(&gid, &locale, &tid); err != nil {
			rows.Close()
			return false, err
		}
		if !acc.MediaCoversArticle(gid, locale, tid) {
			rows.Close()
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	// Also check explicit seo.image_version_id references stored inside article revision bodies.
	seoRows, err := q.QueryContext(ctx, s.bind(`SELECT i.garden_id,i.locale,i.type_id,a.body FROM content_items i
		JOIN article_revisions a ON a.content_id=i.content_id
		WHERE i.site_id=? AND a.body LIKE ?`), sid, like)
	if err != nil {
		return false, err
	}
	defer seoRows.Close()
	for seoRows.Next() {
		var gid, tid uuid.UUID
		var locale string
		var body []byte
		if err := seoRows.Scan(&gid, &locale, &tid, &body); err != nil {
			return false, err
		}
		if content.ReadSEO(body).ImageVersionID == versionID && !acc.MediaCoversArticle(gid, locale, tid) {
			return true, nil
		}
	}
	return false, seoRows.Err()
}

// AuthorizeMediaPublicRendition checks whether acc may enable or withdraw a
// public rendition ("featured", "inline", or "video") for versionID without an
// uploader identity. Prefer AuthorizeMediaPublicRenditionAs when an actor ID is
// available so scoped media accounts may prepare their own uploads.
func (s *Store) AuthorizeMediaPublicRendition(ctx context.Context, siteID, versionID uuid.UUID, acc Access, kind string, enabled bool) error {
	return s.AuthorizeMediaPublicRenditionAs(ctx, siteID, versionID, uuid.Nil, acc, kind, enabled)
}

// AuthorizeMediaPublicRenditionAs checks whether acc (acting as actorID) may
// enable or withdraw a public rendition ("featured", "inline", or "video") for
// versionID:
//   - An unrestricted garden media grant (Place(CapMedia, PlaceIn(garden))) may
//     always enable renditions, and may withdraw them when holding CapPublish
//     on every currently live page (or site SEO setting) showing the picture.
//   - A language- or content-type-limited media account may enable ("featured"
//     or "inline") renditions on its own upload (uploaded_by == actorID) while
//     no page outside its limits uses that version. Withdrawing or managing
//     public video playback still requires an unrestricted garden media grant.
func (s *Store) AuthorizeMediaPublicRenditionAs(ctx context.Context, siteID, versionID, actorID uuid.UUID, acc Access, kind string, enabled bool) error {
	if siteID == uuid.Nil || versionID == uuid.Nil {
		return ErrInvalid
	}
	var gardenID uuid.UUID
	var uploadedBy uuid.NullUUID
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT garden_id,uploaded_by FROM private_file_versions
		WHERE site_id=? AND version_id=?`), s.id(siteID), s.id(versionID)).Scan(&gardenID, &uploadedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if acc.Place(CapMedia, PlaceIn(gardenID)) {
		if enabled {
			return nil
		}
		return s.checkLiveMediaWithdrawal(ctx, siteID, versionID, acc, kind)
	}
	if enabled && (kind == "featured" || kind == "inline") && acc.MediaIn(PlaceIn(gardenID)) &&
		actorID != uuid.Nil && uploadedBy.Valid && uploadedBy.UUID == actorID {
		outside, err := s.mediaVersionOutsideAccess(ctx, s.db, siteID, versionID, actorID, acc)
		if err != nil {
			return err
		}
		if !outside {
			return nil
		}
	}
	return ErrForbidden
}

// AuthorizeMediaFileDeletion adds to AuthorizeMediaFileChange what a deletion
// can take off a live page. DeleteMediaFile keeps every file that an article
// uses, but a picture named only by SEO settings is no such use.
func (s *Store) AuthorizeMediaFileDeletion(ctx context.Context, siteID, fileID, actorID uuid.UUID, acc Access) error {
	if err := s.AuthorizeMediaFileChange(ctx, siteID, fileID, actorID, acc); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT version_id FROM private_file_versions WHERE site_id=? AND file_id=?`), s.id(siteID), s.id(fileID))
	if err != nil {
		return err
	}
	defer rows.Close()
	var versions []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return err
		}
		versions = append(versions, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range versions {
		if err := s.checkLiveSEOImage(ctx, siteID, id, acc); err != nil {
			return err
		}
	}
	return nil
}

// AuthorizeVideoPosterChange lets an account remove or replace the poster of a
// video only when it may publish every live page that plays the video.
func (s *Store) AuthorizeVideoPosterChange(ctx context.Context, siteID, videoID uuid.UUID, poster *uuid.UUID, acc Access) error {
	current, err := s.VideoCompanions(ctx, siteID, videoID)
	if err != nil {
		return err
	}
	if current.PosterVersionID == nil || poster != nil && *poster == *current.PosterVersionID {
		return nil
	}
	return s.checkLiveMediaWithdrawal(ctx, siteID, videoID, acc, "video")
}

// AuthorizeVideoCompanionsChange enforces garden/caller boundaries on newly
// attached poster and subtitle files and requires CapPublish on every live page
// playing the video whenever its poster or subtitles change.
func (s *Store) AuthorizeVideoCompanionsChange(ctx context.Context, siteID, videoID, actorID uuid.UUID, proposed VideoCompanions, acc Access) error {
	norm, err := proposed.Normalized()
	if err != nil {
		return err
	}
	current, err := s.VideoCompanions(ctx, siteID, videoID)
	if err != nil {
		return err
	}
	var videoGardenID uuid.UUID
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM private_file_versions
		WHERE site_id=? AND version_id=?`), s.id(siteID), s.id(videoID)).Scan(&videoGardenID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	existing := make(map[uuid.UUID]bool, len(current.Subtitles)+1)
	if current.PosterVersionID != nil {
		existing[*current.PosterVersionID] = true
	}
	for _, track := range current.Subtitles {
		existing[track.VersionID] = true
	}
	checkCompanion := func(id uuid.UUID, isSubtitle bool) error {
		if existing[id] {
			return nil
		}
		var compGardenID uuid.UUID
		var allGardens, editorial bool
		var uploadedBy uuid.NullUUID
		err := s.db.QueryRowContext(ctx, s.bind(`SELECT garden_id,all_gardens,editorial,uploaded_by FROM private_file_versions
			WHERE site_id=? AND version_id=?`), s.id(siteID), s.id(id)).
			Scan(&compGardenID, &allGardens, &editorial, &uploadedBy)
		if errors.Is(err, sql.ErrNoRows) {
			if isSubtitle {
				return ErrVideoSubtitles
			}
			return ErrVideoPoster
		}
		if err != nil {
			return err
		}
		if !allGardens && compGardenID != videoGardenID {
			return ErrForbidden
		}
		if isSubtitle || !editorial {
			if acc.Place(CapMedia, PlaceIn(compGardenID)) {
				return nil
			}
			if allGardens && acc.AnyMedia() {
				return nil
			}
			if acc.MediaIn(PlaceIn(compGardenID)) && actorID != uuid.Nil && uploadedBy.Valid && uploadedBy.UUID == actorID {
				return nil
			}
			return ErrForbidden
		}
		return nil
	}
	if norm.PosterVersionID != nil {
		if err := checkCompanion(*norm.PosterVersionID, false); err != nil {
			return err
		}
	}
	for _, track := range norm.Subtitles {
		if err := checkCompanion(track.VersionID, true); err != nil {
			return err
		}
	}
	if current.equal(norm) {
		return nil
	}
	return s.checkLiveMediaWithdrawal(ctx, siteID, videoID, acc, "video")
}

// checkLiveSEOImage refuses an account that may not publish every live page
// whose SEO settings, or the site's, name versionID.
func (s *Store) checkLiveSEOImage(ctx context.Context, siteID, versionID uuid.UUID, acc Access) error {
	seo, err := scanSiteSEO(s.db.QueryRowContext(ctx, s.bind(`SELECT version,definition FROM site_seo_settings WHERE site_id=?`), s.id(siteID)))
	if err != nil {
		return err
	}
	if slices.Contains(seo.Settings.Images(), versionID.String()) && !acc.Site(CapPublish) {
		return ErrForbidden
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT i.garden_id,i.locale,i.type_id,i.owner_id,a.body FROM published_items p
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
		JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision
		WHERE p.site_id=? AND a.body LIKE ?`), s.id(siteID), "%"+versionID.String()+"%")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var gid, tid, oid uuid.UUID
		var locale string
		var body []byte
		if err := rows.Scan(&gid, &locale, &tid, &oid, &body); err != nil {
			return err
		}
		if content.ReadSEO(body).ImageVersionID == versionID && !acc.Item(CapPublish, TargetFor(gid, locale, tid, oid)) {
			return ErrForbidden
		}
	}
	return rows.Err()
}

func (s *Store) checkLiveMediaWithdrawal(ctx context.Context, siteID, versionID uuid.UUID, acc Access, kind string) error {
	sid, vid := s.id(siteID), s.id(versionID)
	switch kind {
	case "featured":
		rows, err := s.db.QueryContext(ctx, s.bind(`SELECT i.garden_id,i.locale,i.type_id,i.owner_id FROM published_items p
			JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
			JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision
			WHERE p.site_id=? AND a.featured_image_version_id=?`), sid, vid)
		if err != nil {
			return err
		}
		if err := requirePublishOnLiveRows(rows, acc); err != nil {
			return err
		}
		return s.checkLiveSEOImage(ctx, siteID, versionID, acc)

	case "inline":
		rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT i.garden_id,i.locale,i.type_id,i.owner_id FROM published_items p
			JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
			WHERE p.site_id=? AND (
				EXISTS (SELECT 1 FROM revision_inline_images ri WHERE ri.site_id=p.site_id AND ri.content_id=p.content_id AND ri.revision=p.revision AND ri.version_id=?)
				OR EXISTS (SELECT 1 FROM revision_gallery_images rg WHERE rg.site_id=p.site_id AND rg.content_id=p.content_id AND rg.revision=p.revision AND rg.version_id=?)
				OR EXISTS (
					SELECT 1 FROM video_companions vc
					JOIN revision_reference_uses u ON u.site_id=vc.site_id AND u.content_id=p.content_id AND u.revision=p.revision AND u.target_kind='media' AND u.target_id=vc.video_version_id
					WHERE vc.site_id=p.site_id AND vc.version_id=?
				)
			)`), sid, vid, vid, vid)
		if err != nil {
			return err
		}
		return requirePublishOnLiveRows(rows, acc)

	case "video":
		rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT i.garden_id,i.locale,i.type_id,i.owner_id FROM published_items p
			JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
			JOIN revision_reference_uses u ON u.site_id=p.site_id AND u.content_id=p.content_id AND u.revision=p.revision AND u.target_kind='media' AND u.target_id=?
			WHERE p.site_id=?`), vid, sid)
		if err != nil {
			return err
		}
		return requirePublishOnLiveRows(rows, acc)

	default:
		return ErrInvalid
	}
}

func requirePublishOnLiveRows(rows *sql.Rows, acc Access) error {
	defer rows.Close()
	for rows.Next() {
		var gid, tid, oid uuid.UUID
		var locale string
		if err := rows.Scan(&gid, &locale, &tid, &oid); err != nil {
			return err
		}
		if !acc.Item(CapPublish, TargetFor(gid, locale, tid, oid)) {
			return ErrForbidden
		}
	}
	return rows.Err()
}
