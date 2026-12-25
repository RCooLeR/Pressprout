package rendering

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

const (
	// MaxThemeQueriesPerRender caps live database queries executed during one
	// template render so a theme cannot amplify a single page request.
	MaxThemeQueriesPerRender = 16
	// DefaultThemeQueryLimit is used when a template passes limit <= 0.
	DefaultThemeQueryLimit = 12
	themeQueryTimeout      = 2 * time.Second
)

// ErrThemeQueryNotFound signals that a referenced item or type does not exist
// publicly; ThemeQueries maps it to nil/0 rather than failing the template.
var ErrThemeQueryNotFound = errors.New("theme query target not found")

// ThemeQueryBackend executes bounded, read-only public queries for a template.
type ThemeQueryBackend interface {
	List(ctx context.Context, namespace, typeKey, locale string, limit int, filters map[string]string) ([]ArchiveItem, error)
	Count(ctx context.Context, namespace, typeKey, locale string, filters map[string]string) (int64, error)
	ByPath(ctx context.Context, path string) (*ArchiveItem, error)
	ByID(ctx context.Context, contentID uuid.UUID) (*ArchiveItem, error)
}

// ThemeQueries exposes read-only, published-only query methods as .Query in
// Go html/template themes. A nil backend returns empty results safely (used
// during compile-time template smoke tests and when no reader is attached).
type ThemeQueries struct {
	ctx           context.Context
	defaultLocale string
	backend       ThemeQueryBackend
	remaining     int
}

// NewThemeQueries constructs a request-scoped query helper bounded by budget.
func NewThemeQueries(ctx context.Context, defaultLocale string, backend ThemeQueryBackend) *ThemeQueries {
	if ctx == nil {
		ctx = context.Background()
	}
	return &ThemeQueries{
		ctx:           ctx,
		defaultLocale: defaultLocale,
		backend:       backend,
		remaining:     MaxThemeQueriesPerRender,
	}
}

func (q *ThemeQueries) takeSlot() error {
	if q == nil || q.backend == nil {
		return nil
	}
	if q.remaining <= 0 {
		return fmt.Errorf("theme query budget exceeded (%d per render)", MaxThemeQueriesPerRender)
	}
	q.remaining--
	return nil
}

func (q *ThemeQueries) callContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(q.ctx, themeQueryTimeout)
}

func parseTypeRef(typeRef string) (namespace, typeKey string, ok bool) {
	if typeRef == "" {
		return "", "", false
	}
	ns, key, hasSlash := strings.Cut(typeRef, "/")
	if !hasSlash {
		ns, key = "core", typeRef
	}
	if !typeKeyPattern.MatchString(ns) || !typeKeyPattern.MatchString(key) {
		return "", "", false
	}
	return ns, key, true
}

func parseFilterPairs(kv []string) (map[string]string, error) {
	if len(kv) == 0 {
		return nil, nil
	}
	if len(kv)%2 != 0 {
		return nil, fmt.Errorf("theme query filters must be key/value pairs")
	}
	if len(kv)/2 > article.MaxArchiveChoiceFilters {
		return nil, fmt.Errorf("theme query exceeds maximum filter count")
	}
	filters := make(map[string]string, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		k, v := kv[i], kv[i+1]
		if k == "" || v == "" {
			return nil, fmt.Errorf("theme query filter key and value must be non-empty")
		}
		filters[k] = v
	}
	return filters, nil
}

// List returns up to limit published items of typeRef ("namespace/type" or "type"
// in core) in the current page locale.
func (q *ThemeQueries) List(typeRef string, limit int) ([]ArchiveItem, error) {
	return q.ListLocale(typeRef, "", limit)
}

// ListWhere filters published items of typeRef in the current page locale by
// exact key/value pairs on theme-visible filterable scalar fields.
func (q *ThemeQueries) ListWhere(typeRef string, limit int, kv ...string) ([]ArchiveItem, error) {
	return q.ListLocale(typeRef, "", limit, kv...)
}

// ListLocale queries published items of typeRef in locale (or the current page
// locale when empty), optionally filtered by key/value pairs.
func (q *ThemeQueries) ListLocale(typeRef, locale string, limit int, kv ...string) ([]ArchiveItem, error) {
	if q == nil || q.backend == nil {
		return nil, nil
	}
	ns, key, ok := parseTypeRef(typeRef)
	if !ok {
		return nil, nil
	}
	filters, err := parseFilterPairs(kv)
	if err != nil {
		return nil, err
	}
	if err := q.takeSlot(); err != nil {
		return nil, err
	}
	if locale == "" {
		locale = q.defaultLocale
	}
	if limit <= 0 {
		limit = DefaultThemeQueryLimit
	}
	if limit > article.MaxArchivePageSize {
		limit = article.MaxArchivePageSize
	}
	ctx, cancel := q.callContext()
	defer cancel()
	items, err := q.backend.List(ctx, ns, key, locale, limit, filters)
	if errors.Is(err, ErrThemeQueryNotFound) {
		return nil, nil
	}
	return items, err
}

// Count returns the number of published items of typeRef in the current page locale.
func (q *ThemeQueries) Count(typeRef string) (int64, error) {
	return q.CountLocale(typeRef, "")
}

// CountWhere counts published items of typeRef in the current page locale
// matching key/value filters on theme-visible filterable scalar fields.
func (q *ThemeQueries) CountWhere(typeRef string, kv ...string) (int64, error) {
	return q.CountLocale(typeRef, "", kv...)
}

// CountLocale counts published items of typeRef in locale (or the current page
// locale when empty), optionally filtered by key/value pairs.
func (q *ThemeQueries) CountLocale(typeRef, locale string, kv ...string) (int64, error) {
	if q == nil || q.backend == nil {
		return 0, nil
	}
	ns, key, ok := parseTypeRef(typeRef)
	if !ok {
		return 0, nil
	}
	filters, err := parseFilterPairs(kv)
	if err != nil {
		return 0, err
	}
	if err := q.takeSlot(); err != nil {
		return 0, err
	}
	if locale == "" {
		locale = q.defaultLocale
	}
	ctx, cancel := q.callContext()
	defer cancel()
	n, err := q.backend.Count(ctx, ns, key, locale, filters)
	if errors.Is(err, ErrThemeQueryNotFound) {
		return 0, nil
	}
	return n, err
}

// ByPath resolves one published item on the current site and host by canonical
// path. Missing, private, or password-protected items return nil, nil.
func (q *ThemeQueries) ByPath(path string) (*ArchiveItem, error) {
	if q == nil || q.backend == nil || path == "" {
		return nil, nil
	}
	if err := q.takeSlot(); err != nil {
		return nil, err
	}
	ctx, cancel := q.callContext()
	defer cancel()
	item, err := q.backend.ByPath(ctx, path)
	if errors.Is(err, ErrThemeQueryNotFound) {
		return nil, nil
	}
	return item, err
}

// ByID resolves one published item on the current site and host by content UUID.
// Invalid UUIDs or non-public items return nil, nil.
func (q *ThemeQueries) ByID(rawID string) (*ArchiveItem, error) {
	if q == nil || q.backend == nil || rawID == "" {
		return nil, nil
	}
	id, err := uuid.Parse(rawID)
	if err != nil || id == uuid.Nil {
		return nil, nil
	}
	if err := q.takeSlot(); err != nil {
		return nil, err
	}
	ctx, cancel := q.callContext()
	defer cancel()
	item, err := q.backend.ByID(ctx, id)
	if errors.Is(err, ErrThemeQueryNotFound) {
		return nil, nil
	}
	return item, err
}
