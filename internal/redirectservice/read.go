// Package redirectservice shares native host redirect discovery with delegated clients.
package redirectservice

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A full 100-row native page includes up to 512-byte source/target paths
// and 1024-byte titles. Six-byte JSON escapes plus metadata fit within 2 MiB.
const ResponseLimit = 2 << 20

type Query struct {
	After, Search string
	Limit         int
}
type QueryError struct{ Category, Detail string }

func (e *QueryError) Error() string { return e.Detail }

type Service struct {
	Store  *storage.Store
	HostID uuid.UUID
}
type Result struct {
	Data    any
	Release storage.OperationRelease
}
type PrefixPage struct {
	Items []storage.PatternRedirect `json:"items"`
	Next  string                    `json:"next,omitempty"`
}

// ParseQuery validates redirect listing query parameters for a host root.
func ParseQuery(operation, raw string) (Query, error) {
	return ParseQueryForHost(operation, raw, true)
}

// ParseQueryForHost validates redirect listing query parameters for a host
// root (hostRoot=true) or a path-prefixed sub-garden (hostRoot=false).
func ParseQueryForHost(operation, raw string, hostRoot bool) (Query, error) {
	invalid := func(category, detail string) (Query, error) { return Query{}, &QueryError{category, detail} }
	if operation != "listSiteRedirects" && operation != "listPrefixRedirects" {
		return Query{}, storage.ErrInvalid
	}
	if len(raw) > 16<<10 {
		return invalid("query", "Invalid redirect query.")
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return invalid("query", "Invalid redirect query.")
	}
	for key, entries := range values {
		if (key != "after" && key != "limit" && (key != "q" || operation != "listSiteRedirects")) || len(entries) != 1 || entries[0] == "" && key != "q" {
			return invalid("query", "Invalid redirect query.")
		}
	}
	q := Query{Limit: 50, After: values.Get("after"), Search: values.Get("q")}
	if values.Has("limit") {
		q.Limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || q.Limit < 1 || q.Limit > 100 {
			return invalid("limit", "Invalid page size.")
		}
	}
	if values.Has("after") {
		if operation == "listSiteRedirects" {
			normalized, e := storage.NormalizeArticleRedirectPathForHost(q.After, hostRoot)
			if e != nil || normalized != q.After {
				return invalid("cursor", "Invalid redirect page cursor.")
			}
		} else {
			q.After, err = storage.NormalizePatternRedirectSourceForHost(q.After, hostRoot)
			if err != nil {
				return invalid("cursor", "Invalid prefix redirect cursor.")
			}
		}
	}
	if len(q.Search) > storage.MaxSiteRedirectSearchBytes || !utf8.ValidString(q.Search) || strings.ContainsRune(q.Search, 0) {
		return invalid("query", "Search for at most 256 bytes of a path.")
	}
	return q, nil
}
func (s Service) Read(ctx context.Context, a storage.OperationAuthority, operation, raw string) (Result, error) {
	proof, err := s.Store.PrepareSiteOperation(ctx, a, operation)
	if err != nil {
		return Result{}, err
	}
	fail := func(err error) (Result, error) {
		if fence := s.Store.FenceOperationRelease(ctx, proof); fence != nil {
			return Result{}, fence
		}
		return Result{}, err
	}
	if s.HostID == uuid.Nil {
		return fail(storage.ErrInvalid)
	}
	hostRoot, err := s.Store.HostIsRoot(ctx, a.SiteID, s.HostID)
	if err != nil {
		return fail(err)
	}
	q, err := ParseQueryForHost(operation, raw, hostRoot)
	if err != nil {
		return fail(err)
	}
	if !proof.Access().Place(storage.CapSEO, storage.PlaceIn(s.HostID)) {
		return fail(storage.ErrForbidden)
	}
	result := Result{Release: proof}
	if operation == "listSiteRedirects" {
		result.Data, err = s.Store.SiteRedirects(ctx, a.SiteID, s.HostID, q.After, q.Search, q.Limit)
	} else {
		var items []storage.PatternRedirect
		items, err = s.Store.ListPatternRedirects(ctx, a.SiteID, s.HostID, q.After, q.Limit+1)
		if items == nil {
			items = []storage.PatternRedirect{}
		}
		page := PrefixPage{Items: items}
		if len(items) > q.Limit {
			page.Items = items[:q.Limit]
			page.Next = page.Items[q.Limit-1].Source
		}
		result.Data = page
	}
	if err != nil {
		return fail(err)
	}
	return result, nil
}
func (s Service) EncodeAndFence(ctx context.Context, result Result) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if fence := s.Store.FenceOperationRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
