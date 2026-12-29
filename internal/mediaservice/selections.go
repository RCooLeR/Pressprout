package mediaservice

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

const SelectionReadLimit = 256 << 10

type SelectionQuery struct {
	Before               uuid.UUID
	Limit                int
	Prefix, Search, Kind string
	IDs                  []uuid.UUID
}
type SelectionPage struct {
	Items []storage.EditorialMediaVersion `json:"items"`
	Next  *uuid.UUID                      `json:"next,omitempty"`
}
type SelectionResult struct {
	Page    SelectionPage
	Release storage.MediaSelectionsRelease
}

func ParseSelectionQuery(operation, raw string, strict bool) (SelectionQuery, error) {
	var out SelectionQuery
	out.Limit = 50
	if len(raw) > 8192 {
		return out, storage.ErrInvalid
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return out, storage.ErrInvalid
	}
	if operation == "mediaSelectionSummaries" {
		if strict && len(values) != 1 {
			return out, storage.ErrInvalid
		}
		rawIDs := values["ids"]
		if len(rawIDs) != 1 || len(rawIDs[0]) == 0 || len(rawIDs[0]) > storage.MaxEditorialSummaryIDs*37-1 {
			return out, storage.ErrInvalid
		}
		tokens := strings.Split(rawIDs[0], ",")
		if len(tokens) > storage.MaxEditorialSummaryIDs {
			return out, storage.ErrInvalid
		}
		for _, token := range tokens {
			id, e := uuid.Parse(token)
			if e != nil || id == uuid.Nil || !strings.EqualFold(token, id.String()) {
				return out, storage.ErrInvalid
			}
			out.IDs = append(out.IDs, id)
		}
		return out, nil
	}
	if operation != "listMediaSelections" {
		return out, storage.ErrInvalid
	}
	if strict {
		for key := range values {
			if key != "limit" && key != "before" && key != "prefix" && key != "q" && key != "kind" {
				return out, storage.ErrInvalid
			}
		}
	}
	for _, key := range []string{"kind", "prefix", "q", "limit", "before"} {
		if len(values[key]) > 1 {
			return out, storage.ErrInvalid
		}
	}
	if values.Has("limit") {
		n, e := strconv.Atoi(values.Get("limit"))
		if e != nil || n < 1 || n > 100 {
			return out, storage.ErrInvalid
		}
		out.Limit = n
	}
	if values.Has("before") {
		id, e := uuid.Parse(values.Get("before"))
		if e != nil || id == uuid.Nil {
			return out, storage.ErrInvalid
		}
		out.Before = id
	}
	out.Prefix = values.Get("prefix")
	out.Search = values.Get("q")
	out.Kind = values.Get("kind")
	if out.Kind != "" && out.Kind != "file" && out.Kind != "image" && out.Kind != "video" || strict && values.Has("kind") && out.Kind == "" {
		return out, storage.ErrInvalid
	}
	return out, nil
}
func ReadSelections(ctx context.Context, store *storage.Store, a storage.OperationAuthority, operation, raw string, strict bool) (SelectionResult, error) {
	return ReadSelectionsInGarden(ctx, store, a, operation, uuid.Nil, raw, strict)
}

func ReadSelectionsInGarden(ctx context.Context, store *storage.Store, a storage.OperationAuthority, operation string, gardenID uuid.UUID, raw string, strict bool) (SelectionResult, error) {
	query, err := ParseSelectionQuery(operation, raw, strict)
	if err != nil {
		return SelectionResult{}, err
	}
	result, err := store.ReadOperationMediaSelectionsWithSearch(ctx, a, operation, gardenID, query.Before, query.Limit, query.Prefix, query.Search, query.Kind, query.IDs)
	if err != nil {
		return SelectionResult{}, err
	}
	page := SelectionPage{Items: result.Items}
	if result.Next != uuid.Nil {
		next := result.Next
		page.Next = &next
	}
	return SelectionResult{Page: page, Release: result.Release}, nil
}
func EncodeSelectionsAndFence(ctx context.Context, store *storage.Store, result SelectionResult) ([]byte, error) {
	body, err := json.Marshal(result.Page)
	if fence := store.FenceMediaSelections(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > SelectionReadLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
