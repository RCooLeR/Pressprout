package storage

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// PublishedArticle carries the public projection and its immutable article body.
// Metadata is deliberately not hydrated by this body-only archive operation.
type PublishedArticle struct {
	PublishedItem
	SchemaVersion   int64
	Body            json.RawMessage
	FieldSearchText string `json:"-"`
}

type publishedArticleKey struct {
	typeID, contentID    uuid.UUID
	revision, generation int64
}

func articleKey(item PublishedItem) publishedArticleKey {
	return publishedArticleKey{item.TypeID, item.ContentID, item.Revision, item.Generation}
}

// LoadPublishedArticles hydrates at most 100 archive selections with one shared query
// across all types. The query rechecks site, public visibility, revision and
// publication generation against published_items. Withdrawn, private and stale
// selections are omitted; surviving rows retain input order and duplicates.
// Returned projection fields come from the database, not the supplied selection.
//
// This is a public-read gate at query time, not a lasting visibility grant.
// Callers must use these returned rows and apply the current publication/cache
// generation gate again when serving a cached response. Fetch a fresh listing
// when omitted rows need replacing; this function does not refill a page.
func (s *Store) LoadPublishedArticles(ctx context.Context, siteID uuid.UUID, items []PublishedItem) ([]PublishedArticle, error) {
	return s.loadPublishedArticles(ctx, siteID, uuid.Nil, "", items)
}

// LoadPublishedSearchArticles reads placed search text only from the same
// still-current, canonical selection and field policy as the supplied items.
func (s *Store) LoadPublishedSearchArticles(ctx context.Context, siteID, hostID uuid.UUID, locale string, items []PublishedItem) ([]PublishedArticle, error) {
	canonical, err := CanonicalLocale(locale)
	if err != nil || locale != canonical || hostID == uuid.Nil {
		return nil, ErrInvalid
	}
	return s.loadPublishedArticles(ctx, siteID, hostID, locale, items)
}

func (s *Store) loadPublishedArticles(ctx context.Context, siteID, hostID uuid.UUID, locale string, items []PublishedItem) ([]PublishedArticle, error) {
	if siteID == uuid.Nil || len(items) > 100 {
		return nil, ErrInvalid
	}
	keys := make([]publishedArticleKey, 0, len(items))
	seen := make(map[publishedArticleKey]bool)
	for _, item := range items {
		if item.SiteID != siteID || item.TypeID == uuid.Nil || item.ContentID == uuid.Nil || item.Revision < 1 || item.Generation < 1 {
			return nil, ErrInvalid
		}
		if hostID != uuid.Nil && (item.HostID != hostID || item.Locale != locale) {
			return nil, ErrInvalid
		}
		key := articleKey(item)
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	found := make(map[publishedArticleKey]PublishedArticle, len(seen))
	if len(keys) > 0 {
		var query string
		var args []any
		operation := "public_archive_bodies"
		if hostID != uuid.Nil {
			query, args = s.publishedSearchArticleQuery(siteID, hostID, locale, keys)
			operation = "public_search_index_bodies"
		} else {
			query, args = s.publishedArticleQuery(siteID, keys)
		}
		defer diagnostics.SQL(ctx, operation, query, time.Now())
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var article PublishedArticle
			var body []byte
			fields := []any{&article.ContentID, &article.TypeID, &article.SiteID, &article.HostID,
				&article.Locale, &article.Title, &article.Path, &article.Revision,
				&article.Generation, &article.PublishedAt, &article.UpdatedAt, &article.Excerpt, &article.SchemaVersion, &body}
			if hostID != uuid.Nil {
				fields = append(fields, &article.FieldPolicyVersion, &article.FieldSearchText)
			}
			err = rows.Scan(fields...)
			if err != nil {
				break
			}
			article.PublishedAt = article.PublishedAt.UTC()
			article.UpdatedAt = article.UpdatedAt.UTC()
			article.Body = append(json.RawMessage(nil), body...)
			found[articleKey(article.PublishedItem)] = article
		}
		if err == nil {
			err = rows.Err()
		}
		closeErr := rows.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	result := make([]PublishedArticle, 0, len(items))
	for _, item := range items {
		if article, ok := found[articleKey(item)]; ok &&
			(hostID == uuid.Nil || (article.FieldPolicyVersion >= 0 && article.FieldPolicyVersion == item.FieldPolicyVersion)) {
			result = append(result, article)
		}
	}
	return result, nil
}

func (s *Store) publishedArticleQuery(siteID uuid.UUID, keys []publishedArticleKey) (string, []any) {
	query := archiveColumnsSQL + ",a.schema_version,a.body FROM article_revisions a JOIN published_items p ON p.content_id=a.content_id AND p.type_id=a.type_id AND p.revision=a.revision JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id WHERE p.site_id=? AND p.visibility='public' AND t.provisioning_state='active' AND ("
	args := []any{s.id(siteID)}
	return s.publishedArticleKeys(query, args, keys)
}

func (s *Store) publishedSearchArticleQuery(siteID, hostID uuid.UUID, locale string, keys []publishedArticleKey) (string, []any) {
	query := archiveColumnsSQL + ",a.schema_version,a.body," + semanticPolicySQL +
		",CASE WHEN " + currentPlacedSearchPolicy + " THEN COALESCE(d.field_search_text,'') ELSE '' END" +
		" FROM article_revisions a JOIN published_items p ON p.content_id=a.content_id AND p.type_id=a.type_id AND p.revision=a.revision" +
		placedSearchDocumentJoin + " WHERE p.site_id=? AND p.locale=? AND p.visibility='public'" + archiveActiveTypeSQL + archiveHostSQL + " AND ("
	return s.publishedArticleKeys(query, []any{s.id(siteID), locale, s.id(hostID)}, keys)
}

func (s *Store) publishedArticleKeys(query string, args []any, keys []publishedArticleKey) (string, []any) {
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, "(a.content_id=? AND a.type_id=? AND a.revision=? AND p.publication_generation=?)")
		args = append(args, s.id(key.contentID), s.id(key.typeID), key.revision, key.generation)
	}
	return s.bind(query + strings.Join(pairs, " OR ") + ")"), args
}
