package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// ArchiveCursor follows publication time and identity in descending order.
// Pin-aware archives place the sticky phase before ordinary publications.
type ArchiveCursor struct {
	PublishedAt time.Time
	ContentID   uuid.UUID
	Sticky      bool
}

// Valid checks both halves of the keyset cursor against the timestamp range
// supported by all three SQL engines, including at the public URL boundary.
func (c ArchiveCursor) Valid() bool {
	_, ok := archiveInstant(c.PublishedAt)
	return ok && c.ContentID != uuid.Nil
}

type ArchiveQuery struct {
	ChoiceFilters map[string]string
	// ArchiveSlug is the current configured slug. AttachedPage is set by
	// the public renderer after resolving an explicit article layout binding.
	ArchiveSlug  string
	AttachedPage bool
	// PublicAPIOnly restricts choice filters and returned choices to fields
	// visible in the public headless API (excluding theme_only fields).
	PublicAPIOnly bool
	// RelatedTo identifies the source of a fixed related list. Limit includes
	// one extra candidate in case the source appears among the results.
	RelatedTo uuid.UUID

	SiteID, TypeID uuid.UUID
	HostID         uuid.UUID
	Locale         string
	Limit          int
	After          *ArchiveCursor
	Filter         *FilterExpr
	StickyFirst    bool
	typedArchive   bool
	choiceSchemas  []int64
	choiceFields   []FieldDefinition
	omitExcerpt    bool
	// omitNoIndexTypes keeps out the types the SEO settings mark noindex.
	omitNoIndexTypes bool
}

// PriceFilterValue compares an exact decimal amount in a single currency.
type PriceFilterValue struct {
	Amount   string
	Currency string
}

// FilterExpr names stable schema field IDs, never SQL identifiers. Quantifiers
// name a container field; their children are evaluated within one occurrence.
// Separate any expressions can match different rows. all over no rows is true.
type FilterExpr struct {
	Op       string
	FieldID  uuid.UUID
	Value    any
	Children []FilterExpr
}

// ListPublished reads the current public selection. A field filter requires one
// explicit content type to resolve its field IDs and comparison rules.
func (s *Store) ListPublished(ctx context.Context, q ArchiveQuery) ([]PublishedItem, error) {
	if len(q.ChoiceFilters) != 0 || q.ArchiveSlug != "" || q.AttachedPage || q.RelatedTo != uuid.Nil {
		return nil, ErrInvalid
	}
	return s.listPublished(ctx, q, uuid.Nil, nil, nil)
}

const archiveMetadataColumnsSQL = `p.content_id,p.type_id,p.site_id,p.host_id,p.locale,p.title,p.canonical_path,p.revision,p.publication_generation,p.published_at`
const archiveItemColumnsSQL = "SELECT " + archiveMetadataColumnsSQL + ",COALESCE(p.updated_at,p.published_at)"
const archiveLinkColumnsSQL = archiveItemColumnsSQL + ",''"

// A posts page represents a live archive. Its saved description, like its
// saved blocks, belongs only to the editor while that assignment is active.
const archiveColumnsSQL = archiveItemColumnsSQL + `,
	CASE WHEN p.excerpt IS NULL THEN '' WHEN EXISTS (SELECT 1 FROM reading_posts_pages pp
		WHERE pp.site_id=p.site_id AND pp.host_id=p.host_id AND pp.locale=p.locale AND pp.content_id=p.content_id)
	THEN '' ELSE p.excerpt END`
const archiveActiveTypeSQL = ` AND (SELECT 1 FROM content_types t
	WHERE t.type_id=p.type_id AND t.site_id=p.site_id AND t.provisioning_state='active') IS NOT NULL`
const archiveSourceSQL = ` FROM published_items p WHERE p.site_id=? AND p.locale=? AND p.visibility='public'` + archiveActiveTypeSQL
const archiveProjectionSQL = archiveColumnsSQL + archiveSourceSQL

// Both subqueries can match at most one primary key. Testing existence with a
// scalar null check keeps the ordered publication scan as the driving relation.
const archiveHostSQL = ` AND p.host_id=? AND (SELECT 1 FROM routes r
	WHERE r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
		AND r.normalized_path=p.canonical_path AND r.kind='canonical') IS NOT NULL
	AND (SELECT 1 FROM article_revisions a WHERE a.content_id=p.content_id
		AND a.type_id=p.type_id AND a.revision=p.revision) IS NOT NULL`

