// Package roleservice shares operator-only role discovery across transports.
package roleservice

import (
	"context"
	"encoding/json"
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strconv"
)

const ResponseLimit = 1 << 20

type BuiltInRole struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
	Scope        string   `json:"scope"`
}
type Matrix struct {
	Capabilities []string      `json:"capabilities"`
	Roles        []BuiltInRole `json:"roles"`
}
type Page struct {
	Items []storage.RoleDefinition `json:"items"`
	Next  string                   `json:"next,omitempty"`
}
type Result struct {
	Data    any
	Release storage.OperationRelease
}
type QueryError struct{ Category, Detail string }

func (e *QueryError) Error() string { return e.Detail }
func ParseQuery(raw string, roles bool) (string, int, error) {
	if len(raw) > 8192 {
		return "", 0, &QueryError{"query", "Invalid user management query parameters."}
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return "", 0, &QueryError{"query", "Invalid user management query encoding."}
	}
	for key, entries := range values {
		if len(entries) != 1 || entries[0] == "" || (key != "limit" && !(roles && key == "after")) {
			return "", 0, &QueryError{"query", "Invalid user management query parameters."}
		}
	}
	limit := 50
	if values.Has("limit") {
		v := values.Get("limit")
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 || strconv.Itoa(n) != v {
			return "", 0, &QueryError{"limit", "Invalid user management page size."}
		}
		limit = n
	}
	after := values.Get("after")
	if after != "" && !storage.IsCustomRole(after) {
		return "", 0, &QueryError{"cursor", "Invalid custom role cursor."}
	}
	return after, limit, nil
}

// capabilityMatrix lists the area capabilities and the fixed sets of the built-in roles.
func capabilityMatrix() Matrix {
	out := Matrix{Capabilities: storage.CapabilityNames(), Roles: []BuiltInRole{
		{ID: "admin", Label: "Administrator", Scope: "site-wide"},
		{ID: "garden_admin", Label: "Garden admin", Scope: "garden"},
		{ID: "editor", Label: "Editor", Scope: "any"},
		{ID: "publisher", Label: "Publisher", Scope: "any"},
		{ID: "translator", Label: "Translator", Scope: "locale"},
		{ID: "reviewer", Label: "Reviewer", Scope: "any"},
		{ID: "author", Label: "Author", Scope: "any"},
		{ID: "viewer", Label: "Viewer", Scope: "any"},
	}}
	for i := range out.Roles {
		out.Roles[i].Capabilities = storage.BuiltInRoleCapabilities(out.Roles[i].ID)
	}
	return out
}
func Read(ctx context.Context, store *storage.Store, a storage.OperationAuthority, op, raw string) (Result, error) {
	proof, err := store.PrepareSiteOperation(ctx, a, op)
	if err != nil {
		return Result{}, err
	}
	if op != "listGrantCapabilities" && op != "listManagedUserRoles" {
		return Result{}, storage.ErrInvalid
	}
	after, limit, err := ParseQuery(raw, op == "listManagedUserRoles")
	if err != nil {
		if fence := store.FenceOperationRelease(ctx, proof); fence != nil {
			return Result{}, fence
		}
		return Result{}, err
	}
	result := Result{Release: proof}
	if op == "listGrantCapabilities" {
		result.Data = capabilityMatrix()
		return result, nil
	}
	items, err := store.SiteRoles(ctx, a.SiteID, after, limit+1)
	if err != nil {
		if fence := store.FenceOperationRelease(ctx, proof); fence != nil {
			return Result{}, fence
		}
		return Result{}, err
	}
	page := Page{Items: items}
	if page.Items == nil {
		page.Items = []storage.RoleDefinition{}
	}
	if len(items) > limit {
		page.Items = items[:limit]
		page.Next = page.Items[limit-1].ID
	}
	result.Data = page
	return result, nil
}
func EncodeAndFence(ctx context.Context, store *storage.Store, result Result) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if fence := store.FenceOperationRelease(ctx, result.Release); fence != nil {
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
