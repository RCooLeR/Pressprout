package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const MaxPublicFieldFilters = 4
const MaxPublicFieldFilterBytes = 1024
const MaxPublicFieldSchemaVersions = 128

// PublicFieldFilter is an exact match against a public, indexed scalar field.
type PublicFieldFilter struct{ Key, Value string }

// PublicFieldCursor retains the complete deterministic ordering tuple and policy.
type PublicFieldCursor struct {
	ID          uuid.UUID
	PublishedAt time.Time
	SortValue   *int64
	Policy      string
}
type PublicFieldQuery struct {
	Base    PublicContentQuery
	Filters []PublicFieldFilter
	Sort    string
	After   *PublicFieldCursor
}
type PublicFieldItem struct {
	PublicContentSummary
	SortValue *int64
}
type PublicFieldPage struct {
	Items  []PublicFieldItem
	Policy string
}

// ListPublicFieldContent reads policy, historical field visibility and current
// public projections in a single snapshot. Field values never enter the DTO.
func (s *Store) ListPublicFieldContent(ctx context.Context, q PublicFieldQuery) (PublicFieldPage, error) {
	var page PublicFieldPage
	base := q.Base
	if !validPublicContentQuery(base) || base.Namespace == "" || base.After != nil || base.SoftwareRelease != "" || base.TopicID != "" || !base.UpdatedSince.IsZero() || len(q.Filters) > MaxPublicFieldFilters || len(q.Filters) == 0 && q.Sort == "" {
		return page, ErrInvalid
	}
	seen := map[string]bool{}
	for _, f := range q.Filters {
		if f.Key == "" || len(f.Key) > 128 || !portableText(f.Key) || seen[f.Key] || f.Value == "" || len(f.Value) > MaxPublicFieldFilterBytes || !portableText(f.Value) {
			return page, ErrInvalid
		}
		seen[f.Key] = true
	}
	sortKey := strings.TrimPrefix(q.Sort, "-")
	if q.Sort != "" && (sortKey == "" || len(sortKey) > 128 || !portableText(sortKey)) {
		return page, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, base); err != nil {
		return page, err
	}
	resolved, err := s.resolvePublicFieldPolicy(ctx, tx, q)
	if err != nil {
		return page, err
	}
	typeID, namespace, key, label := resolved.typeID, resolved.namespace, resolved.key, resolved.label
	sortDef, active, expressions, eligible := resolved.sortDef, resolved.active, resolved.expressions, resolved.eligible
	page.Policy = resolved.policy
	page.Items = []PublicFieldItem{}
	if len(eligible) == 0 {
		return page, tx.Commit()
	}
	query, args, err := s.publicFieldContentSQL(q, namespace, key, label, typeID, sortDef, active, expressions, eligible)
	if err != nil {
		return page, err
	}
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item PublicFieldItem
		var release, topic string
		var value sql.NullInt64
		if err = scanPublishedItem(rows, &item.PublishedItem, &item.Type.Namespace, &item.Type.Key, &item.Type.Label, &release, &topic, &value); err != nil {
			return page, err
		}
		item.Type.ID = typeID
		if value.Valid {
			n := value.Int64
			item.SortValue = &n
		}
		if release != "" {
			item.Documentation = &PublicDocumentationIdentity{SoftwareRelease: release, TopicID: topic}
		}
		page.Items = append(page.Items, item)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	rows.Close()
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}

type publicFieldPolicy struct {
	typeID                        uuid.UUID
	namespace, key, label, policy string
	sortDef                       FieldDefinition
	active                        []FieldDefinition
	expressions                   []FilterExpr
	eligible                      []int64
}