const archiveOrderSQL = " ORDER BY p.published_at DESC,p.content_id DESC LIMIT ?"
const stickyArchiveOrderSQL = " ORDER BY p.sticky DESC,p.published_at DESC,p.content_id DESC LIMIT ?"

func (s *Store) archiveOrderedSource(q ArchiveQuery) string {
	if s.engine == PostgreSQL || q.HostID == uuid.Nil || q.StickyFirst {
		return archiveSourceSQL
	}
	// InnoDB can otherwise select the sticky index for a chronological
	// continuation and sort the entire remaining host or type scope.
	index := "published_host_archive_idx"
	if q.TypeID != uuid.Nil {
		index = "published_host_type_archive_idx"
	}
	return strings.Replace(archiveSourceSQL, "published_items p", "published_items p FORCE INDEX ("+index+")", 1)
}

func (s *Store) listPublished(ctx context.Context, q ArchiveQuery, termID uuid.UUID, snapshot *sql.Tx, search []string) ([]PublishedItem, error) {
	if q.SiteID == uuid.Nil || q.Locale == "" || len(q.Locale) > 35 || q.Limit < 0 || q.Limit > maxPostsPerPage+1 ||
		(q.StickyFirst && q.HostID == uuid.Nil) {
		return nil, ErrInvalid
	}
	if q.Limit == 0 {
		q.Limit = 20
	}
	locale, err := normalizeLocale(q.Locale)
	if err != nil {
		return nil, err
	}
	// Keep the projection as the ordered driving relation. A registry JOIN can
	// make MySQL start with a few types, scan all their items, then filesort the
	// entire archive before LIMIT. This scalar PK lookup cannot be flattened to
	// that join, and excludes inactive/wrong-site types before page selection.
	columns := archiveColumnsSQL
	if q.omitExcerpt {
		columns = archiveLinkColumnsSQL
	}
	if q.StickyFirst {
		columns += ",p.sticky"
	}
	withSearchPolicy := len(search) > 0 && !q.omitExcerpt
	if withSearchPolicy {
		columns += `,COALESCE((SELECT d.field_policy_version FROM content_search_documents d
			WHERE d.content_id=p.content_id AND d.scope='public'),0)`
	}
	source := archiveSourceSQL
	if termID == uuid.Nil && len(search) == 0 && q.Filter == nil {
		source = s.archiveOrderedSource(q)
	}
	query := columns + source
	args := []any{s.id(q.SiteID), locale}
	if q.HostID != uuid.Nil {
		query += archiveHostSQL
		args = append(args, s.id(q.HostID))
	}
	if q.typedArchive {
		query += ` AND EXISTS (SELECT 1 FROM content_items i WHERE i.content_id=p.content_id
			AND i.site_id=p.site_id AND i.type_id=p.type_id AND i.trashed=FALSE
			AND i.publication_generation=p.publication_generation)`
	}
	if q.TypeID != uuid.Nil {
		query += " AND p.type_id=?"
		args = append(args, s.id(q.TypeID))
	}
	if q.omitNoIndexTypes {
		query += searchableType
	}
	if termID != uuid.Nil {
		query += ` AND EXISTS (SELECT 1 FROM term_assignments term
			WHERE term.site_id=p.site_id AND term.content_id=p.content_id AND term.revision=p.revision AND term.term_id=?)`
		args = append(args, s.id(termID))
	}
	operation := "public_archive_listing"
	if len(search) > 0 {
		predicates, terms := publicSearchPredicatesWithPolicy(search, !q.omitExcerpt)
		query += predicates
		args = append(args, terms...)
		operation = "public_search"
	}
	if q.After != nil {
		instant, valid := archiveInstant(q.After.PublishedAt)
		if q.After.ContentID == uuid.Nil || !valid {
			return nil, ErrInvalid
		}
		// An ordinary cursor never returns to the earlier sticky phase. A
		// sticky cursor continues within that phase and can use all ordinary
		// rows for lookahead and a page that straddles the boundary.
		if q.StickyFirst && q.After.Sticky && s.engine == PostgreSQL {
			query += " AND (p.sticky,p.published_at,p.content_id)<(TRUE,?,?)"
			args = append(args, instant, s.id(q.After.ContentID))
		} else {
			query += " AND "
			if q.StickyFirst && q.After.Sticky {
				query += "(p.sticky=FALSE OR (p.sticky=TRUE AND "
			} else if q.StickyFirst {
				query += "p.sticky=FALSE AND "
			}
			// InnoDB seeks the expanded comparison while PostgreSQL can use
			// the two chronology keys directly as a row comparison.
			if s.engine == PostgreSQL {
				query += "(p.published_at,p.content_id)<(?,?)"
				args = append(args, instant, s.id(q.After.ContentID))
			} else {
				query += "(p.published_at<? OR (p.published_at=? AND p.content_id<?))"
				args = append(args, instant, instant, s.id(q.After.ContentID))
			}
			if q.StickyFirst && q.After.Sticky {
				query += "))"
			}
		}
	}
	var reader interface {
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	} = s.db
	if snapshot != nil {
		reader = snapshot
	}
	if q.Filter != nil {
		if q.TypeID == uuid.Nil {
			return nil, fmt.Errorf("%w: filters require one content type", ErrInvalid)
		}
		fields := q.choiceFields
		if fields == nil {
			// Use one snapshot for both the active filter policy and its facts.
			tx := snapshot
			if tx == nil {
				tx, err = s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
				if err != nil {
					return nil, err
				}
				defer tx.Rollback()
				reader = tx
			}
			fields, err = s.activeArchiveFilterFields(ctx, tx, q)
			if err != nil {
				return nil, err
			}
		}
		if q.choiceSchemas != nil {
			if len(q.choiceSchemas) == 0 {
				query += " AND FALSE"
			} else {
				query += ` AND (SELECT a.schema_version FROM article_revisions a WHERE a.content_id=p.content_id
					AND a.type_id=p.type_id AND a.revision=p.revision) IN (` + strings.Repeat("?,", len(q.choiceSchemas)-1) + "?)"
				for _, version := range q.choiceSchemas {
					args = append(args, version)
				}
			}
		}
		predicate, values, err := s.compileFilter(q.TypeID, fields, *q.Filter)
		if err != nil {
			return nil, err
		}
		query += " AND " + predicate
		args = append(args, values...)
	}
	if q.StickyFirst {
		query += stickyArchiveOrderSQL
	} else {
		query += archiveOrderSQL
	}
	args = append(args, q.Limit)
	defer diagnostics.SQL(ctx, operation, query, time.Now())
	rows, err := reader.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	if withSearchPolicy {
		return scanSearchIndexItems(rows, q.Limit, q.StickyFirst)
	}
	return scanArchiveItems(rows, q.Limit, q.StickyFirst)
}

