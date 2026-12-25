package storage

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// ThemeTypeQuery selects bounded, published items of one active content type
// for server-side theme rendering. Private, password-protected, trashed, and
// draft items are never returned.
type ThemeTypeQuery struct {
	SiteID, HostID uuid.UUID
	Namespace      string
	TypeKey        string
	Locale         string
	Limit          int
	Filters        map[string]string
	ExcludeID      uuid.UUID
}

// ListThemePublishedType lists published items (with hydrated cover images and
// theme-visible fields) matching a bounded server-side theme query.
func (s *Store) ListThemePublishedType(ctx context.Context, q ThemeTypeQuery) ([]PublishedItem, error) {
	locale, limit, err := validateThemeTypeQuery(q)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	typeID, err := s.resolveActiveThemeType(ctx, tx, q.SiteID, q.Namespace, q.TypeKey)
	if err != nil {
		return nil, err
	}
	policy, active, err := s.archiveFieldPolicy(ctx, tx, ArchiveQuery{SiteID: q.SiteID, TypeID: typeID})
	if err != nil {
		return nil, err
	}
	whereSQL, args, empty, err := s.buildThemeTypeWhere(ctx, tx, q, typeID, locale, policy, active)
	if err != nil {
		return nil, err
	}
	if empty {
		return []PublishedItem{}, tx.Commit()
	}
	query := archiveColumnsSQL + whereSQL + archiveOrderSQL
	args = append(args, limit)
	started := time.Now()
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	diagnostics.SQL(ctx, "theme_query_list", query, started)
	if err != nil {
		return nil, err
	}
	items, err := scanPublishedItems(rows, limit)
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		if err := s.loadArchiveCards(ctx, tx, ArchiveQuery{SiteID: q.SiteID, HostID: q.HostID, TypeID: typeID, Locale: locale}, items, policy, active); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return items, nil
}