func (s *Store) resolvePublicFieldPolicy(ctx context.Context, tx *sql.Tx, q PublicFieldQuery) (publicFieldPolicy, error) {
	base := q.Base
	sortKey := strings.TrimPrefix(q.Sort, "-")
	var err error
	var typeID uuid.UUID
	var namespace, key, label string
	var version int64
	var raw []byte
	const schema = `SELECT t.type_id,t.namespace,t.api_key,t.label,t.active_schema_version,v.definition FROM content_types t JOIN schema_versions v ON v.type_id=t.type_id AND v.schema_version=t.active_schema_version WHERE t.site_id=? AND t.namespace=? AND t.api_key=? AND t.provisioning_state='active'`
	err = tx.QueryRowContext(ctx, s.bind(schema), s.id(base.SiteID), base.Namespace, base.TypeKey).Scan(&typeID, &namespace, &key, &label, &version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return publicFieldPolicy{}, ErrNotFound
	}
	if err != nil {
		return publicFieldPolicy{}, err
	}
	if namespace != base.Namespace || key != base.TypeKey {
		return publicFieldPolicy{}, ErrNotFound
	}
	// Type identities are discoverable only when a current public edition exists.
	var count int
	err = tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM (SELECT p.content_id"+publicContentSource+" AND p.type_id=? LIMIT 1) public_type"), s.id(base.SiteID), base.Locale, s.id(base.HostID), s.id(typeID)).Scan(&count)
	if err != nil {
		return publicFieldPolicy{}, err
	}
	if count == 0 {
		return publicFieldPolicy{}, ErrNotFound
	}
	active, err := decodeSchemaDefinition(raw)
	if err != nil {
		return publicFieldPolicy{}, err
	}
	fingerprint := sha256.Sum256(append(append([]byte(typeID.String()+"/"+strconv.FormatInt(version, 10)+"/"), raw...), 0))
	policy := hex.EncodeToString(fingerprint[:])
	if q.After != nil && (q.After.Policy != policy || q.After.ID == uuid.Nil || !(ArchiveCursor{ContentID: q.After.ID, PublishedAt: q.After.PublishedAt}).Valid() || q.Sort == "" && q.After.SortValue != nil) {
		return publicFieldPolicy{}, ErrInvalid
	}
	byKey := map[string]FieldDefinition{}
	for _, f := range active {
		if f.ParentID == uuid.Nil && f.VisibleInPublicAPI() && f.Filterable && (f.Kind == "text" || f.Kind == "integer") && !f.ReferenceList {
			byKey[f.Key] = f
		}
	}
	required := map[uuid.UUID]FieldDefinition{}
	expressions := make([]FilterExpr, 0, len(q.Filters))
	for _, f := range q.Filters {
		def, ok := byKey[f.Key]
		if !ok {
			return publicFieldPolicy{}, ErrInvalid
		}
		var value any = f.Value
		if def.Kind == "integer" {
			n, e := strconv.ParseInt(f.Value, 10, 64)
			if e != nil || strconv.FormatInt(n, 10) != f.Value {
				return publicFieldPolicy{}, ErrInvalid
			}
			value = n
		}
		expressions = append(expressions, FilterExpr{Op: "eq", FieldID: def.ID, Value: value})
		required[def.ID] = def
	}
	var sortDef FieldDefinition
	if q.Sort != "" {
		var ok bool
		sortDef, ok = byKey[sortKey]
		if !ok || sortDef.Kind != "integer" {
			return publicFieldPolicy{}, ErrInvalid
		}
		required[sortDef.ID] = sortDef
	}
	versions, err := s.publicFieldSchemaVersions(ctx, tx, base, typeID)
	if err != nil {
		return publicFieldPolicy{}, err
	}
	eligible := make([]int64, 0, len(versions))
	for _, v := range versions {
		retained := active
		if v != version {
			retained, err = s.retainedSchema(ctx, tx, typeID, v)
			if err != nil {
				return publicFieldPolicy{}, err
			}
		}
		have := map[uuid.UUID]FieldDefinition{}
		for _, f := range retained {
			have[f.ID] = f
		}
		ok := true
		for id, current := range required {
			old, found := have[id]
			if !found || old.ParentID != uuid.Nil || !old.VisibleInPublicAPI() || !old.Filterable || old.Kind != current.Kind || old.ReferenceList {
				ok = false
				break
			}
		}
		if ok {
			eligible = append(eligible, v)
		}
	}
	return publicFieldPolicy{typeID, namespace, key, label, policy, sortDef, active, expressions, eligible}, nil
}