func (s *Store) activeArchiveFilterFields(ctx context.Context, tx *sql.Tx, q ArchiveQuery) ([]FieldDefinition, error) {
	var definition []byte
	const query = `SELECT v.definition FROM schema_versions v JOIN content_types t
		ON t.type_id=v.type_id AND t.active_schema_version=v.schema_version
		WHERE t.type_id=? AND t.site_id=? AND t.provisioning_state='active'`
	started := time.Now()
	err := tx.QueryRowContext(ctx, s.bind(query), s.id(q.TypeID), s.id(q.SiteID)).Scan(&definition)
	diagnostics.SQL(ctx, "public_archive_filter_schema", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decodeSchemaDefinition(definition)
}

// scanPublishedItems reads the shared public projection used by archive and
// search queries. Visibility and route checks belong in the selecting SQL.
func scanPublishedItems(rows *sql.Rows, capacity int) ([]PublishedItem, error) {
	return scanArchiveItems(rows, capacity, false)
}

func scanArchiveItems(rows *sql.Rows, capacity int, stickyFirst bool) ([]PublishedItem, error) {
	defer rows.Close()
	items := make([]PublishedItem, 0, capacity)
	for rows.Next() {
		var item PublishedItem
		var extra []any
		if stickyFirst {
			extra = append(extra, &item.Sticky)
		}
		if err := scanPublishedItem(rows, &item, extra...); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func scanPublishedItem(rows *sql.Rows, item *PublishedItem, extra ...any) error {
	fields := []any{&item.ContentID, &item.TypeID, &item.SiteID, &item.HostID, &item.Locale, &item.Title,
		&item.Path, &item.Revision, &item.Generation, &item.PublishedAt, &item.UpdatedAt, &item.Excerpt}
	if err := rows.Scan(append(fields, extra...)...); err != nil {
		return err
	}
	item.PublishedAt = item.PublishedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return nil
}

type filterCompiler struct {
	store     *Store
	table     string
	fields    map[uuid.UUID]FieldDefinition
	projected map[uuid.UUID]bool
	args      []any
	nodes     int
}

func (s *Store) compileFilter(typeID uuid.UUID, fields []FieldDefinition, expr FilterExpr) (string, []any, error) {
	if typeID == uuid.Nil || validateFields(fields) != nil {
		return "", nil, ErrInvalid
	}
	c := filterCompiler{store: s, table: "published_field_values", fields: make(map[uuid.UUID]FieldDefinition, len(fields)), projected: projectedFields(fields)}
	for _, field := range fields {
		c.fields[field.ID] = field
	}
	query, err := c.expression(expr, uuid.Nil, "", 0)
	return query, c.args, err
}

func (c *filterCompiler) expression(expr FilterExpr, parent uuid.UUID, parentAlias string, depth int) (string, error) {
	c.nodes++
	if c.nodes > 64 || depth > 16 || len(expr.Children) > 64 {
		return "", fmt.Errorf("%w: filter complexity limit", ErrInvalid)
	}
	if expr.Op == "and" || expr.Op == "or" || expr.Op == "not" {
		if expr.FieldID != uuid.Nil || expr.Value != nil || len(expr.Children) == 0 || (expr.Op == "not" && len(expr.Children) != 1) {
			return "", ErrInvalid
		}
		parts, err := c.children(expr.Children, parent, parentAlias, depth)
		if err != nil {
			return "", err
		}
		if expr.Op == "not" {
			return "(NOT " + parts[0] + ")", nil
		}
		join := " AND "
		if expr.Op == "or" {
			join = " OR "
		}
		return "(" + strings.Join(parts, join) + ")", nil
	}
	field, ok := c.fields[expr.FieldID]
	if !ok || field.ParentID != parent {
		return "", fmt.Errorf("%w: unknown field or incompatible parent scope", ErrInvalid)
	}
	quantifier := expr.Op == "any" || expr.Op == "all" || expr.Op == "none" || expr.Op == "sameRow"
	if !field.Filterable && !(quantifier && field.Kind == "container" && c.projected[field.ID]) {
		return "", fmt.Errorf("%w: field is not exposed for public filtering", ErrInvalid)
	}
	alias := fmt.Sprintf("f%d", c.nodes)
	base := "SELECT 1 FROM " + c.table + " " + alias + " WHERE " + alias + ".content_id=p.content_id AND " + alias + ".type_id=p.type_id AND " + alias + ".revision=p.revision AND " + alias + ".publication_generation=p.publication_generation AND " + alias + ".field_id=? AND "
	c.args = append(c.args, c.store.id(field.ID))
	if parentAlias == "" {
		base += alias + ".parent_value_id IS NULL"
	} else {
		base += alias + ".parent_value_id=" + parentAlias + ".value_id"
	}
	switch expr.Op {
	case "any", "all", "none", "sameRow":
		if field.Kind != "container" || expr.Value != nil || len(expr.Children) == 0 {
			return "", ErrInvalid
		}
		parts, err := c.children(expr.Children, field.ID, alias, depth)
		if err != nil {
			return "", err
		}
		predicate := "(" + strings.Join(parts, " AND ") + ")"
		base += " AND " + alias + ".state='container' AND "
		if expr.Op == "all" {
			return "NOT EXISTS (" + base + "NOT " + predicate + ")", nil
		}
		if expr.Op == "none" {
			return "NOT EXISTS (" + base + predicate + ")", nil
		}
		return "EXISTS (" + base + predicate + ")", nil
	case "missing", "exists", "null":
		if expr.Value != nil || len(expr.Children) != 0 {
			return "", ErrInvalid
		}
		if expr.Op == "missing" {
			return "NOT EXISTS (" + base + ")", nil
		}
		if expr.Op == "null" {
			base += " AND " + alias + ".state='null'"
		}
		return "EXISTS (" + base + ")", nil
	default:
		if len(expr.Children) != 0 {
			return "", ErrInvalid
		}
		operators := map[string]string{"eq": "=", "ne": "<>", "lt": "<", "lte": "<=", "gt": ">", "gte": ">="}
		operator, ok := operators[expr.Op]
		if !ok {
			return "", fmt.Errorf("%w: unknown filter operator", ErrInvalid)
		}
		column, value, err := filterValue(field, expr.Op, expr.Value)
		if err != nil {
			return "", err
		}
		if field.Kind == "reference" {
			value = c.store.id(value.(uuid.UUID))
		}
		left, right := alias+"."+column, "?"
		if field.Kind == "price" {
			price := value.(PriceFilterValue)
			base += " AND " + alias + ".currency=?"
			c.args = append(c.args, price.Currency)
			value = price.Amount
		}
		switch field.Kind {
		case "integer", "decimal", "boolean", "price":
			if c.store.engine == MySQL || c.store.engine == MariaDB {
				left, right = alias+".numeric_value", "CAST(? AS DECIMAL(38,12))"
				if field.Kind != "price" {
					base += " AND " + alias + ".currency IS NULL"
				}
				if boolean, ok := value.(bool); ok {
					value = int64(0)
					if boolean {
						value = int64(1)
					}
				}
			} else if field.Kind == "decimal" || field.Kind == "price" {
				// Bind the exact decimal string as text before converting to numeric.
				right = "CAST(CAST(? AS TEXT) AS DECIMAL(38,12))"
			}
		}
		if field.Kind == "text" {
			if expr.Op == "eq" {
				sum := sha256.Sum256([]byte(value.(string)))
				base += " AND " + alias + ".text_hash=?"
				c.args = append(c.args, sum[:])
			}
			// UTF-8 byte order and significant trailing spaces are the portable
			// filter contract; human language sorting belongs to another API.
			if c.store.engine == PostgreSQL {
				left += ` COLLATE "C"`
			} else {
				left, right = "CAST("+left+" AS BINARY)", "CAST(? AS BINARY)"
			}
		}
		c.args = append(c.args, value)
		return "EXISTS (" + base + " AND " + alias + ".state='scalar' AND " + left + operator + right + ")", nil
	}
}

func (c *filterCompiler) children(expressions []FilterExpr, parent uuid.UUID, alias string, depth int) ([]string, error) {
	parts := make([]string, 0, len(expressions))
	for _, expression := range expressions {
		part, err := c.expression(expression, parent, alias, depth+1)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part)
	}
	return parts, nil
}

func filterValue(field FieldDefinition, op string, value any) (string, any, error) {
	switch field.Kind {
	case "text":
		if v, ok := value.(string); ok && len(v) <= MaxJSONBytes && portableText(v) && (field.MaxLength == 0 || utf8.RuneCountInString(v) <= field.MaxLength) {
			return "text_value", v, nil
		}
	case "integer":
		if v, ok := value.(int64); ok {
			return "integer_value", v, nil
		}
	case "decimal":
		if v, ok := value.(string); ok && decimalPattern.MatchString(v) {
			return "decimal_value", v, nil
		}
	case "price":
		if v, ok := value.(PriceFilterValue); ok && decimalPattern.MatchString(v.Amount) && currencyPattern.MatchString(v.Currency) {
			return "decimal_value", v, nil
		}
		return "", nil, fmt.Errorf("%w: price comparisons require an exact decimal amount and uppercase currency", ErrInvalid)
	case "boolean":
		if v, ok := value.(bool); ok && (op == "eq" || op == "ne") {
			return "boolean_value", v, nil
		}
	case "date":
		if v, ok := value.(string); ok {
			if t, err := time.Parse("2006-01-02", v); err == nil && t.Year() >= 1000 {
				return "date_value", v, nil
			}
		}
	case "instant":
		if v, ok := value.(time.Time); ok {
			if instant, valid := archiveInstant(v); valid {
				return "instant_value", instant, nil
			}
		}
	case "reference":
		if v, ok := value.(uuid.UUID); ok && v != uuid.Nil && (op == "eq" || op == "ne") {
			return "reference_value", v, nil
		}
	}
	return "", nil, fmt.Errorf("%w: incompatible field comparison", ErrInvalid)
}

func archiveInstant(value time.Time) (time.Time, bool) {
	instant := value.UTC().Truncate(time.Microsecond)
	return instant, instant.Year() >= 1000 && instant.Year() <= 9999
}
