package httpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicSearchReader interface {
	SearchPublishedPage(context.Context, storage.ArchiveQuery, string, bool) ([]storage.PublishedItem, bool, error)
	ResolvePublicSearchType(context.Context, storage.PublicContentQuery) (storage.PublicSearchType, error)
	RecheckPublicSearch(context.Context, storage.PublicContentQuery, uuid.UUID, storage.PublicSearchType, []storage.PublishedItem) ([]storage.PublicContentSummary, error)
}
type publicFilteredSearchReader interface {
	SearchPublicFilteredPage(context.Context, storage.PublicContentQuery, []storage.PublicFieldFilter, string, bool, string) ([]storage.PublishedItem, bool, storage.PublicSearchType, error)
	RecheckPublicFilteredSearch(context.Context, storage.PublicContentQuery, uuid.UUID, storage.PublicSearchType, []storage.PublishedItem, []storage.PublicFieldFilter, string, bool) ([]storage.PublicContentSummary, error)
}
type publicSearchCursor struct {
	Version     int       `json:"v"`
	Scope       string    `json:"s"`
	ID          uuid.UUID `json:"id"`
	PublishedAt time.Time `json:"at"`
	Subject     bool      `json:"subject"`
	Policy      string    `json:"policy,omitempty"`
}

// SetPublicSearchHybrid supplies the already configured native hybrid service.
func (a *ContentAPI) SetPublicSearchHybrid(service HybridSearch) { a.hybridSearch = service }

