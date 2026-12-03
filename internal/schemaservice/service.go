// Package schemaservice shares native editorial schema discovery with exact machine authority.
package schemaservice

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"pressprout/internal/storage"
)

const ResponseLimit = 8 << 20

type Page struct {
	Items []storage.TypeSummary `json:"items"`
	Next  uuid.UUID             `json:"next,omitzero"`
}
type Schema struct {
	storage.TypeSchemaStatus
	FieldAccess *storage.EditorialFieldAccess `json:"field_access,omitempty"`
}
type ModulePage struct {
	Items []storage.EditorialModuleField `json:"items"`
}
type Result[T any] struct {
	Data  T
	Proof storage.SchemaReadAccess
}

type PageError struct{ Category, Detail string }

func (e *PageError) Error() string { return e.Detail }
func ParsePage(raw string) (uuid.UUID, int, error) {
	values, _ := url.ParseQuery(raw) // Match native URL.Query: invalid pairs are ignored.
	var after uuid.UUID
	if value := values.Get("after"); value != "" {
		var err error
		after, err = uuid.Parse(value)
		if err != nil || after == uuid.Nil {
			return uuid.Nil, 0, &PageError{"cursor", "Invalid page cursor."}
		}
	}
	limit := 50
	if value := values.Get("limit"); value != "" {
		var err error
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 {
			return uuid.Nil, 0, &PageError{"limit", "Invalid page size."}
		}
		limit = min(limit, 100)
	}
	return after, limit, nil
}
func List(ctx context.Context, store *storage.Store, a storage.OperationAuthority, after uuid.UUID, limit int) (Result[Page], error) {
	if limit < 1 || limit > 100 {
		return Result[Page]{}, storage.ErrInvalid
	}
	proof, err := store.PrepareSchemaRead(ctx, a, "listTypes", uuid.Nil)
	if err != nil {
		return Result[Page]{}, err
	}
	items := []storage.TypeSummary{}
	if !proof.Empty {
		items, err = store.EditorialTypes(ctx, proof.Scope, after, limit+1)
	}
	if err != nil {
		if fence := store.FenceSchemaRead(ctx, proof); fence != nil {
			return Result[Page]{}, fence
		}
		return Result[Page]{}, err
	}
	page := Page{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.Next = items[limit-1].TypeID
	}
	return Result[Page]{page, proof}, nil
}
func Read(ctx context.Context, store *storage.Store, a storage.OperationAuthority, id uuid.UUID) (Result[Schema], error) {
	proof, err := store.PrepareSchemaRead(ctx, a, "typeSchema", id)
	if err != nil {
		return Result[Schema]{}, err
	}
	state, err := store.TypeSchemaStatus(ctx, a.SiteID, id)
	if err != nil {
		if fence := store.FenceSchemaRead(ctx, proof); fence != nil {
			return Result[Schema]{}, fence
		}
		return Result[Schema]{}, err
	}
	result := Schema{TypeSchemaStatus: state}
	if !proof.Operator {
		result.Definition.Fields, result.FieldAccess = storage.ProjectEditorialSchema(result.Definition.Fields, proof.Scope.FieldRole)
		if result.Update != nil && (result.FieldAccess != nil || len(storage.HiddenEditorialFields(result.Update.Definition.Fields, proof.Scope.FieldRole)) != 0) {
			result.Update = nil
		}
	}
	return Result[Schema]{result, proof}, nil
}
func Modules(ctx context.Context, store *storage.Store, a storage.OperationAuthority, id uuid.UUID) (Result[ModulePage], error) {
	proof, err := store.PrepareSchemaRead(ctx, a, "listEditorialModuleFields", id)
	if err != nil {
		return Result[ModulePage]{}, err
	}
	fields, err := store.EditorialModuleFields(ctx, a.SiteID, id)
	if err != nil {
		if fence := store.FenceSchemaRead(ctx, proof); fence != nil {
			return Result[ModulePage]{}, fence
		}
		return Result[ModulePage]{}, err
	}
	return Result[ModulePage]{ModulePage{Items: fields}, proof}, nil
}
func EncodeAndFence[T any](ctx context.Context, store *storage.Store, result Result[T]) ([]byte, error) {
	body, encodeErr := json.Marshal(result.Data)
	if err := store.FenceSchemaRead(ctx, result.Proof); err != nil {
		return nil, err
	}
	if encodeErr != nil {
		return nil, encodeErr
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
