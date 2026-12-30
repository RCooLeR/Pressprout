package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

const verifyPageSize = 100

// ArtifactSitePage enumerates the owners of filesystem dependencies in the
// complete database dump, including sites with only a pinned preview theme.
func (s *Store) ArtifactSitePage(ctx context.Context, after uuid.UUID) ([]uuid.UUID, error) {
	query := `SELECT site_id FROM private_file_versions WHERE site_id>?
		UNION SELECT site_id FROM theme_activations WHERE site_id>?
		UNION SELECT site_id FROM garden_theme_activations WHERE site_id>?
		UNION SELECT site_id FROM preview_grants WHERE site_id>? AND theme_id<>''
		ORDER BY site_id LIMIT ?`
	id := s.id(after)
	rows, err := s.db.QueryContext(ctx, s.bind(query), id, id, id, id, verifyPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sites []uuid.UUID
	for rows.Next() {
		var site uuid.UUID
		if err = rows.Scan(&site); err != nil {
			return nil, err
		}
		sites = append(sites, site)
	}
	return sites, rows.Err()
}

// VerifyContentSelections checks mutable revision selections and the ownership
// of restored public routes before an installation leaves maintenance.
func (s *Store) VerifyContentSelections(ctx context.Context) error {
	// Join the selected revision by its complete primary key. A correlated
	// join inside NOT EXISTS can make MariaDB enumerate all revisions for
	// each article's type when checking a freshly restored database.
	for _, check := range []struct{ query, problem string }{
		{`SELECT EXISTS(SELECT 1 FROM content_items c WHERE NOT EXISTS
			(SELECT 1 FROM article_revisions a WHERE a.content_id=c.content_id AND a.type_id=c.type_id AND a.revision=c.draft_revision))`, "missing selected draft revision"},
		{`SELECT EXISTS(SELECT 1 FROM published_items p
			LEFT JOIN content_items c ON c.content_id=p.content_id
			LEFT JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision
			LEFT JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.normalized_path=p.canonical_path
			WHERE c.content_id IS NULL OR c.site_id<>p.site_id OR c.type_id<>p.type_id OR c.locale<>p.locale
			OR c.trashed OR c.publication_generation<>p.publication_generation
			OR a.content_id IS NULL OR a.type_id<>p.type_id
			OR r.content_id IS NULL OR r.content_id<>p.content_id OR r.kind<>'canonical')`, "invalid publication selection or canonical route"},
		{`SELECT EXISTS(SELECT 1 FROM routes r WHERE r.kind='canonical' AND NOT EXISTS
			(SELECT 1 FROM published_items p WHERE p.site_id=r.site_id AND p.host_id=r.host_id
			AND p.canonical_path=r.normalized_path AND p.content_id=r.content_id))`, "orphaned canonical route"},
		{`SELECT EXISTS(SELECT 1 FROM retained_article_routes r JOIN published_items p
			ON p.site_id=r.site_id AND p.content_id=r.content_id)`, "retained routes left on published item"},
		// An old submission has no recorded locale. Its explicitly chosen
		// draft still belongs to the original site and type.
		{`SELECT EXISTS(SELECT 1 FROM form_submissions f LEFT JOIN content_items c ON c.content_id=f.promoted_content_id
			WHERE f.promoted_content_id IS NOT NULL AND (c.content_id IS NULL OR c.site_id<>f.site_id OR c.type_id<>f.type_id
			OR (f.submission_locale<>'' AND c.locale<>f.submission_locale)))`, "invalid form submission draft link"},
		// A physically valid dump can still contain an import-time date on
		// the public projection while its selected revision retains an older date.
		{`SELECT EXISTS(SELECT 1 FROM wordpress_revision_attribution w JOIN published_items p
			ON p.content_id=w.content_id AND p.revision=w.revision
			WHERE w.source_published_at IS NOT NULL AND p.published_at<>w.source_published_at)`, "invalid original publication date"},
		{`SELECT EXISTS(SELECT 1 FROM news_publication_dates n
			LEFT JOIN content_items i ON i.site_id=n.site_id AND i.content_id=n.content_id
			LEFT JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
			WHERE i.content_id IS NULL OR t.type_id IS NULL OR i.publication_generation<1 OR NOT (` + exactCorePostSQL + `))`,
			"invalid retained News publication date ownership"},
		// Explicit anti-joins allow MariaDB to probe the other table by key
		// for each row instead of materializing every claim during recovery.
		{`SELECT EXISTS(SELECT 1 FROM taxonomy_localizations l LEFT JOIN taxonomy_slug_claims c
			ON c.site_id=l.site_id AND c.garden_id=l.garden_id AND c.locale=l.locale AND c.kind=l.kind AND c.normalized_slug=l.normalized_slug
			AND c.term_id=l.term_id WHERE c.term_id IS NULL)`, "missing canonical taxonomy claim"},
		{`SELECT EXISTS(SELECT 1 FROM taxonomy_slug_claims c LEFT JOIN taxonomy_localizations l
			ON l.site_id=c.site_id AND l.garden_id=c.garden_id AND l.locale=c.locale AND l.term_id=c.term_id AND l.kind=c.kind
			WHERE l.term_id IS NULL)`, "orphaned taxonomy claim"},
		{`SELECT EXISTS(SELECT 1 FROM discussion_comments d LEFT JOIN wordpress_import_items w
			ON w.site_id=d.site_id AND w.source_key=d.source_key AND w.external_id=d.source_post_id
			WHERE d.source_key IS NOT NULL AND (w.content_id IS NULL OR w.content_id<>d.content_id))`, "invalid WordPress discussion ownership"},
		{`SELECT EXISTS(SELECT 1 FROM discussion_comments d LEFT JOIN content_items c
			ON c.site_id=d.site_id AND c.content_id=d.content_id WHERE c.content_id IS NULL)`, "orphaned discussion comment"},
		{`SELECT EXISTS(SELECT 1 FROM discussion_policies d LEFT JOIN content_items c
			ON c.site_id=d.site_id AND c.content_id=d.content_id WHERE c.content_id IS NULL)`, "orphaned discussion policy"},
		{`SELECT EXISTS(SELECT 1 FROM discussion_moderation_audit a LEFT JOIN discussion_comments d
			ON d.site_id=a.site_id AND d.content_id=a.content_id AND d.comment_id=a.comment_id
			WHERE d.comment_id IS NULL OR NOT d.locally_moderated OR a.version>d.version OR (a.version=d.version AND a.status<>d.status))`,
			"invalid discussion moderation audit"},
		{`SELECT EXISTS(SELECT 1 FROM discussion_comments d LEFT JOIN discussion_moderation_audit a
			ON d.site_id=a.site_id AND d.content_id=a.content_id AND d.comment_id=a.comment_id AND d.version=a.version
			WHERE d.locally_moderated AND a.comment_id IS NULL)`, "missing discussion moderation audit"},
		{`SELECT EXISTS(SELECT 1 FROM discussion_policy_audit a LEFT JOIN discussion_policies p
			ON p.site_id=a.site_id AND p.content_id=a.content_id
			WHERE p.content_id IS NULL OR NOT p.editorial_override OR a.version>p.version OR
			(a.version=p.version AND a.comments_open<>p.comments_open))`, "invalid discussion policy audit"},
		{`SELECT EXISTS(SELECT 1 FROM discussion_policies p LEFT JOIN discussion_policy_audit a
			ON a.site_id=p.site_id AND a.content_id=p.content_id AND a.version=p.version
			WHERE p.editorial_override AND a.content_id IS NULL)`, "missing discussion policy audit"},
		{`SELECT EXISTS(SELECT 1 FROM discussion_comments d LEFT JOIN discussion_submission_receipts r
			ON r.site_id=d.site_id AND r.content_id=d.content_id AND r.comment_id=d.comment_id
			WHERE d.source_key IS NULL AND r.comment_id IS NULL)`, "missing visitor discussion receipt"},
		// The expiry desk filters on is_current, while the history view reads
		// the highest revision. Both must select the same terms after recovery.
		{`SELECT EXISTS(SELECT 1 FROM media_rights GROUP BY site_id,version_id,territory
			HAVING COUNT(*)<>MAX(rights_revision) OR SUM(CASE WHEN is_current THEN 1 ELSE 0 END)<>1
			OR MAX(CASE WHEN is_current THEN rights_revision ELSE 0 END)<>MAX(rights_revision))`, "invalid media rights history"},
		// Erasure keeps the principal ID for history and revokes all bearer
		// sessions atomically. Recovery must preserve both halves.
		{`SELECT EXISTS(SELECT 1 FROM site_users u JOIN user_sessions s
			ON s.site_id=u.site_id AND s.user_id=u.user_id WHERE u.username IS NULL)`, "session retained for an erased account"},
		{`SELECT EXISTS(SELECT 1 FROM federated_identities f LEFT JOIN site_users u
			ON u.site_id=f.site_id AND u.user_id=f.user_id
			WHERE u.username IS NULL OR u.erased_at IS NOT NULL OR OCTET_LENGTH(f.identity_digest)<>32)`, "invalid federated account binding"},
		// Publication can advance the item version after a save. A queue row
		// may be older in that case, but must reference the selected draft.
		{`SELECT EXISTS(SELECT 1 FROM content_quality_pending q LEFT JOIN content_items c
			ON c.site_id=q.site_id AND c.content_id=q.content_id WHERE c.content_id IS NULL
			OR q.saved_revision<>c.draft_revision OR q.saved_version>c.concurrency_version)`, "invalid queued quality revision"},
		{`SELECT EXISTS(SELECT 1 FROM revision_gallery_images g
			JOIN article_revisions a ON a.content_id=g.content_id AND a.revision=g.revision
			LEFT JOIN schema_gallery_fields f ON f.type_id=a.type_id AND f.schema_version=a.schema_version AND f.field_id=g.field_id
			WHERE f.field_id IS NULL)`, "invalid gallery revision membership"},
		{`SELECT EXISTS(SELECT 1 FROM image_description_terms t LEFT JOIN image_descriptions d
			ON d.site_id=t.site_id AND d.version_id=t.version_id WHERE d.version_id IS NULL)`, "orphaned image description term"},
	} {
		var invalid bool
		if err := s.db.QueryRowContext(ctx, check.query).Scan(&invalid); err != nil {
			return err
		}
		if invalid {
			return errors.New(check.problem)
		}
	}
	var invalidUsage bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM revision_usage_sets s
		WHERE s.occurrence_count<>(SELECT COUNT(*) FROM revision_reference_uses u
		WHERE u.site_id=s.site_id AND u.content_id=s.content_id AND u.revision=s.revision))`).Scan(&invalidUsage); err != nil {
		return err
	}
	if invalidUsage {
		return errors.New("invalid revision reference usage count")
	}
	if err := s.verifyRevisionModuleOverrides(ctx); err != nil {
		return err
	}
	if err := s.verifyVisitorDiscussion(ctx); err != nil {
		return err
	}
	if err := s.verifyGalleryProjections(ctx); err != nil {
		return err
	}
	if err := s.verifySelectedRevisionMetadata(ctx); err != nil {
		return err
	}
	if err := s.verifyImageDescriptions(ctx); err != nil {
		return err
	}
	if err := s.verifyWordPressFeedIdentities(ctx); err != nil {
		return err
	}
	if err := s.verifyWordPressEventFeed(ctx); err != nil {
		return err
	}
	return s.verifyDiscussionParents(ctx)
}

func (s *Store) verifyDiscussionParents(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT site_id,content_id,comment_id,parent_id FROM discussion_comments
		ORDER BY site_id,content_id,comment_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var siteID, contentID uuid.UUID
	parents := make(map[uuid.UUID]uuid.UUID)
	for rows.Next() {
		var site, content, comment, parent uuid.UUID
		if err := rows.Scan(&site, &content, &comment, &parent); err != nil {
			return err
		}
		if site != siteID || content != contentID {
			if err := validateDiscussionParents(parents); err != nil {
				return err
			}
			clear(parents)
			siteID, contentID = site, content
		}
		parents[comment] = parent
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return validateDiscussionParents(parents)
}

func (s *Store) verifyRevisionModuleOverrides(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT module_overrides FROM article_revisions WHERE module_overrides IS NOT NULL")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw sql.NullString
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if _, err := decodeModuleOverrides(raw); err != nil {
			return err
		}
	}
	return rows.Err()
}

// PrivateFileVerificationPage lists only the metadata needed to verify the
// next bounded batch of immutable versions for one site.
func (s *Store) PrivateFileVerificationPage(ctx context.Context, siteID, after uuid.UUID) ([]PrivateFileVersion, error) {
	return s.fileVerificationPage(ctx, siteID, after, "private_file_versions")
}

// FeaturedVerificationPage uses its own version cursor because a rendition
// and its original share the same version ID and have separate checksums.
func (s *Store) FeaturedVerificationPage(ctx context.Context, siteID, after uuid.UUID) ([]PrivateFileVersion, error) {
	return s.fileVerificationPage(ctx, siteID, after, "public_featured_media")
}

// InlineVerificationPage enumerates the approved inline renditions for one site.
func (s *Store) InlineVerificationPage(ctx context.Context, siteID, after uuid.UUID) ([]PrivateFileVersion, error) {
	return s.fileVerificationPage(ctx, siteID, after, "public_inline_media")
}

func (s *Store) fileVerificationPage(ctx context.Context, siteID, after uuid.UUID, table string) ([]PrivateFileVersion, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT version_id,checksum,byte_length FROM `+table+`
		WHERE site_id=? AND version_id>? ORDER BY version_id LIMIT ?`), s.id(siteID), s.id(after), verifyPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]PrivateFileVersion, 0, verifyPageSize)
	for rows.Next() {
		var version PrivateFileVersion
		if err := rows.Scan(&version.ID, &version.Checksum, &version.Size); err != nil {
			return nil, err
		}
		list = append(list, version)
	}
	return list, rows.Err()
}

// PinnedThemeVerificationPage lists distinct reference identities for live
// preview grants, without reading preview tokens, session tokens, or content.
func (s *Store) PinnedThemeVerificationPage(ctx context.Context, siteID uuid.UUID, now time.Time, after ThemeReference) ([]ThemeReference, error) {
	if siteID == uuid.Nil || now.IsZero() {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT p.theme_id,p.theme_version,p.theme_digest FROM preview_grants p`+previewHolder+`
		WHERE p.site_id=? AND p.theme_id<>'' AND p.expires_at>?`+previewHolderLive+`
		AND (p.theme_id>? OR (p.theme_id=? AND (p.theme_version>? OR (p.theme_version=? AND p.theme_digest>?))))
		ORDER BY p.theme_id,p.theme_version,p.theme_digest LIMIT ?`),
		s.id(siteID), now.UTC(), now.UTC(), after.ID, after.ID, after.Version, after.Version, after.Digest, verifyPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]ThemeReference, 0, verifyPageSize)
	for rows.Next() {
		var ref ThemeReference
		if err := rows.Scan(&ref.ID, &ref.Version, &ref.Digest); err != nil {
			return nil, err
		}
		list = append(list, ref)
	}
	return list, rows.Err()
}
