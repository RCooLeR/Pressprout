package storage

import (
	"context"
	"database/sql"
	"strings"
)

// publicSearchFieldPredicate applies both active and retained public field policy
// to the selected publication, before search pagination or release.
func (s *Store) publicSearchFieldPredicate(policy publicFieldPolicy, words []string) (string, []any, error) {
	if len(policy.eligible) == 0 {
		return " AND 1=0", nil, nil
	}
	clause := ` AND (SELECT a.schema_version FROM article_revisions a WHERE a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision) IN (` + strings.TrimRight(strings.Repeat("?,", len(policy.eligible)), ",") + ")"
	args := make([]any, 0, len(policy.eligible))
	for _, v := range policy.eligible {
		args = append(args, v)
	}
	expr := policy.expressions[0]
	if len(policy.expressions) > 1 {
		expr = FilterExpr{Op: "and", Children: policy.expressions}
	}
	predicate, values, err := s.compileFilter(policy.typeID, policy.active, expr)
	if err != nil {
		return "", nil, err
	}
	clause += " AND " + predicate
	args = append(args, values...)
	search, terms := publicSearchPredicatesWithPolicy(words, true)
	clause += search
	args = append(args, terms...)
	return clause, args, nil
}

func validPublicSearchFilters(filters []PublicFieldFilter) bool {
	if len(filters) < 1 || len(filters) > MaxPublicFieldFilters {
		return false
	}
	seen := map[string]bool{}
	for _, f := range filters {
		if f.Key == "" || len(f.Key) > 128 || !portableText(f.Key) || seen[f.Key] || f.Value == "" || len(f.Value) > MaxPublicFieldFilterBytes || !portableText(f.Value) {
			return false
		}
		seen[f.Key] = true
	}
	return true
}

// publicFilteredSearchSQL builds the exact selection used by search and EXPLAIN checks.
func (s *Store) publicFilteredSearchSQL(q PublicContentQuery, policy publicFieldPolicy, words []string) (string, []any, error) {
	predicate, values, e := s.publicSearchFieldPredicate(policy, words)
	if e != nil {
		return "", nil, e
	}
	query := archiveColumnsSQL + `,COALESCE((SELECT d.field_policy_version FROM content_search_documents d WHERE d.content_id=p.content_id AND d.scope='public'),0)` + publicContentSource + ` AND p.type_id=?` + predicate
	args := []any{s.id(q.SiteID), q.Locale, s.id(q.HostID), s.id(policy.typeID)}
	args = append(args, values...)
	if q.After != nil {
		instant, _ := archiveInstant(q.After.PublishedAt)
		query += ` AND (p.published_at<? OR (p.published_at=? AND p.content_id<?))`
		args = append(args, instant, instant, s.id(q.After.ContentID))
	}
	args = append(args, q.Limit)
	return query + archiveOrderSQL, args, nil
}

// SearchPublicFilteredPage selects matching current publications in one snapshot.
func (s *Store) SearchPublicFilteredPage(ctx context.Context, q PublicContentQuery, filters []PublicFieldFilter, text string, subject bool, expectedPolicy string) ([]PublishedItem, bool, PublicSearchType, error) {
	var selected PublicSearchType
	if !validPublicContentQuery(q) || q.Namespace == "" || q.SoftwareRelease != "" || q.TopicID != "" || !validPublicSearchFilters(filters) {
		return nil, false, selected, ErrInvalid
	}
	words, err := querySearchTerms(text)
	if err != nil || len(words) == 0 {
		return nil, false, selected, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, false, selected, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, q); err != nil {
		return nil, false, selected, err
	}
	policy, err := s.resolvePublicFieldPolicy(ctx, tx, PublicFieldQuery{Base: q, Filters: filters})
	if err != nil {
		return nil, false, selected, err
	}
	selected = PublicSearchType{ID: policy.typeID, Policy: policy.policy}
	if expectedPolicy != "" && expectedPolicy != selected.Policy {
		return nil, false, selected, ErrInvalid
	}
	if subject {
		words = definitionSearchSubject(text)
		if q.After == nil || len(words) == 0 {
			return nil, false, selected, ErrInvalid
		}
	}
	run := func(terms []string) ([]PublishedItem, error) {
		query, args, e := s.publicFilteredSearchSQL(q, policy, terms)
		if e != nil {
			return nil, e
		}
		rows, e := tx.QueryContext(ctx, s.bind(query), args...)
		if e != nil {
			return nil, e
		}
		return scanSearchIndexItems(rows, q.Limit, false)
	}
	hits, err := run(words)
	if err != nil {
		return nil, false, selected, err
	}
	if !subject && q.After == nil && len(hits) == 0 {
		if fallback := definitionSearchSubject(text); len(fallback) > 0 {
			hits, err = run(fallback)
			subject = true
		}
	}
	if err != nil {
		return nil, false, selected, err
	}
	if err = tx.Commit(); err != nil {
		return nil, false, selected, err
	}
	return hits, subject, selected, nil
}