// CountThemePublishedType counts published items matching a bounded server-side
// theme query without hydrating item cards.
func (s *Store) CountThemePublishedType(ctx context.Context, q ThemeTypeQuery) (int64, error) {
	locale, _, err := validateThemeTypeQuery(q)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	typeID, err := s.resolveActiveThemeType(ctx, tx, q.SiteID, q.Namespace, q.TypeKey)
	if err != nil {
		return 0, err
	}
	policy, active, err := s.archiveFieldPolicy(ctx, tx, ArchiveQuery{SiteID: q.SiteID, TypeID: typeID})
	if err != nil {
		return 0, err
	}
	whereSQL, args, empty, err := s.buildThemeTypeWhere(ctx, tx, q, typeID, locale, policy, active)
	if err != nil {
		return 0, err
	}
	if empty {
		return 0, tx.Commit()
	}
	query := "SELECT COUNT(*)" + whereSQL
	started := time.Now()
	var count int64
	err = tx.QueryRowContext(ctx, s.bind(query), args...).Scan(&count)
	diagnostics.SQL(ctx, "theme_query_count", query, started)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

// LookupPublishedCardByPath resolves one public, canonical, non-trashed item
// by path and hydrates its cover image and theme-visible fields.
func (s *Store) LookupPublishedCardByPath(ctx context.Context, siteID, hostID uuid.UUID, escapedPath string) (PublishedItem, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || strings.ContainsAny(escapedPath, "?#") {
		return PublishedItem{}, ErrInvalid
	}
	path, err := normalizePath(escapedPath)
	if err != nil {
		return PublishedItem{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PublishedItem{}, err
	}
	defer tx.Rollback()

	const query = archiveColumnsSQL + `
		FROM routes r
		JOIN published_items p ON p.site_id=r.site_id AND p.host_id=r.host_id AND p.content_id=r.content_id AND p.canonical_path=r.normalized_path
		JOIN content_items i ON i.content_id=p.content_id AND i.site_id=p.site_id AND i.type_id=p.type_id AND i.trashed=FALSE AND i.publication_generation=p.publication_generation
		JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id AND t.provisioning_state='active'
		WHERE r.site_id=? AND r.host_id=? AND r.normalized_path=? AND r.kind='canonical' AND p.visibility='public'`
	started := time.Now()
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(siteID), s.id(hostID), path)
	diagnostics.SQL(ctx, "theme_query_by_path", query, started)
	if err != nil {
		return PublishedItem{}, err
	}
	items, err := scanPublishedItems(rows, 1)
	if err != nil {
		return PublishedItem{}, err
	}
	if len(items) == 0 {
		return PublishedItem{}, ErrNotFound
	}
	item := items[0]
	if err := s.hydrateSingleThemeCard(ctx, tx, &item); err != nil {
		return PublishedItem{}, err
	}
	if err := tx.Commit(); err != nil {
		return PublishedItem{}, err
	}
	return item, nil
}

// LookupPublishedCardByID resolves one public, canonical, non-trashed item by
// content ID on the current site and host, hydrating cover and theme fields.
func (s *Store) LookupPublishedCardByID(ctx context.Context, siteID, hostID, contentID uuid.UUID) (PublishedItem, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || contentID == uuid.Nil {
		return PublishedItem{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PublishedItem{}, err
	}
	defer tx.Rollback()

	const query = archiveColumnsSQL + `
		FROM published_items p
		JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id AND r.normalized_path=p.canonical_path AND r.kind='canonical'
		JOIN content_items i ON i.content_id=p.content_id AND i.site_id=p.site_id AND i.type_id=p.type_id AND i.trashed=FALSE AND i.publication_generation=p.publication_generation
		JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id AND t.provisioning_state='active'
		WHERE p.site_id=? AND p.host_id=? AND p.content_id=? AND p.visibility='public'`
	started := time.Now()
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(siteID), s.id(hostID), s.id(contentID))
	diagnostics.SQL(ctx, "theme_query_by_id", query, started)
	if err != nil {
		return PublishedItem{}, err
	}
	items, err := scanPublishedItems(rows, 1)
	if err != nil {
		return PublishedItem{}, err
	}
	if len(items) == 0 {
		return PublishedItem{}, ErrNotFound
	}
	item := items[0]
	if err := s.hydrateSingleThemeCard(ctx, tx, &item); err != nil {
		return PublishedItem{}, err
	}
	if err := tx.Commit(); err != nil {
		return PublishedItem{}, err
	}
	return item, nil
}

func (s *Store) hydrateSingleThemeCard(ctx context.Context, tx *sql.Tx, item *PublishedItem) error {
	policy, active, err := s.archiveFieldPolicy(ctx, tx, ArchiveQuery{SiteID: item.SiteID, TypeID: item.TypeID})
	if err != nil {
		return err
	}
	items := []PublishedItem{*item}
	if err := s.loadArchiveCards(ctx, tx, ArchiveQuery{SiteID: item.SiteID, HostID: item.HostID, TypeID: item.TypeID, Locale: item.Locale}, items, policy, active); err != nil {
		return err
	}
	*item = items[0]
	return nil
}

func validateThemeTypeQuery(q ThemeTypeQuery) (string, int, error) {
	if q.SiteID == uuid.Nil || q.HostID == uuid.Nil ||
		len(q.Namespace) == 0 || len(q.Namespace) > 64 || len(q.TypeKey) == 0 || len(q.TypeKey) > 64 ||
		!portableText(q.Namespace+q.TypeKey) || q.Limit < 0 || q.Limit > content.MaxArchivePageSize ||
		len(q.Filters) > MaxPublicFieldFilters {
		return "", 0, ErrInvalid
	}
	locale, err := normalizeLocale(q.Locale)
	if err != nil {
		return "", 0, ErrInvalid
	}
	for k, v := range q.Filters {
		if k == "" || len(k) > 128 || !portableText(k) || v == "" || len(v) > MaxPublicFieldFilterBytes || !portableText(v) {
			return "", 0, ErrInvalid
		}
	}
	limit := q.Limit
	if limit == 0 {
		limit = 12
	}
	return locale, limit, nil
}

func (s *Store) resolveActiveThemeType(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, namespace, key string) (uuid.UUID, error) {
	var typeID uuid.UUID
	var regNS, regKey string
	const query = `SELECT type_id,namespace,api_key FROM content_types
		WHERE site_id=? AND namespace=? AND api_key=? AND provisioning_state='active'`
	err := tx.QueryRowContext(ctx, s.bind(query), s.id(siteID), namespace, key).Scan(&typeID, &regNS, &regKey)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	if regNS != namespace || regKey != key {
		return uuid.Nil, ErrNotFound
	}
	return typeID, nil
}

func (s *Store) buildThemeTypeWhere(ctx context.Context, tx *sql.Tx, q ThemeTypeQuery, typeID uuid.UUID, locale string, policy int64, active []FieldDefinition) (string, []any, bool, error) {
	where := archiveSourceSQL + archiveHostSQL +
		` AND EXISTS (SELECT 1 FROM content_items i WHERE i.content_id=p.content_id
			AND i.site_id=p.site_id AND i.type_id=p.type_id AND i.trashed=FALSE
			AND i.publication_generation=p.publication_generation)` +
		` AND p.type_id=?`
	args := []any{s.id(q.SiteID), locale, s.id(q.HostID), s.id(typeID)}
	if q.ExcludeID != uuid.Nil {
		where += ` AND p.content_id<>?`
		args = append(args, s.id(q.ExcludeID))
	}
	if len(q.Filters) == 0 {
		return where, args, false, nil
	}
	filterExpr, filterDefs, err := themeFieldFilter(active, q.Filters)
	if err != nil {
		return "", nil, false, err
	}
	eligible, err := s.themeFilterSchemas(ctx, tx, q.SiteID, q.HostID, locale, typeID, policy, active, filterDefs)
	if err != nil {
		return "", nil, false, err
	}
	if len(eligible) == 0 {
		return "", nil, true, nil
	}
	where += ` AND (SELECT a.schema_version FROM article_revisions a WHERE a.content_id=p.content_id
		AND a.type_id=p.type_id AND a.revision=p.revision) IN (` + strings.Repeat("?,", len(eligible)-1) + "?)"
	for _, version := range eligible {
		args = append(args, version)
	}
	predicate, values, err := s.compileFilter(typeID, active, *filterExpr)
	if err != nil {
		return "", nil, false, err
	}
	where += " AND " + predicate
	args = append(args, values...)
	return where, args, false, nil
}

// themeFieldFilter builds an exact-match conjunction over theme-visible,
// filterable root scalar fields (text, integer, boolean, date).
func themeFieldFilter(fields []FieldDefinition, selected map[string]string) (*FilterExpr, map[uuid.UUID]FieldDefinition, error) {
	eligible := make(map[string]FieldDefinition)
	for _, f := range fields {
		if f.ParentID == uuid.Nil && f.VisibleInTheme() && f.Filterable && !f.ReferenceList {
			switch f.Kind {
			case "text", "integer", "boolean", "date":
				eligible[f.Key] = f
			}
		}
	}
	expr := &FilterExpr{Op: "and", Children: make([]FilterExpr, 0, len(selected))}
	required := make(map[uuid.UUID]FieldDefinition, len(selected))
	for _, key := range slices.Sorted(maps.Keys(selected)) {
		def, ok := eligible[key]
		if !ok {
			return nil, nil, ErrInvalid
		}
		raw := selected[key]
		var value any
		switch def.Kind {
		case "text":
			if def.Choices != "" {
				options, err := def.Choices.Options()
				if err != nil {
					return nil, nil, err
				}
				if !slices.ContainsFunc(options, func(o FieldChoice) bool { return o.Value == raw }) {
					return nil, nil, ErrInvalid
				}
			}
			value = raw
		case "integer":
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || strconv.FormatInt(n, 10) != raw {
				return nil, nil, ErrInvalid
			}
			value = n
		case "boolean":
			switch raw {
			case "true":
				value = true
			case "false":
				value = false
			default:
				return nil, nil, ErrInvalid
			}
		case "date":
			parsed, err := time.Parse("2006-01-02", raw)
			if err != nil || parsed.Year() < 1000 {
				return nil, nil, ErrInvalid
			}
			value = raw
		}
		expr.Children = append(expr.Children, FilterExpr{Op: "eq", FieldID: def.ID, Value: value})
		required[def.ID] = def
	}
	return expr, required, nil
}

// themeFilterSchemas restricts results to revisions whose retained schema also
// exposed every filtered field to themes, preventing retroactive disclosure of
// values saved while a field was private.
func (s *Store) themeFilterSchemas(ctx context.Context, tx *sql.Tx, siteID, hostID uuid.UUID, locale string, typeID uuid.UUID, policy int64, active []FieldDefinition, required map[uuid.UUID]FieldDefinition) ([]int64, error) {
	versions, err := s.publicFieldSchemaVersions(ctx, tx, PublicContentQuery{
		SiteID: siteID, HostID: hostID, Locale: locale,
	}, typeID)
	if err != nil {
		return nil, err
	}
	eligible := make([]int64, 0, len(versions))
	for _, version := range versions {
		if version > policy {
			continue
		}
		retained := active
		if version != policy {
			retained, err = s.retainedSchema(ctx, tx, typeID, version)
			if err != nil {
				return nil, err
			}
		}
		byID := make(map[uuid.UUID]FieldDefinition, len(retained))
		for _, f := range retained {
			byID[f.ID] = f
		}
		ok := true
		for id, current := range required {
			old, found := byID[id]
			if !found || old.ParentID != uuid.Nil || !old.VisibleInTheme() || !old.Filterable || old.Kind != current.Kind || old.ReferenceList {
				ok = false
				break
			}
		}
		if ok {
			eligible = append(eligible, version)
		}
	}
	return eligible, nil
}
