package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/roleservice"
	"pressprout/internal/storage"
)

type roleWriteInput struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
	IfMatch      string   `json:"if_match"`
}

func roleWriteFields(operation string) (map[string]any, []string) {
	fields := map[string]any{"id": map[string]any{"type": "string", "maxLength": 47}}
	required := []string{"id"}
	if operation != "deleteManagedUserRole" {
		fields["label"] = map[string]any{"type": "string", "maxLength": 128}
		fields["capabilities"] = map[string]any{"type": "array", "maxItems": len(storage.CapabilityNames()), "uniqueItems": true, "items": map[string]any{"type": "string", "enum": storage.CapabilityNames()}}
		required = append(required, "label", "capabilities")
	}
	if operation != "createManagedUserRole" {
		fields["if_match"] = map[string]any{"type": "string"}
		required = append(required, "if_match")
	}
	return fields, required
}
func parseRoleWrite(raw []byte, operation string) (roleWriteInput, int64, error) {
	invalid := func() (roleWriteInput, int64, error) { return roleWriteInput{}, 0, storage.ErrInvalid }
	if operation != "createManagedUserRole" && operation != "updateManagedUserRole" && operation != "deleteManagedUserRole" {
		return invalid()
	}
	var input *roleWriteInput
	var supplied map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 8192 || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || jsonv2.Unmarshal(raw, &supplied) != nil {
		return invalid()
	}
	fields, required := roleWriteFields(operation)
	for k, v := range supplied {
		if _, ok := fields[k]; !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return invalid()
		}
	}
	for _, k := range required {
		if _, ok := supplied[k]; !ok {
			return invalid()
		}
	}
	if !storage.IsCustomRole(input.ID) {
		return invalid()
	}
	var expected int64
	if operation != "createManagedUserRole" {
		if len(input.IfMatch) < 3 {
			return invalid()
		}
		n, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
		if err != nil || n < 1 || strongDraftTag(n) != input.IfMatch {
			return invalid()
		}
		expected = n
	}
	return *input, expected, nil
}
func roleWriteUnknown() *mcp.CallToolResult {
	return toolFailure(`{"outcome":"unknown","message":"The role change may have completed. Read the current role before retrying."}`)
}
func (s *Server) roleWriteTool(ctx context.Context, remote storage.RemoteMCPAuthority, operation string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, operation)
	if err != nil {
		return toolFailure("Role changes are unavailable."), nil
	}
	input, expected, err := parseRoleWrite(req.Params.Arguments, operation)
	if err != nil {
		return toolFailure("Invalid role arguments."), nil
	}
	result, err := roleservice.Write(ctx, s.Store, authority, operation, input.ID, roleservice.WriteInput{Label: input.Label, Capabilities: input.Capabilities}, expected)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return roleWriteUnknown(), nil
		}
		return toolFailure("The role could not be changed."), nil
	}
	body, err := roleservice.EncodeRoleWriteAndFence(ctx, s.Store, result, operation, true)
	if err != nil {
		if result.Release.Committed() {
			return roleWriteUnknown(), nil
		}
		return toolFailure("Role changes are unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
