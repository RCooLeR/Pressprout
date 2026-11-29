package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/content"
)

// PreviewTarget is an exact revision scoped to an authenticated editorial session.
type PreviewTarget struct {
	Locale        string
	User          SiteUser
	SessionExpiry time.Time
}

// PreviewGrant stores the digest of a bearer scoped to one revision and theme.
type PreviewGrant struct {
	ID, SiteID, HostID, ContentID uuid.UUID
	SessionDigest                 [32]byte
	TokenDigest                   [32]byte
	Revision                      int64
	ThemeGeneration               int64
	Theme                         *ThemeReference
	ExpiresAt                     time.Time
	FlexibleRowID                 *uuid.UUID
}

// PreviewPage contains only the scoped revision's prepared presentation inputs.
type PreviewPage struct {
	SiteProfile
	ContentID       uuid.UUID
	User            SiteUser
	Locale          string
	Title           string
	TypeKey         string
	LayoutKey       string
	Body            json.RawMessage
	Revision        int64
	ThemeGeneration int64
	Theme           *ThemeReference
	SEOSettings     content.SiteSEO
	Fields          content.ThemeFields
	FlexibleRow     *content.FlexibleRow
	ModuleFields    map[string]int64
	FeaturedImage   *PreviewFeaturedImage
	InlineImages    map[uuid.UUID]FeaturedRendition
	// PublishedAt is the edition's publication time, zero before the first.
	PublishedAt time.Time
}

// PreviewFeaturedImage contains the approved rendition for a pinned preview revision.
type PreviewFeaturedImage struct {
	VersionID uuid.UUID
	Rendition FeaturedRendition
}

// PreviewFeaturedAsset carries the approved rendition and its current scope.
type PreviewFeaturedAsset struct {
	ContentID uuid.UUID
	Locale    string
	User      SiteUser
	Rendition FeaturedRendition
}

// Custom preview permission is bit 4 in the persisted capability mask.
const previewCapabilityGate = ` AND (u.role IS NOT NULL OR (COALESCE(cr.capabilities,0) & 4)=4)`

const previewTargetFrom = `FROM user_sessions s
	JOIN site_users u ON u.site_id=s.site_id AND u.user_id=s.user_id
		AND u.credential_version=s.credential_version` + siteRoleJoin + `
	JOIN content_items i ON i.site_id=s.site_id
	JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
		AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id`

const previewTargetScope = ` WHERE s.site_id=? AND s.token_digest=? AND s.expires_at>?
		AND i.content_id=? AND a.revision=? AND i.trashed=FALSE
		AND (u.locale='' OR u.locale=i.locale)
		AND (u.object_id IS NULL OR u.object_id=i.content_id)` + previewCapabilityGate

const previewTargetQuery = previewTargetFrom + previewTargetScope

const previewGrantFrom = `FROM preview_grants p
	JOIN user_sessions s ON s.site_id=p.site_id AND s.token_digest=p.session_digest
	JOIN site_users u ON u.site_id=s.site_id AND u.user_id=s.user_id AND u.credential_version=s.credential_version` + siteRoleJoin + `
	JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.locale=p.locale
	JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id AND a.revision=p.revision`

const previewFeaturedJoin = ` LEFT JOIN public_featured_media f ON f.site_id=i.site_id AND f.version_id=a.featured_image_version_id`

const previewGrantScope = `WHERE p.site_id=? AND p.token_digest=? AND p.expires_at>? AND s.expires_at>?
	AND i.trashed=FALSE
	AND (u.locale='' OR u.locale=i.locale)
	AND (u.object_id IS NULL OR u.object_id=i.content_id)` + previewCapabilityGate

