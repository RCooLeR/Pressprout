package roleservice

import (
	"context"
	"encoding/json"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strconv"
)

type WriteInput struct {
	ID           string   `json:"id,omitempty"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
}

type WriteResult struct {
	Role      storage.RoleDefinition
	SignedOut int64
	Release   storage.OperationRelease
}

func Write(ctx context.Context, store *storage.Store, authority storage.OperationAuthority, operation, id string, input WriteInput, expected int64) (WriteResult, error) {
	if err := store.CheckSiteOperation(ctx, authority, operation); err != nil {
		return WriteResult{}, err
	}
	if operation != "deleteManagedUserRole" && input.Capabilities == nil {
		return WriteResult{}, storage.ErrInvalid
	}
	result, err := store.WriteOperationRole(ctx, authority, operation, id, input.Label, input.Capabilities, expected)
	if err != nil {
		return WriteResult{}, err
	}
	return WriteResult{Role: result.Role, SignedOut: result.SignedOut, Release: result.Release}, nil
}

func EncodeRoleWriteAndFence(ctx context.Context, store *storage.Store, result WriteResult, operation string, envelope bool) ([]byte, error) {
	var data any = result.Role
	if operation == "updateManagedUserRole" {
		data = struct {
			storage.RoleDefinition
			SignedOut int64 `json:"signed_out"`
		}{result.Role, result.SignedOut}
	}
	if operation == "deleteManagedUserRole" {
		data = map[string]bool{"deleted": true}
	}
	if envelope {
		if operation == "deleteManagedUserRole" {
			data = map[string]any{"data": data}
		} else {
			data = map[string]any{"data": data, "etag": "\"" + strconv.FormatInt(result.Role.Version, 10) + "\""}
		}
	}
	body, err := json.Marshal(data)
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
