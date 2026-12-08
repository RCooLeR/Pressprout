package semantic

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// LanguageVectorIndex is optional so existing single-language implementations
// retain their contract. Queries compare one encoded question globally.
type LanguageVectorIndex interface {
	ReadyLanguages(context.Context, Scope, []string) ([]string, error)
	NearestLanguages(context.Context, Scope, []string, []float32, int, float64) ([]storage.PublishedItem, error)
}

func validLanguageScopes(scope Scope, locales []string) bool {
	if !scope.valid() || len(locales) < 1 || len(locales) > 32 {
		return false
	}
	seen := make(map[string]bool, len(locales))
	for _, locale := range locales {
		canonical, err := storage.CanonicalLocale(locale)
		if err != nil || canonical != locale || seen[locale] {
			return false
		}
		seen[locale] = true
	}
	return true
}

func postgresLanguageScope(scope Scope, locales []string, prefix string) (string, []any) {
	args := []any{scope.SiteID, scope.HostID, scope.Epoch, scope.Profile}
	marks := make([]string, len(locales))
	for n, locale := range locales {
		args = append(args, locale)
		marks[n] = fmt.Sprintf("$%d", len(args))
	}
	return prefix + "site_id=$1 AND " + prefix + "host_id=$2 AND " + prefix + "epoch=$3 AND " + prefix + "profile=$4 AND " + prefix + "locale IN (" + strings.Join(marks, ",") + ")", args
}

func (i *Index) ReadyLanguages(ctx context.Context, scope Scope, locales []string) ([]string, error) {
	if !validLanguageScopes(scope, locales) {
		return nil, errIndexScope
	}
	filter, args := postgresLanguageScope(scope, locales, "")
	rows, err := i.pool.Query(ctx, "SELECT locale FROM pressprout_semantic.active_scopes WHERE "+filter+" ORDER BY locale", args...)
	if err != nil {
		return nil, indexError(ctx, "could not read semantic language activation")
	}
	defer rows.Close()
	var ready []string
	for rows.Next() {
		var locale string
		if err := rows.Scan(&locale); err != nil {
			return nil, indexError(ctx, "could not read semantic language activation")
		}
		ready = append(ready, locale)
	}
	if rows.Err() != nil {
		return nil, indexError(ctx, "could not read semantic language activation")
	}
	return ready, nil
}

func (i *Index) NearestLanguages(ctx context.Context, scope Scope, locales []string, query []float32, limit int, maxDistance float64) ([]storage.PublishedItem, error) {
	if !validLanguageScopes(scope, locales) {
		return nil, errIndexScope
	}
	if limit < 1 || limit > storage.MaxSearchLanguageCandidates || math.IsNaN(maxDistance) || maxDistance < 0 || maxDistance > 2 {
		return nil, errIndexSearch
	}
	literal, err := unitVector(query)
	if err != nil {
		return nil, err
	}
	filter, args := postgresLanguageScope(scope, locales, "p.")
	base := len(args) + 1
	args = append(args, literal, len(query), maxDistance, limit)
	sql := fmt.Sprintf(`SELECT content_id,locale,revision,generation,field_policy_version FROM (
		SELECT p.content_id,p.locale,p.revision,p.generation,p.field_policy_version,
		MIN(p.embedding OPERATOR(public.<=>) (SELECT $%d::text::public.vector)) AS distance
		FROM pressprout_semantic.passages p WHERE %s AND public.vector_dims(p.embedding)=$%d
		AND EXISTS (SELECT 1 FROM pressprout_semantic.active_scopes a WHERE a.site_id=p.site_id AND a.host_id=p.host_id
		AND a.epoch=p.epoch AND a.profile=p.profile AND a.locale=p.locale)
		GROUP BY p.content_id,p.locale,p.revision,p.generation,p.field_policy_version
	) ranked WHERE distance <= $%d ORDER BY distance,content_id LIMIT $%d`, base, filter, base+1, base+2, base+3)
	rows, err := i.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, indexError(ctx, "could not query semantic language candidates")
	}
	defer rows.Close()
	items := make([]storage.PublishedItem, 0, limit)
	for rows.Next() {
		var item storage.PublishedItem
		if err := rows.Scan(&item.ContentID, &item.Locale, &item.Revision, &item.Generation, &item.FieldPolicyVersion); err != nil {
			return nil, indexError(ctx, "could not read semantic language candidates")
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		return nil, indexError(ctx, "could not read semantic language candidates")
	}
	return items, nil
}