func (s *Store) PreviewTarget(ctx context.Context, siteID uuid.UUID, session [32]byte, contentID uuid.UUID, revision int64, now time.Time) (PreviewTarget, error) {
	result := PreviewTarget{User: SiteUser{SiteID: siteID}}
	var object uuid.NullUUID
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT i.locale,u.user_id,u.username,u.locale,u.object_id,s.expires_at,`+effectiveRole+" "+
		previewTargetQuery), s.id(siteID), session[:], now.UTC(), s.id(contentID), revision).
		Scan(&result.Locale, &result.User.UserID, &result.User.Username,
			&result.User.Locale, &object, &result.SessionExpiry, &result.User.Role, &result.User.Capabilities)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewTarget{}, ErrNotFound
	}
	result.User.ObjectID = object.UUID
	return result, err
}

// CreatePreview inserts a grant only while the session and its scope remain valid.
func (s *Store) CreatePreview(ctx context.Context, grant PreviewGrant, now time.Time) error {
	if grant.ID == uuid.Nil || grant.SiteID == uuid.Nil || grant.ContentID == uuid.Nil ||
		grant.Revision < 1 || grant.ThemeGeneration < 0 || !grant.ExpiresAt.After(now) ||
		(grant.FlexibleRowID != nil && *grant.FlexibleRowID == uuid.Nil) {
		return ErrInvalid
	}
	var theme ThemeReference
	if grant.Theme != nil {
		theme = *grant.Theme
		if theme.ID == "" || theme.Version == "" || len(theme.Digest) != 64 {
			return ErrInvalid
		}
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		// Take the same item lock as trash before touching any grants. A
		// grant issued before trash is deleted by it; one arriving later
		// cannot be inserted for the trashed item.
		var present int
		err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM content_items
			WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE`),
			s.id(grant.SiteID), s.id(grant.ContentID)).Scan(&present)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM preview_grants
			WHERE site_id=? AND session_digest=? AND expires_at<=?`),
			s.id(grant.SiteID), grant.SessionDigest[:], now.UTC()); err != nil {
			return err
		}
		// Recheck the live session and target in the insert after template validation.
		res, err := tx.ExecContext(ctx, s.bind(`INSERT INTO preview_grants
			(site_id,session_digest,token_digest,preview_id,content_id,revision,locale,
			theme_generation,theme_id,theme_version,theme_digest,expires_at,flexible_row_id,site_title,tagline)
			SELECT s.site_id,s.token_digest,?,?,i.content_id,a.revision,i.locale,?,?,?,?,?,?,
			COALESCE(sp.site_title,''),COALESCE(sp.tagline,'') `+previewTargetFrom+`
			LEFT JOIN reading_site_profiles sp ON sp.site_id=i.site_id AND sp.host_id=? AND sp.locale=i.locale`+previewTargetScope),
			grant.TokenDigest[:], s.id(grant.ID), grant.ThemeGeneration, theme.ID, theme.Version, theme.Digest,
			grant.ExpiresAt.UTC(), s.nullID(grant.FlexibleRowID), s.id(grant.HostID), s.id(grant.SiteID),
			grant.SessionDigest[:], now.UTC(), s.id(grant.ContentID), grant.Revision)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return ErrNotFound
		}
		if err != nil || grant.FlexibleRowID == nil {
			return err
		}
		// The authorized insert is still uncommitted. Reject a missing or
		// undisclosed occurrence before issuing any usable credential.
		item := PublishedItem{SiteID: grant.SiteID, ContentID: grant.ContentID, Revision: grant.Revision}
		var retained, active int64
		var role string
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT i.type_id,i.locale,a.schema_version,t.active_schema_version,`+effectiveRoleName+" "+previewTargetQuery),
			s.id(grant.SiteID), grant.SessionDigest[:], now.UTC(), s.id(grant.ContentID), grant.Revision).
			Scan(&item.TypeID, &item.Locale, &retained, &active, &role); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		return s.validateFlexiblePreviewRow(ctx, tx, item, retained, active, *grant.FlexibleRowID, role)
	})
}

