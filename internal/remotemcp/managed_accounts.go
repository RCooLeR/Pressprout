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

func managedAccountFields(op string) (map[string]any, []string) {
	if op == "getManagedUser" {
		return map[string]any{"user_id": map[string]any{"type": "string", "format": "uuid"}}, []string{"user_id"}
	}
	if op == "countManagedUsers" {
		return map[string]any{}, nil
	}
	return map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "after": map[string]any{"type": "string", "maxLength": 64}, "prefix": map[string]any{"type": "string", "maxLength": 64}, "role": map[string]any{"type": "string", "maxLength": 47}}, nil
}
func parseManagedAccount(op string, raw []byte) (uuid.UUID, string, error) {
	invalid := func() (uuid.UUID, string, error) { return uuid.Nil, "", storage.ErrInvalid }
	if op != "listManagedUsers" && op != "countManagedUsers" && op != "getManagedUser" {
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
	allowed, required := managedAccountFields(op)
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
			var err error
			id, err = uuid.Parse(text)
			if err != nil || id == uuid.Nil || id.String() != text {
				return invalid()
			}
		} else {
			values.Set(name, text)
		}
	}
	rawQuery := values.Encode()
	if _, err := roleservice.ParseAccountQuery(op, rawQuery, true); err != nil {
		return invalid()
	}
	return id, rawQuery, nil
}
func (s *Server) managedAccountTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("Account discovery is unavailable."), nil
	}
	id, query, err := parseManagedAccount(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid account discovery arguments."), nil
	}
	result, err := roleservice.ReadAccounts(ctx, s.Store, authority, op, query, id, true)
	if err != nil {
		return toolFailure("Account discovery is unavailable."), nil
	}
	body, err := roleservice.EncodeAccountsAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("Account discovery is unavailable."), nil
	}
	if op == "getManagedUser" {
		body, err = json.Marshal(map[string]any{"data": json.RawMessage(body), "etag": "\"" + strconv.FormatInt(result.Version, 10) + "\""})
		if err != nil {
			return toolFailure("Account discovery is unavailable."), nil
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
