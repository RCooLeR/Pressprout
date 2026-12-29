package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// EditorialSEODraft describes the current draft and its editable SEO overrides.
type EditorialSEODraft struct {
	typeID        uuid.UUID   // Retained authority identity; never part of the public DTO.
	ContentID     uuid.UUID   `json:"content_id"`
	TypeKey       string      `json:"type_key"`
	Locale        string      `json:"locale"`
	Title         string      `json:"title"`
	Version       int64       `json:"version"`
	DraftRevision int64       `json:"draft_revision"`
	SEO           content.SEO `json:"seo"`
	Editable      bool        `json:"editable"`
}

// EditorialSEODrafts applies scope before the cursor limit and reads only a
// small projection of each selected draft's body.
func (s *Store) EditorialSEODrafts(ctx context.Context, scope EditorialScope, after uuid.UUID, limit int) ([]EditorialSEODraft, error) {
	if scope.SiteID == uuid.Nil || limit < 1 || limit > 101 ||
		(scope.TypeKey != "" && ValidateEditorialTypeKey(scope.TypeKey) != nil) {
		return nil, ErrInvalid
	}
	reach := scope.effectiveReach()
	if reach.Empty() {
		return []EditorialSEODraft{}, nil
	}
	page := `SELECT i.content_id FROM content_items i
		WHERE i.site_id=? AND i.trashed=FALSE AND i.type_id<>?
		AND (SELECT 1 FROM content_types t WHERE t.site_id=i.site_id AND t.type_id=i.type_id AND t.provisioning_state='active'`
	args := []any{s.id(scope.SiteID), s.id(SectionTypeID(scope.SiteID))}
	if scope.TypeKey != "" {
		page += " AND t.api_key=?"
		args = append(args, scope.TypeKey)
	}
	page += `) IS NOT NULL
		AND (SELECT 1 FROM article_revisions a WHERE a.content_id=i.content_id AND a.revision=i.draft_revision) IS NOT NULL`
	if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
		page += " AND " + clause
		args = append(args, reachArgs...)
	}
	if scope.ContentID != uuid.Nil {
		page += " AND i.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	if after != uuid.Nil {
		page += " AND i.content_id>?"
		args = append(args, s.id(after))
	}
	projection, metadataJoin := s.editorialSEOProjection()
	query := `SELECT i.content_id,i.type_id,t.api_key,i.locale,a.title,i.concurrency_version,i.draft_revision,` + projection +
		` FROM (` + page + ` ORDER BY i.content_id LIMIT ?) found
		JOIN content_items i ON i.content_id=found.content_id
		JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
		JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision` +
		metadataJoin + " ORDER BY found.content_id"
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]EditorialSEODraft, 0, limit)
	for rows.Next() {
		var item EditorialSEODraft
		var format, version, seo, legacyBody []byte
		if err := rows.Scan(&item.ContentID, &item.typeID, &item.TypeKey, &item.Locale, &item.Title, &item.Version, &item.DraftRevision,
			&format, &version, &seo, &legacyBody); err != nil {
			return nil, err
		}
		if len(legacyBody) != 0 {
			item.SEO, item.Editable = content.ReadEditorialSEO(legacyBody)
		} else {
			item.SEO, item.Editable = content.EditorialSEOMetadata(format, version, seo)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) editorialSEOProjection() (string, string) {
	// Cap historical metadata too, including malformed values that could
	// contain block-sized JSON. A truncated value fails metadata validation.
	if s.engine == PostgreSQL {
		// SQL text cannot represent a decoded NUL. Only send legacy object
		// bodies with such an escape through the Go reader when the safe JSON
		// check fails. The ordinary page projects three bounded members.
		return "meta.marker,meta.doc_version,meta.seo,legacy.body", fmt.Sprintf(`
		CROSS JOIN LATERAL (
			SELECT a.body IS JSON OBJECT WITH UNIQUE KEYS AS extractable
			OFFSET 0
		) valid
		CROSS JOIN LATERAL (
			SELECT CASE WHEN NOT valid.extractable AND strpos(a.body,$nul$\u0000$nul$)>0
				AND octet_length(a.body)<=%d AND a.body IS JSON OBJECT THEN a.body END AS body
		) legacy
		CROSS JOIN LATERAL (
			SELECT
				max(left(value::text,128)) FILTER (WHERE key='format') AS marker,
				max(left(value::text,128)) FILTER (WHERE key='version') AS doc_version,
				max(left(value::text,16384)) FILTER (WHERE key='seo') AS seo
			FROM json_each(CASE WHEN valid.extractable THEN a.body::json ELSE '{}'::json END)
			WHERE key IN ('format','version','seo')
		) meta`, max(MaxJSONBytes, s.maxArticleBodyBytes(), 16<<20))
	}
	return `LEFT(meta.marker,128),LEFT(meta.doc_version,128),
		CASE WHEN meta.has_seo=1 AND meta.seo IS NULL THEN 'null' ELSE LEFT(meta.seo,16384) END,NULL`, `
		CROSS JOIN JSON_TABLE(IF(JSON_VALID(a.body),a.body,'{}'), '$' COLUMNS (
			marker JSON PATH '$.format',
			doc_version JSON PATH '$.version',
			seo JSON PATH '$.seo',
			has_seo INT EXISTS PATH '$.seo'
		)) meta`
}

// SaveEditorialSEO changes only the localized SEO overrides of one draft.
// A version conflict returns current draft SEO after the live grant check.
func (s *Store) SaveEditorialSEO(ctx context.Context, site, actor, id uuid.UUID, expected int64, patch content.EditorialSEOPatch) (EditorialSEODraft, error) {
	if site == uuid.Nil || actor == uuid.Nil || id == uuid.Nil || expected < 1 {
		return EditorialSEODraft{}, ErrInvalid
	}
	var result EditorialSEODraft
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		item, err := s.saveEditorialSEO(ctx, tx, site, actor, id, expected, patch)
		result = item
		return err
	})
	if err != nil && !errors.Is(err, ErrConflict) {
		return EditorialSEODraft{}, err
	}
	return result, err
}

