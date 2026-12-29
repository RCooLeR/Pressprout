package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// PublicContentQuery is deliberately independent of archive presentation and
// editorial filters. The caller supplies a configured locale and public selectors.
type PublicContentQuery struct {
	SiteID, HostID, TermID     uuid.UUID
	Locale, Namespace, TypeKey string
	SoftwareRelease, TopicID   string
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
	if q.Namespace != "" || q.TypeKey != "" || q.After != nil || q.SoftwareRelease != "" || q.TopicID != "" || q.TermID != uuid.Nil {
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
	query := archiveColumnsSQL + `,(SELECT namespace FROM content_types WHERE type_id=p.type_id),(SELECT api_key FROM content_types WHERE type_id=p.type_id),
 (SELECT label FROM content_types WHERE type_id=p.type_id),` + publicDocumentationReleaseSQL + `,` + publicDocumentationTopicSQL + publicContentSource
	args := []any{s.id(q.SiteID), q.Locale, s.id(q.HostID)}
	if q.Namespace != "" {
		query += ` AND p.type_id IN (SELECT type_id FROM content_types WHERE site_id=? AND namespace=? AND api_key=?)`
		args = append(args, s.id(q.SiteID), q.Namespace, q.TypeKey)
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
		var release, topic string
		if err = scanPublishedItem(rows, &item.PublishedItem, &item.Type.Namespace, &item.Type.Key, &item.Type.Label, &release, &topic); err != nil {
			rows.Close()
			return nil, err
		}
		item.Type.ID = item.TypeID
		if release != "" {
			item.Documentation = &PublicDocumentationIdentity{SoftwareRelease: release, TopicID: topic}
		}
		// Registry collations must not broaden the exact type selector.
		if q.Namespace == "" || item.Type.Namespace == q.Namespace && item.Type.Key == q.TypeKey {
			items = append(items, item)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return items, tx.Commit()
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
