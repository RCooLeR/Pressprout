package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// PublicContentQuery is deliberately independent of archive presentation and
// editorial filters. The caller supplies a configured locale and public selectors.
type PublicContentQuery struct {
	SiteID, HostID, TermID     uuid.UUID
	Locale, Namespace, TypeKey string
	SoftwareRelease, TopicID   string
	UpdatedSince               time.Time
	Limit                      int
	After                      *ArchiveCursor
}

type PublicContentType struct {
	ID                    uuid.UUID
	Namespace, Key, Label string
}

type PublicContentSummary struct {
	PublishedItem
	Type          PublicContentType
	Documentation *PublicDocumentationIdentity
}

func validPublicContentQuery(q PublicContentQuery) bool {
	locale, err := CanonicalLocale(q.Locale)
	if !q.UpdatedSince.IsZero() {
		if _, ok := archiveInstant(q.UpdatedSince); !ok {
			return false
		}
	}
	return err == nil && locale == q.Locale && q.SiteID != uuid.Nil && q.HostID != uuid.Nil && q.Limit >= 1 && q.Limit <= 251 &&
		(q.After == nil || q.After.Valid() && !q.After.Sticky) && ((q.Namespace == "" && q.TypeKey == "") || validPublicContentType(q.Namespace, q.TypeKey)) && validPublicDocumentationFilter(q)
}

func validPublicContentType(namespace, key string) bool {
	// Match the existing registry identity contract in ValidateTypeDefinition.
	return len(namespace) > 0 && len(namespace) <= 64 && len(key) > 0 && len(key) <= 64 && portableText(namespace+key)
}

func (s *Store) publicContentLayout(ctx context.Context, tx *sql.Tx, q PublicContentQuery) (LanguageLayout, error) {
	if !validPublicContentQuery(q) || q.Limit > s.Limits().MaxPublicAPIPageSize+1 {
		return LanguageLayout{}, ErrInvalid
	}
	layout, err := s.languageLayout(ctx, tx, q.SiteID, q.HostID)
	if err == nil && !layout.Includes(q.Locale) {
		err = ErrNotFound
	}
	return layout, err
}

// PublicContentLocales exposes only language routing, never homepage editor data.
func (s *Store) PublicContentLocales(ctx context.Context, site, host uuid.UUID) (LanguageLayout, error) {
	return s.LanguageLayout(ctx, site, host)
}

// The same current canonical publication predicate is used for type discovery
// and listing, so private-only and withdrawn types have no discovery entry.
const publicContentSource = ` FROM published_items p JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
 AND i.type_id=p.type_id AND i.trashed=FALSE AND i.publication_generation=p.publication_generation
 WHERE p.site_id=? AND p.locale=? AND p.visibility='public'` + archiveActiveTypeSQL + archiveHostSQL

