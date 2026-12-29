package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	jsonv2 "encoding/json/v2"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicTermsReader interface {
	ListPublicTerms(context.Context, storage.PublicContentQuery, string, uuid.UUID) ([]storage.PublicTerm, error)
}
type publicTermItem struct {
	ID             uuid.UUID `json:"id"`
	Kind           string    `json:"kind"`
	Locale         string    `json:"locale"`
	Label          string    `json:"label"`
	Slug           string    `json:"slug"`
	CanonicalURL   string    `json:"canonical_url"`
	PublishedCount int64     `json:"published_count"`
}

func (a *ContentAPI) servePublicTerms(ctx context.Context, w http.ResponseWriter, r *http.Request, values url.Values, epoch uuid.UUID) {
	reader, ok := a.reader.(publicTermsReader)
	if !ok {
		a.problem(w, r, http.StatusNotFound)
		return
	}
	locale, kind := values.Get("locale"), values.Get("kind")
	normalized, err := storage.CanonicalLocale(locale)
	if err != nil || normalized != locale || (kind != "category" && kind != "tag") {
		a.problem(w, r, http.StatusBadRequest)
		return
	}
	limit := 20
	if raw := values.Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || strconv.Itoa(limit) != raw || limit < 1 || limit > a.maxPageSize() {
			a.problem(w, r, http.StatusBadRequest)
			return
		}
	}
	query := storage.PublicContentQuery{SiteID: a.site, HostID: a.host, Locale: locale, Limit: limit + 1}
	scope := query
	scope.Namespace = kind
	cursorKind := "terms/" + epoch.String()
	var after uuid.UUID
	if raw := values.Get("after"); raw != "" {
		c, e := a.readCursor(raw, cursorKind, scope)
		if e != nil || !c.PublishedAt.IsZero() {
			a.problem(w, r, http.StatusBadRequest)
			return
		}
		after = c.ID
	}
	rows, err := reader.ListPublicTerms(ctx, query, kind, after)
	if err != nil {
		// Unconfigured-locale and other data-dependent errors are checked
		// again against live host state before they are released.
		_, second := reader.ListPublicTerms(ctx, query, kind, after)
		current, e := a.reader.RuntimeEpoch(ctx)
		if e != nil || current != epoch || !(errors.Is(err, storage.ErrNotFound) && errors.Is(second, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) && errors.Is(second, storage.ErrInvalid)) {
			a.problem(w, r, http.StatusServiceUnavailable)
			return
		}
		a.failure(w, r, err)
		return
	}
	if len(rows) > query.Limit {
		a.problem(w, r, http.StatusServiceUnavailable)
		return
	}
	type response struct {
		Items []publicTermItem `json:"items"`
		Next  string           `json:"next_cursor,omitempty"`
	}
	result := response{Items: make([]publicTermItem, 0, min(limit, len(rows)))}
	page := rows
	if len(page) > limit {
		page = page[:limit]
		result.Next = a.cursor(cursorKind, scope, page[len(page)-1].ID, time.Time{})
	}
	policy, bases := a.addressPolicy(ctx)
	for _, term := range page {
		canonical := cleanTermURL(a.origin, policy, bases, locale, kind, term.Slug)
		if canonical == "" {
			path := content.TaxonomyArchivePath(locale, kind, term.Slug)
			canonical = a.origin.ResolveReference(&url.URL{Path: path}).String()
		}
		result.Items = append(result.Items, publicTermItem{ID: term.ID, Kind: kind, Locale: locale, Label: term.Label, Slug: term.Slug, CanonicalURL: canonical, PublishedCount: term.PublishedCount})
	}
	var out contentAPIBuffer
	encodeErr := jsonv2.MarshalWrite(&out, result, jsonv2.Deterministic(true))
	latest, e := reader.ListPublicTerms(ctx, query, kind, after)
	current, epochErr := a.reader.RuntimeEpoch(ctx)
	if e != nil || epochErr != nil || current != epoch || !slices.Equal(rows, latest) || encodeErr != nil {
		a.problem(w, r, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Language", locale)
	w.Header().Set("Content-Length", strconv.Itoa(out.Len()))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(out.Bytes())
	}
}