func (s *Store) saveEditorialSEO(ctx context.Context, tx *sql.Tx, site, actor, id uuid.UUID, expected int64, patch content.EditorialSEOPatch) (EditorialSEODraft, error) {
	var item EditorialSEODraft
	grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
	if errors.Is(err, ErrNotFound) {
		return item, ErrForbidden
	}
	if err != nil {
		return item, err
	}
	// Check general capabilities first, then match the actual draft target before reading its body.
	if !grant.Access().Anywhere(CapSEO) {
		return item, ErrForbidden
	}
	if err := s.lockSEOReferenceRebuild(ctx, tx, site); err != nil {
		return item, err
	}
	item.ContentID = id
	var gardenID, typeID, ownerID uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.garden_id,i.type_id,i.owner_id,i.locale,i.concurrency_version,i.draft_revision FROM content_items i
		WHERE i.site_id=? AND i.content_id=? AND i.trashed=FALSE AND i.type_id<>? FOR UPDATE`),
		s.id(site), s.id(id), s.id(SectionTypeID(site))).Scan(&gardenID, &typeID, &ownerID, &item.Locale, &item.Version, &item.DraftRevision)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !canEditSEO(grant, TargetFor(gardenID, item.Locale, typeID, ownerID))) {
		return EditorialSEODraft{}, ErrNotFound
	}
	if err != nil {
		return EditorialSEODraft{}, err
	}
	var body []byte
	err = tx.QueryRowContext(ctx, s.bind(`SELECT t.api_key,a.title,a.body
		FROM article_revisions a JOIN content_types t ON t.site_id=? AND t.type_id=a.type_id AND t.provisioning_state='active'
		WHERE a.content_id=? AND a.revision=?`), s.id(site), s.id(id), item.DraftRevision).Scan(&item.TypeKey, &item.Title, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return EditorialSEODraft{}, ErrNotFound
	}
	if err != nil {
		return EditorialSEODraft{}, err
	}
	if item.Version != expected {
		item.SEO, item.Editable = content.ReadEditorialSEO(body)
		return item, ErrConflict
	}
	updated, changed, err := content.ApplyEditorialSEOPatch(body, patch)
	if err != nil {
		return EditorialSEODraft{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	item.Editable = true
	item.SEO = content.ReadSEO(updated)
	if !changed {
		return item, nil
	}
	if item.DraftRevision == math.MaxInt64 || item.Version == math.MaxInt64 || len(updated) > s.maxArticleBodyBytes() {
		return EditorialSEODraft{}, ErrInvalid
	}
	var slug string
	var layout, overrides sql.NullString
	var rawFields []byte
	err = tx.QueryRowContext(ctx, s.bind(`SELECT slug,layout_key,module_overrides,fields FROM article_revisions
		WHERE content_id=? AND revision=?`), s.id(id), item.DraftRevision).Scan(&slug, &layout, &overrides, &rawFields)
	if err != nil {
		return EditorialSEODraft{}, err
	}
	values, err := decodeFieldValues(rawFields)
	if err != nil {
		return EditorialSEODraft{}, err
	}
	payloadSize := len(updated) + len(item.Title) + len(slug) + len(layout.String) + len(overrides.String)
	for _, value := range values {
		payloadSize += len(value.JSON)
		if value.Text != nil {
			payloadSize += len(*value.Text)
		}
	}
	if payloadSize > s.maxSnapshotBytes() {
		return EditorialSEODraft{}, fmt.Errorf("%w: snapshot payload exceeds limit", ErrInvalid)
	}
	if err := s.appendEditorialSEORevision(ctx, tx, site, actor, item, updated); err != nil {
		return EditorialSEODraft{}, err
	}
	item.DraftRevision++
	item.Version++
	return item, nil
}

func (s *Store) appendEditorialSEORevision(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID, item EditorialSEODraft, body json.RawMessage) error {
	id := s.id(item.ContentID)
	if err := s.checkExclusiveEditing(ctx, tx, site, item.ContentID, actor); err != nil {
		return err
	}
	previous, revision, version := item.DraftRevision, item.DraftRevision+1, item.Version+1
	// Keep the retained schema, field aliases and exact reference claims.
	// Re-resolving unchanged references would change what the draft points to.
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO article_revisions
		(content_id,revision,type_id,schema_version,title,slug,layout_key,body,fields,editor_id,created_at,
		featured_image_version_id,has_public_article_links,module_overrides)
		SELECT content_id,?,type_id,schema_version,title,slug,layout_key,?,fields,?,?,
		featured_image_version_id,has_public_article_links,module_overrides
		FROM article_revisions WHERE content_id=? AND revision=?`),
		revision, string(body), s.id(actor), s.now().UTC().Truncate(time.Microsecond), id, previous)
	if err != nil {
		return err
	}
	for _, query := range []string{
		`INSERT INTO wordpress_revision_attribution (content_id,revision,author_id,source_published_at)
		 SELECT content_id,?,author_id,source_published_at FROM wordpress_revision_attribution WHERE content_id=? AND revision=?`,
		`INSERT INTO revision_inline_images (content_id,revision,site_id,version_id,direct_reference)
		 SELECT content_id,?,site_id,version_id,direct_reference FROM revision_inline_images WHERE content_id=? AND revision=?`,
		`INSERT INTO revision_gallery_images (content_id,revision,site_id,version_id,field_id)
		 SELECT content_id,?,site_id,version_id,field_id FROM revision_gallery_images WHERE content_id=? AND revision=?`,
		`INSERT INTO term_assignments (content_id,revision,site_id,term_id)
		 SELECT content_id,?,site_id,term_id FROM term_assignments WHERE content_id=? AND revision=?`,
		`INSERT INTO revision_shared_editions (content_id,revision,edition_id)
		 SELECT content_id,?,edition_id FROM revision_shared_editions WHERE content_id=? AND revision=?`,
		`INSERT INTO revision_usage_sets (content_id,revision,site_id,occurrence_count)
		 SELECT content_id,?,site_id,occurrence_count FROM revision_usage_sets WHERE content_id=? AND revision=?`,
		`INSERT INTO revision_reference_uses (content_id,revision,site_id,target_kind,target_id,ordinal,occurrence_path,field_key,target_revision)
		 SELECT content_id,?,site_id,target_kind,target_id,ordinal,occurrence_path,field_key,target_revision
		 FROM revision_reference_uses WHERE content_id=? AND revision=?`,
	} {
		if _, err := tx.ExecContext(ctx, s.bind(query), revision, id, previous); err != nil {
			return err
		}
	}
	if err := s.enqueueContentQuality(ctx, tx, site, item.ContentID, revision, version); err != nil {
		return err
	}
	var rawFields []byte
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT fields FROM article_revisions WHERE content_id=? AND revision=?`), id, revision).Scan(&rawFields); err != nil {
		return err
	}
	draftValues, err := decodeFieldValues(rawFields)
	if err != nil {
		return err
	}
	if err := s.writeDraftSearchDocument(ctx, tx, item.ContentID, revision, item.Title, body, draftValues); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE content_items SET draft_revision=?,concurrency_version=?
		WHERE site_id=? AND content_id=? AND concurrency_version=?`), revision, version, s.id(site), id, item.Version)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) lockSEOReferenceRebuild(ctx context.Context, tx *sql.Tx, site uuid.UUID) error {
	lock := " LOCK IN SHARE MODE"
	if s.engine == PostgreSQL {
		lock = " FOR SHARE"
	}
	var found uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind("SELECT site_id FROM reference_usage_rebuilds WHERE site_id=?"+lock), s.id(site)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