func (s *Store) ListPublicContentTypes(ctx context.Context, q PublicContentQuery, after uuid.UUID) ([]PublicContentType, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, q); err != nil {
		return nil, err
	}
	if q.Namespace != "" || q.TypeKey != "" || q.After != nil || q.SoftwareRelease != "" || q.TopicID != "" || q.TermID != uuid.Nil || !q.UpdatedSince.IsZero() {
		return nil, ErrInvalid
	}
	query := `SELECT t.type_id,t.namespace,t.api_key,t.label FROM content_types t WHERE t.site_id=? AND t.provisioning_state='active'
 AND t.type_id>? AND EXISTS (SELECT 1` + publicContentSource + ` AND p.type_id=t.type_id) ORDER BY t.type_id LIMIT ?`
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(q.SiteID), s.id(after), s.id(q.SiteID), q.Locale, s.id(q.HostID), q.Limit)
	if err != nil {
		return nil, err
	}
	items := make([]PublicContentType, 0, q.Limit)
	for rows.Next() {
		var item PublicContentType
		if err = rows.Scan(&item.ID, &item.Namespace, &item.Key, &item.Label); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

// ListPublicContent returns bounded summaries and their active public type
// identities from one snapshot. It never hydrates raw bodies or field values.
func (s *Store) ListPublicContent(ctx context.Context, q PublicContentQuery) ([]PublicContentSummary, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, q); err != nil {
		return nil, err
	}
	var exactType *PublicContentType
	if q.Namespace != "" {
		resolved, found, err := s.resolvePublicContentTypeTx(ctx, tx, q.SiteID, q.Namespace, q.TypeKey)
		if err != nil {
			return nil, err
		}
		if !found {
			return []PublicContentSummary{}, tx.Commit()
		}
		exactType = &resolved
	}
	query := archiveColumnsSQL + publicContentSource
	args := []any{s.id(q.SiteID), q.Locale, s.id(q.HostID)}
	if exactType != nil {
		query += ` AND p.type_id=?`
		args = append(args, s.id(exactType.ID))
	}
	if q.TermID != uuid.Nil {
		query += publicTermMembershipSQL
		args = append(args, s.id(q.TermID))
	}
	if q.SoftwareRelease != "" {
		query += ` AND EXISTS (SELECT 1 FROM documentation_import_editions de JOIN documentation_import_releases dr ON dr.site_id=de.site_id AND dr.software_release=de.software_release
		WHERE de.site_id=p.site_id AND de.content_id=p.content_id AND de.locale=p.locale AND de.purged=FALSE AND dr.type_id=p.type_id AND de.software_release=?`
		args = append(args, q.SoftwareRelease)
		if q.TopicID != "" {
			query += ` AND de.topic_id=?`
			args = append(args, q.TopicID)
		}
		query += `)`
	}
	if !q.UpdatedSince.IsZero() {
		since, _ := archiveInstant(q.UpdatedSince)
		query += ` AND COALESCE(p.updated_at,p.published_at)>=?`
		args = append(args, since)
	}
	if q.After != nil {
		instant, _ := archiveInstant(q.After.PublishedAt)
		query += ` AND (p.published_at<? OR (p.published_at=? AND p.content_id<?))`
		args = append(args, instant, instant, s.id(q.After.ContentID))
	}
	rows, err := tx.QueryContext(ctx, s.bind(query+archiveOrderSQL), append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	items := make([]PublicContentSummary, 0, q.Limit)
	for rows.Next() {
		var item PublicContentSummary
		if err = scanPublishedItem(rows, &item.PublishedItem); err != nil {
			rows.Close()
			return nil, err
		}
		item.Type.ID = item.TypeID
		if exactType != nil {
			item.Type = *exactType
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		if exactType == nil {
			if err = s.hydratePublicContentTypesTx(ctx, tx, q.SiteID, items); err != nil {
				return nil, err
			}
		}
		if err = s.hydratePublicDocumentationTx(ctx, tx, q.SiteID, q.Locale, items); err != nil {
			return nil, err
		}
	}
	return items, tx.Commit()
}

func (s *Store) resolvePublicContentTypeTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, namespace, key string) (PublicContentType, bool, error) {
	// Registry collations on MySQL/MariaDB may match case-insensitively; scan
	// all matching rows and require an exact case-sensitive identity match.
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT type_id,namespace,api_key,label FROM content_types
		WHERE site_id=? AND provisioning_state='active' AND namespace=? AND api_key=?`), s.id(siteID), namespace, key)
	if err != nil {
		return PublicContentType{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var t PublicContentType
		if err = rows.Scan(&t.ID, &t.Namespace, &t.Key, &t.Label); err != nil {
			return PublicContentType{}, false, err
		}
		if t.Namespace == namespace && t.Key == key {
			return t, true, nil
		}
	}
	return PublicContentType{}, false, rows.Err()
}

func (s *Store) hydratePublicContentTypesTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, items []PublicContentSummary) error {
	seen := make(map[uuid.UUID]struct{}, len(items))
	args := make([]any, 1, len(items)+1)
	args[0] = s.id(siteID)
	for _, item := range items {
		if _, ok := seen[item.TypeID]; ok {
			continue
		}
		seen[item.TypeID] = struct{}{}
		args = append(args, s.id(item.TypeID))
	}
	placeholders := strings.Repeat("?,", len(seen)-1) + "?"
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT type_id,namespace,api_key,label FROM content_types WHERE site_id=? AND type_id IN (`+placeholders+`)`), args...)
	if err != nil {
		return err
	}
	byID := make(map[uuid.UUID]PublicContentType, len(seen))
	for rows.Next() {
		var t PublicContentType
		if err = rows.Scan(&t.ID, &t.Namespace, &t.Key, &t.Label); err != nil {
			rows.Close()
			return err
		}
		byID[t.ID] = t
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for i := range items {
		if t, ok := byID[items[i].TypeID]; ok {
			items[i].Type = t
		}
	}
	return nil
}

func (s *Store) hydratePublicDocumentationTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, locale string, items []PublicContentSummary) error {
	var hasDocs bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS(SELECT 1 FROM documentation_import_releases WHERE site_id=?)`), s.id(siteID)).Scan(&hasDocs); err != nil {
		return err
	}
	if !hasDocs {
		return nil
	}
	args := make([]any, 2, len(items)+2)
	args[0], args[1] = s.id(siteID), locale
	for _, item := range items {
		args = append(args, s.id(item.ContentID))
	}
	placeholders := strings.Repeat("?,", len(items)-1) + "?"
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT de.content_id,dr.type_id,de.software_release,de.topic_id
		FROM documentation_import_editions de
		JOIN documentation_import_releases dr ON dr.site_id=de.site_id AND dr.software_release=de.software_release
		WHERE de.site_id=? AND de.locale=? AND de.purged=FALSE AND de.content_id IN (`+placeholders+`)`), args...)
	if err != nil {
		return err
	}
	type docRow struct {
		typeID uuid.UUID
		id     PublicDocumentationIdentity
	}
	byContent := make(map[uuid.UUID]docRow)
	for rows.Next() {
		var contentID, typeID uuid.UUID
		var identity PublicDocumentationIdentity
		if err = rows.Scan(&contentID, &typeID, &identity.SoftwareRelease, &identity.TopicID); err != nil {
			rows.Close()
			return err
		}
		byContent[contentID] = docRow{typeID: typeID, id: identity}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for i := range items {
		if doc, ok := byContent[items[i].ContentID]; ok && doc.typeID == items[i].TypeID {
			identity := doc.id
			items[i].Documentation = &identity
		}
	}
	return nil
}

// ReadPublicContent uses the public renderer's existing immutable body and
// retained/current field-policy projection. Its result remains internal: an HTTP
// caller must construct an explicit public DTO, never marshal this page.
func (s *Store) ReadPublicContent(ctx context.Context, site, host uuid.UUID, escapedPath string) (PublicRenderGate, PublicPage, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return PublicRenderGate{}, PublicPage{}, ErrInvalid
	}
	path, err := normalizePath(escapedPath)
	if err != nil || strings.ContainsAny(escapedPath, "?#") {
		return PublicRenderGate{}, PublicPage{}, ErrInvalid
	}
	modules := s.Modules(ctx)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	defer tx.Rollback()
	gate, page, err := s.readPublicContentSnapshot(ctx, tx, modules, site, host, path)
	if err != nil {
		return gate, page, err
	}
	if err = tx.Commit(); err != nil {
		return PublicRenderGate{}, PublicPage{}, err
	}
	return gate, page, nil
}

func (s *Store) readPublicContentSnapshot(ctx context.Context, tx *sql.Tx, modules builtinmodules.Set, site, host uuid.UUID, path string) (PublicRenderGate, PublicPage, error) {
	gate, err := s.readPublicGate(ctx, tx, modules, site, host, path, nil, false)
	if err != nil {
		return gate, PublicPage{}, err
	}
	layout, err := s.publicContentLayout(ctx, tx, PublicContentQuery{SiteID: site, HostID: host, Locale: gate.Item.Locale, Limit: 1})
	if err != nil {
		return gate, PublicPage{}, err
	}
	// A posts page's body is an editor-owned description while the public route
	// represents an archive. The API exposes its identity without that body.
	page := publicPageFromGate(gate)
	if !gate.IsPostsPage {
		page, err = s.loadPublicRender(ctx, tx, gate)
		if err != nil {
			return gate, PublicPage{}, err
		}
	}
	page.Alternates = slices.DeleteFunc(page.Alternates, func(alternate LanguageAlternate) bool { return !layout.Includes(alternate.Locale) })
	if err = s.publicDocumentationProjection(ctx, tx, gate, &page); err != nil {
		return gate, PublicPage{}, err
	}
	return gate, page, nil
}

// A term filter matches only localized direct assignments on the live revision.
const publicTermMembershipSQL = ` AND EXISTS (SELECT 1 FROM term_assignments ta
    JOIN taxonomy_localizations l ON l.site_id=ta.site_id AND l.term_id=ta.term_id AND l.locale=p.locale
    WHERE ta.site_id=p.site_id AND ta.content_id=p.content_id AND ta.revision=p.revision AND ta.term_id=?)`