// publicFieldContentSQL builds the page-limited selection for execution and plan checks.
func (s *Store) publicFieldContentSQL(q PublicFieldQuery, namespace, key, label string, typeID uuid.UUID, sortDef FieldDefinition, active []FieldDefinition, expressions []FilterExpr, eligible []int64) (string, []any, error) {
	base := q.Base
	desc := strings.HasPrefix(q.Sort, "-")
	sortSQL := "NULL"
	source := publicContentSource
	args := []any{namespace, key, label}
	if q.Sort != "" {
		sortSQL = "ord.integer_value"
		source = strings.Replace(source, "FROM published_items p JOIN content_items i", `FROM published_items p LEFT JOIN published_field_values ord ON ord.content_id=p.content_id AND ord.type_id=p.type_id AND ord.revision=p.revision AND ord.publication_generation=p.publication_generation AND ord.field_id=? AND ord.parent_value_id IS NULL AND ord.state='scalar' JOIN content_items i`, 1)
		args = append(args, s.id(sortDef.ID))
	}
	query := archiveColumnsSQL + `,? ,? ,? ,` + publicDocumentationReleaseSQL + `,` + publicDocumentationTopicSQL + `,` + sortSQL + source + ` AND p.type_id=?`
	args = append(args, s.id(base.SiteID), base.Locale, s.id(base.HostID), s.id(typeID))
	if base.TermID != uuid.Nil {
		query += publicTermMembershipSQL
		args = append(args, s.id(base.TermID))
	}
	query += ` AND (SELECT a.schema_version FROM article_revisions a WHERE a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision) IN (` + strings.TrimRight(strings.Repeat("?,", len(eligible)), ",") + ")"
	for _, v := range eligible {
		args = append(args, v)
	}
	if len(expressions) > 0 {
		expr := expressions[0]
		if len(expressions) > 1 {
			expr = FilterExpr{Op: "and", Children: expressions}
		}
		predicate, values, e := s.compileFilter(typeID, active, expr)
		if e != nil {
			return "", nil, e
		}
		query += " AND " + predicate
		args = append(args, values...)
	}
	if q.After != nil {
		instant, _ := archiveInstant(q.After.PublishedAt)
		tie := `(p.published_at<? OR (p.published_at=? AND p.content_id<?))`
		if q.Sort == "" {
			query += " AND " + tie
			args = append(args, instant, instant, s.id(q.After.ID))
		} else if q.After.SortValue == nil {
			query += " AND ord.integer_value IS NULL AND " + tie
			args = append(args, instant, instant, s.id(q.After.ID))
		} else {
			op := ">"
			if desc {
				op = "<"
			}
			query += " AND (ord.integer_value IS NULL OR ord.integer_value " + op + " ? OR (ord.integer_value=? AND " + tie + "))"
			args = append(args, *q.After.SortValue, *q.After.SortValue, instant, instant, s.id(q.After.ID))
		}
	}
	if q.Sort == "" {
		query += archiveOrderSQL
	} else {
		direction := "ASC"
		if desc {
			direction = "DESC"
		}
		query += ` ORDER BY CASE WHEN ord.integer_value IS NULL THEN 1 ELSE 0 END ASC,ord.integer_value ` + direction + `,p.published_at DESC,p.content_id DESC LIMIT ?`
	}
	args = append(args, base.Limit)
	return query, args, nil
}

func (s *Store) publicFieldSchemaVersions(ctx context.Context, tx *sql.Tx, q PublicContentQuery, typeID uuid.UUID) ([]int64, error) {
	query := `SELECT DISTINCT (SELECT a.schema_version FROM article_revisions a WHERE a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision)` + publicContentSource + ` AND p.type_id=? LIMIT ?`
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(q.SiteID), q.Locale, s.id(q.HostID), s.id(typeID), MaxPublicFieldSchemaVersions+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []int64
	for rows.Next() {
		var v int64
		if err = rows.Scan(&v); err != nil {
			return nil, err
		}
		result = append(result, v)
		if len(result) > MaxPublicFieldSchemaVersions {
			return nil, fmt.Errorf("%w: public field query exceeds schema version limit", ErrConflict)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(result)
	return result, nil
}
