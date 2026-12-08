package semantic

import (
	"context"
	"math"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func mariaLanguageScope(scope Scope, locales []string, prefix string) (string, []any) {
	base := mariaScopeArgs(scope)
	args := []any{base[0], base[1], base[2], base[4]}
	for _, locale := range locales {
		args = append(args, locale)
	}
	return prefix + "site_id=? AND " + prefix + "host_id=? AND " + prefix + "epoch=? AND " + prefix + "profile=? AND " + prefix + "locale IN (" + strings.Repeat("?,", len(locales)-1) + "?)", args
}

func (i *MariaDBIndex) ReadyLanguages(ctx context.Context, scope Scope, locales []string) ([]string, error) {
	if !validLanguageScopes(scope, locales) {
		return nil, errIndexScope
	}
	filter, args := mariaLanguageScope(scope, locales, "")
	rows, err := i.queries.QueryContext(ctx, "SELECT locale FROM "+i.active+" WHERE "+filter+" ORDER BY locale", args...)
	if err != nil {
		return nil, indexError(ctx, "could not read MariaDB semantic language activation")
	}
	defer rows.Close()
	var ready []string
	for rows.Next() {
		var locale string
		if err := rows.Scan(&locale); err != nil {
			return nil, indexError(ctx, "could not read MariaDB semantic language activation")
		}
		ready = append(ready, locale)
	}
	if rows.Err() != nil {
		return nil, indexError(ctx, "could not read MariaDB semantic language activation")
	}
	return ready, nil
}

func (i *MariaDBIndex) NearestLanguages(ctx context.Context, scope Scope, locales []string, query []float32, limit int, maxDistance float64) ([]storage.PublishedItem, error) {
	if !validLanguageScopes(scope, locales) {
		return nil, errIndexScope
	}
	if limit < 1 || limit > storage.MaxSearchLanguageCandidates || math.IsNaN(maxDistance) || maxDistance < 0 || maxDistance > 2 {
		return nil, errIndexSearch
	}
	if len(query) != i.dimensions {
		return nil, errIndexVector
	}
	vector, err := mariaUnitVector(query)
	if err != nil {
		return nil, err
	}
	filter, args := mariaLanguageScope(scope, locales, "p.")
	args = append([]any{vector}, args...)
	args = append(args, maxDistance, limit)
	rows, err := i.queries.QueryContext(ctx, `SELECT content_id,locale,revision,generation,field_policy_version FROM (
		SELECT p.content_id,p.locale,p.revision,p.generation,p.field_policy_version,
		MIN(VEC_DISTANCE_COSINE(p.embedding,CAST(? AS BINARY))) AS distance
		FROM `+i.passages+` p WHERE `+filter+`
		AND EXISTS (SELECT 1 FROM `+i.active+` a WHERE a.site_id=p.site_id AND a.host_id=p.host_id
		AND a.epoch=p.epoch AND a.profile=p.profile AND a.locale=p.locale)
		GROUP BY p.content_id,p.locale,p.revision,p.generation,p.field_policy_version
	) ranked WHERE distance <= ? ORDER BY distance,content_id LIMIT ?`, args...)
	if err != nil {
		return nil, indexError(ctx, "could not query MariaDB semantic language candidates")
	}
	defer rows.Close()
	items := make([]storage.PublishedItem, 0, limit)
	for rows.Next() {
		var item storage.PublishedItem
		if err := rows.Scan(&item.ContentID, &item.Locale, &item.Revision, &item.Generation, &item.FieldPolicyVersion); err != nil {
			return nil, indexError(ctx, "could not read MariaDB semantic language candidates")
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		return nil, indexError(ctx, "could not read MariaDB semantic language candidates")
	}
	return items, nil
}