// PreviewPage gates the pinned revision on current user, session and grant state.
func (s *Store) PreviewPage(ctx context.Context, siteID, hostID uuid.UUID, digest [32]byte, now time.Time) (PreviewPage, error) {
	// Permission, pinned revision and disclosure policy must describe the
	// same snapshot while a session, schema or grant is changing.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PreviewPage{}, err
	}
	defer tx.Rollback()
	result := PreviewPage{User: SiteUser{SiteID: siteID}}
	var object uuid.NullUUID
	var typeID uuid.UUID
	var schemaVersion, policyVersion int64
	var theme ThemeReference
	var body sql.NullString
	var rowID uuid.NullUUID
	var defaults []byte
	var featuredVersion uuid.NullUUID
	var checksum sql.NullString
	var size, width, height sql.NullInt64
	var hasInline bool
	var publishedAt sql.NullTime
	var overrides sql.NullString
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.content_id,i.locale,a.title,t.api_key,COALESCE(a.layout_key,''),
		CASE WHEN p.flexible_row_id IS NULL THEN a.body END,a.revision,p.flexible_row_id,
		i.type_id,a.schema_version,t.active_schema_version,a.module_overrides,
		p.site_title,p.tagline,
		p.theme_generation,p.theme_id,p.theme_version,p.theme_digest,u.user_id,u.username,u.locale,u.object_id,seo.definition,
		f.version_id,f.checksum,f.byte_length,f.width,f.height,
		(SELECT pi.published_at FROM published_items pi WHERE pi.content_id=i.content_id AND pi.site_id=i.site_id),
		EXISTS (SELECT 1 FROM revision_inline_images im WHERE im.content_id=p.content_id AND im.revision=p.revision AND im.site_id=p.site_id),
		`+effectiveRole+" "+previewGrantFrom+previewFeaturedJoin+`
		LEFT JOIN site_seo_settings seo ON seo.site_id=i.site_id `+previewGrantScope), s.id(siteID), digest[:], now.UTC(), now.UTC()).
		Scan(&result.ContentID, &result.Locale, &result.Title, &result.TypeKey, &result.LayoutKey, &body, &result.Revision, &rowID,
			&typeID, &schemaVersion, &policyVersion, &overrides,
			&result.SiteTitle, &result.Tagline,
			&result.ThemeGeneration, &theme.ID, &theme.Version, &theme.Digest,
			&result.User.UserID, &result.User.Username, &result.User.Locale, &object, &defaults,
			&featuredVersion, &checksum, &size, &width, &height, &publishedAt, &hasInline, &result.User.Role, &result.User.Capabilities)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewPage{}, ErrNotFound
	}
	if err != nil {
		return PreviewPage{}, err
	}
	if err := result.SiteProfile.validate(); err != nil {
		return PreviewPage{}, err
	}
	if theme.ID != "" {
		result.Theme = &theme
	}
	if publishedAt.Valid {
		result.PublishedAt = publishedAt.Time.UTC()
	}
	result.User.ObjectID = object.UUID
	item := PublishedItem{SiteID: siteID, HostID: hostID, Locale: result.Locale, ContentID: result.ContentID, TypeID: typeID, Revision: result.Revision}
	if rowID.Valid {
		// Row grants cannot render the article, its blocks, navigation or
		// module data. Reapply the active disclosure policy on every read.
		result.FlexibleRow, err = s.loadFlexiblePreviewRow(ctx, tx, item, schemaVersion, policyVersion, rowID.UUID, result.User.Role)
		if err != nil {
			return PreviewPage{}, err
		}
		result.Title, result.TypeKey, result.LayoutKey = "", "", ""
		return result, tx.Commit()
	}
	if featuredVersion.Valid {
		result.FeaturedImage = &PreviewFeaturedImage{
			VersionID: featuredVersion.UUID,
			Rendition: FeaturedRendition{
				Checksum: checksum.String, Size: size.Int64, Width: int(width.Int64), Height: int(height.Int64),
			},
		}
	}
	if hasInline {
		result.InlineImages, err = s.loadInlineRenditions(ctx, tx, siteID, result.ContentID, result.Revision)
		if err != nil {
			return PreviewPage{}, err
		}
	}
	result.SEOSettings, err = decodeSiteSEO(defaults)
	if err != nil {
		return PreviewPage{}, err
	}
	result.Body, err = s.expandSections(ctx, tx, sectionRead{site: siteID, locale: result.Locale, includeRetired: true, allow: func(section uuid.UUID) bool {
		return result.User.Allows("content.read_draft", result.Locale, section)
	}}, result.ContentID, json.RawMessage(body.String))
	if err != nil {
		return PreviewPage{}, err
	}
	if plan := s.projectionType(result.TypeKey); plan != nil {
		active, err := s.eligibleFieldOwners(ctx, tx, plan)
		if err != nil {
			return PreviewPage{}, err
		}
		result.ModuleFields, err = s.moduleFieldValues(ctx, tx, item, plan, active, overrides)
		if err != nil {
			return PreviewPage{}, err
		}
	}
	result.Fields, err = s.loadRevisionThemeFields(ctx, tx, item, schemaVersion, policyVersion, "preview_revision_fields", result.User.Role)
	if err != nil {
		return PreviewPage{}, err
	}
	return result, tx.Commit()
}

// PreviewFeaturedRendition resolves only the image pinned by this grant.
func (s *Store) PreviewFeaturedRendition(ctx context.Context, siteID uuid.UUID, digest [32]byte, version uuid.UUID, now time.Time) (PreviewFeaturedAsset, error) {
	result := PreviewFeaturedAsset{User: SiteUser{SiteID: siteID}}
	var object uuid.NullUUID
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT i.content_id,i.locale,u.user_id,u.locale,u.object_id,`+effectiveRole+`,
		f.checksum,f.byte_length,f.width,f.height `+previewGrantFrom+previewFeaturedJoin+" "+previewGrantScope+` AND p.flexible_row_id IS NULL AND f.version_id=?`),
		s.id(siteID), digest[:], now.UTC(), now.UTC(), s.id(version)).
		Scan(&result.ContentID, &result.Locale, &result.User.UserID, &result.User.Locale, &object,
			&result.User.Role, &result.User.Capabilities,
			&result.Rendition.Checksum, &result.Rendition.Size, &result.Rendition.Width, &result.Rendition.Height)
	if errors.Is(err, sql.ErrNoRows) {
		return PreviewFeaturedAsset{}, ErrNotFound
	}
	result.User.ObjectID = object.UUID
	return result, err
}

// RevokePreview deletes one grant owned by this session and content item.
func (s *Store) RevokePreview(ctx context.Context, siteID uuid.UUID, session [32]byte, contentID, id uuid.UUID) error {
	_, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM preview_grants
		WHERE site_id=? AND session_digest=? AND content_id=? AND preview_id=?`),
		s.id(siteID), session[:], s.id(contentID), s.id(id))
	return err
}
