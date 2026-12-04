package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/url"
	"pressprout/internal/roleservice"
	"pressprout/internal/storage"
	"strconv"
)

func roleDiscoveryFields(op string) (map[string]any, []string) {
	fields := map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}}
	if op == "listManagedUserRoles" {
		fields["after"] = map[string]any{"type": "string", "maxLength": 47}
	}
	return fields, nil
}
func parseRoleDiscovery(op string, raw []byte) (string, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var fields map[string]json.RawMessage
	if len(raw) > 4096 || jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return "", storage.ErrInvalid
	}
	allowed, _ := roleDiscoveryFields(op)
	q := url.Values{}
	for name, value := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return "", storage.ErrInvalid
		}
		if name == "limit" {
			var n int
			if json.Unmarshal(value, &n) != nil {
				return "", storage.ErrInvalid
			}
			q.Set(name, strconv.Itoa(n))
		} else {
			var v string
			if json.Unmarshal(value, &v) != nil {
				return "", storage.ErrInvalid
			}
			q.Set(name, v)
		}
	}
	encoded := q.Encode()
	if _, _, err := roleservice.ParseQuery(encoded, op == "listManagedUserRoles"); err != nil {
		return "", err
	}
	return encoded, nil
}
func (s *Server) roleDiscoveryTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("Role discovery is unavailable."), nil
	}
	raw, err := parseRoleDiscovery(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid role discovery arguments."), nil
	}
	result, err := roleservice.Read(ctx, s.Store, authority, op, raw)
	if err != nil {
		return toolFailure("Role discovery is unavailable."), nil
	}
	body, err := roleservice.EncodeAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("Role discovery is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
