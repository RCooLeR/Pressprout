package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/roleservice"
	"pressprout/internal/storage"
)

func accountAuditFields(op string) (map[string]any, []string) {
	fields := map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "before": map[string]any{"type": "string"}}
	if op == "listManagedUserGrantHistory" {
		fields["user_id"] = map[string]any{"type": "string", "format": "uuid"}
		return fields, []string{"user_id"}
	}
	fields["user_id"] = map[string]any{"type": "string", "format": "uuid"}
	fields["role_id"] = map[string]any{"type": "string", "maxLength": 47}
	fields["kind"] = map[string]any{"type": "string", "enum": []string{"role", "account"}}
	return fields, nil
}
func parseAccountAudit(op string, raw []byte) (uuid.UUID, string, error) {
	invalid := func() (uuid.UUID, string, error) { return uuid.Nil, "", storage.ErrInvalid }
	if op != "listAccountActivity" && op != "listManagedUserGrantHistory" {
		return invalid()
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > 8192 {
		return invalid()
	}
	var members map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &members) != nil || members == nil {
		return invalid()
	}
	allowed, required := accountAuditFields(op)
	for _, name := range required {
		if _, ok := members[name]; !ok {
			return invalid()
		}
	}
	var id uuid.UUID
	values := url.Values{}
	for name, value := range members {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return invalid()
		}
		if name == "limit" {
			var n int
			if json.Unmarshal(value, &n) != nil {
				return invalid()
			}
			values.Set(name, strconv.Itoa(n))
			continue
		}
		var text string
		if json.Unmarshal(value, &text) != nil {
			return invalid()
		}
		if name == "user_id" {
			parsed, e := uuid.Parse(text)
			if e != nil || parsed == uuid.Nil || parsed.String() != text {
				return invalid()
			}
			if op == "listManagedUserGrantHistory" {
				id = parsed
			} else {
				values.Set("user", text)
			}
		} else if name == "role_id" {
			values.Set("role", text)
		} else {
			if name == "before" && op == "listAccountActivity" {
				parsed, e := uuid.Parse(text)
				if e != nil || parsed == uuid.Nil || parsed.String() != text {
					return invalid()
				}
			}
			values.Set(name, text)
		}
	}
	query := values.Encode()
	if _, err := roleservice.ParseAuditQuery(op, query); err != nil {
		return invalid()
	}
	return id, query, nil
}
func (s *Server) accountAuditTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("Account audit is unavailable."), nil
	}
	id, query, err := parseAccountAudit(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid account audit arguments."), nil
	}
	result, err := roleservice.ReadAudit(ctx, s.Store, authority, op, query, id)
	if err != nil {
		return toolFailure("Account audit is unavailable."), nil
	}
	body, err := roleservice.EncodeAuditAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("Account audit is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
