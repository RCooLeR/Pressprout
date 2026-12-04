// Package roleservice shares operator-only role discovery across transports.
package roleservice

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"net/url"
	"pressprout/internal/access"
	"pressprout/internal/storage"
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
func capabilityMatrix() Matrix {
	caps := []access.Capability{access.ReadDraft, access.Preview, access.Edit, access.Publish, access.ModerateDiscussion, access.ReviewForms, access.DesignThemes, access.ManageThemes, access.Operate}
	out := Matrix{Capabilities: make([]string, 0, len(caps)), Roles: []BuiltInRole{{ID: "admin", Label: "Administrator", Scope: "site-wide"}, {ID: "editor", Label: "Editor", Scope: "any"}, {ID: "publisher", Label: "Publisher", Scope: "any"}, {ID: "translator", Label: "Translator", Scope: "locale"}}}
	for _, c := range caps {
		out.Capabilities = append(out.Capabilities, string(c))
	}
	for i := range out.Roles {
		out.Roles[i].Capabilities = []string{}
		grant := storage.UserGrant{Role: out.Roles[i].ID}
		for _, c := range caps {
			if grant.Allows(string(c), "", uuid.Nil) {
				out.Roles[i].Capabilities = append(out.Roles[i].Capabilities, string(c))
			}
		}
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