func (a *ContentAPI) servePublicSearch(ctx context.Context, w http.ResponseWriter, r *http.Request, values url.Values, epoch uuid.UUID) {
	locale, text := values.Get("locale"), values.Get("q")
	canonical, err := storage.CanonicalLocale(locale)
	if err != nil || canonical != locale || strings.TrimSpace(text) == "" || storage.ValidateSearchQuery(text) != nil {
		a.problem(w, r, 400)
		return
	}
	mode := values.Get("mode")
	if mode == "" {
		mode = "keyword"
	}
	if mode != "keyword" && mode != "hybrid" {
		a.problem(w, r, 400)
		return
	}
	limit := 20
	if v := values.Get("limit"); v != "" {
		limit, err = strconv.Atoi(v)
		if err != nil || strconv.Itoa(limit) != v || limit < 1 || limit > a.maxPageSize() {
			a.problem(w, r, 400)
			return
		}
	}
	var filters []storage.PublicFieldFilter
	for key, entries := range values {
		if name, ok := strings.CutPrefix(key, "filter."); ok {
			if name == "" {
				a.problem(w, r, 400)
				return
			}
			filters = append(filters, storage.PublicFieldFilter{Key: name, Value: entries[0]})
		}
	}
	slices.SortFunc(filters, func(a, b storage.PublicFieldFilter) int { return strings.Compare(a.Key, b.Key) })
	if len(filters) > storage.MaxPublicFieldFilters || len(filters) > 0 && !values.Has("type") {
		a.problem(w, r, 400)
		return
	}
	if mode == "hybrid" && (values.Has("type") || values.Has("after") || len(filters) > 0) {
		a.problem(w, r, 400)
		return
	}
	base := storage.PublicContentQuery{SiteID: a.site, HostID: a.host, Locale: locale, Limit: limit + 1}
	if selector := values.Get("type"); selector != "" {
		var ok bool
		base.Namespace, base.TypeKey, ok = strings.Cut(selector, "/")
		if !ok || strings.Contains(base.TypeKey, "/") {
			a.problem(w, r, 400)
			return
		}
		base.Namespace, err = url.PathUnescape(base.Namespace)
		if err != nil {
			a.problem(w, r, 400)
			return
		}
		base.TypeKey, err = url.PathUnescape(base.TypeKey)
		if err != nil || base.Namespace == "" || base.TypeKey == "" {
			a.problem(w, r, 400)
			return
		}
	}
	reader, ok := a.reader.(publicSearchReader)
	if !ok {
		a.problem(w, r, 404)
		return
	}
	var selected storage.PublicSearchType
	if base.Namespace != "" {
		selected, err = reader.ResolvePublicSearchType(ctx, base)
		if err != nil {
			a.failure(w, r, err)
			return
		}
	}
	identity, _ := json.Marshal([]string{a.site.String(), a.host.String(), locale, text, mode, base.Namespace, base.TypeKey, epoch.String()})
	if len(filters) > 0 {
		identity, _ = json.Marshal(struct {
			Scope   []string
			Filters []storage.PublicFieldFilter
		}{[]string{a.site.String(), a.host.String(), locale, text, mode, base.Namespace, base.TypeKey, epoch.String()}, filters})
	}
	sum := sha256.Sum256(identity)
	scope := fmt.Sprintf("%x", sum)
	var cursor publicSearchCursor
	if token := values.Get("after"); token != "" {
		if len(token) > 1024 {
			a.problem(w, r, 400)
			return
		}
		raw, e := base64.RawURLEncoding.Strict().DecodeString(token)
		if e != nil || jsonv2.Unmarshal(raw, &cursor, jsonv2.RejectUnknownMembers(true)) != nil || cursor.Version != 1 || cursor.Scope != scope || cursor.Policy != selected.Policy || !(storage.ArchiveCursor{ContentID: cursor.ID, PublishedAt: cursor.PublishedAt}).Valid() {
			a.problem(w, r, 400)
			return
		}
	}
	archive := storage.ArchiveQuery{SiteID: a.site, HostID: a.host, Locale: locale, Limit: limit + 1, TypeID: selected.ID}
	if cursor.ID != uuid.Nil {
		archive.After = &storage.ArchiveCursor{ContentID: cursor.ID, PublishedAt: cursor.PublishedAt}
	}
	var hits []storage.PublishedItem
	var subject, ranked bool
	if len(filters) > 0 {
		filtered, ok := a.reader.(publicFilteredSearchReader)
		if !ok {
			a.problem(w, r, 404)
			return
		}
		searchBase := base
		searchBase.After = archive.After
		var actual storage.PublicSearchType
		hits, subject, actual, err = filtered.SearchPublicFilteredPage(ctx, searchBase, filters, text, cursor.Subject, selected.Policy)
		if err == nil && actual != selected {
			err = storage.ErrInvalid
		}
	} else if mode == "hybrid" && a.hybridSearch != nil {
		archive.Limit = limit
		hits, ranked, err = a.hybridSearch.SearchHybrid(ctx, archive, text)
	} else {
		if mode == "hybrid" {
			archive.Limit = limit
		}
		hits, subject, err = reader.SearchPublishedPage(ctx, archive, text, cursor.Subject)
	}
	if err != nil {
		a.failure(w, r, err)
		return
	}
	if len(hits) > limit+1 || mode == "hybrid" && len(hits) > limit {
		a.problem(w, r, 503)
		return
	}
	more := mode == "keyword" && len(hits) > limit
	if more {
		hits = hits[:limit]
	}
	var current []storage.PublicContentSummary
	if len(filters) > 0 {
		current, err = a.reader.(publicFilteredSearchReader).RecheckPublicFilteredSearch(ctx, base, epoch, selected, hits, filters, text, subject)
	} else {
		current, err = reader.RecheckPublicSearch(ctx, base, epoch, selected, hits)
	}
	if err != nil {
		a.failure(w, r, err)
		return
	}
	result := struct {
		Items    []contentAPIItem `json:"items"`
		Mode     string           `json:"mode"`
		Fallback bool             `json:"fallback"`
		Next     string           `json:"next_cursor,omitempty"`
	}{Items: make([]contentAPIItem, 0, len(current)), Mode: "keyword", Fallback: mode == "hybrid" && !ranked}
	if ranked {
		result.Mode = "hybrid"
	}
	policy, _ := a.addressPolicy(ctx)
	for _, item := range current {
		dto := a.summary(policy, item.PublishedItem, apiType(item.Type.Namespace, item.Type.Key, item.Type.Label))
		dto.Documentation = apiDocumentation(item.Documentation)
		result.Items = append(result.Items, dto)
	}
	if more {
		last := hits[len(hits)-1]
		raw, _ := json.Marshal(publicSearchCursor{Version: 1, Scope: scope, ID: last.ContentID, PublishedAt: last.PublishedAt, Subject: subject, Policy: selected.Policy})
		result.Next = base64.RawURLEncoding.EncodeToString(raw)
	}
	var out contentAPIBuffer
	if err = jsonv2.MarshalWrite(&out, result, jsonv2.Deterministic(true)); err != nil {
		a.problem(w, r, 503)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Language", locale)
	w.Header().Set("Content-Length", strconv.Itoa(out.buffer.Len()))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(out.Bytes())
	}
}
