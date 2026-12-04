package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/url"
	"pressprout/internal/redirectservice"
	"pressprout/internal/storage"
	"strconv"
)

func redirectReadFields(operation string) (map[string]any, []string) {
	fields := map[string]any{"after": map[string]any{"type": "string", "minLength": 1}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}}
	if operation == "listSiteRedirects" {
		fields["q"] = map[string]any{"type": "string", "maxLength": 256, "description": "Literal path fragment, at most 256 UTF-8 bytes."}
	}
	return fields, nil
}
func parseRedirectRead(operation string, raw []byte) (string, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var members map[string]json.RawMessage
	if len(raw) > 16<<10 || jsonv2.Unmarshal(raw, &members) != nil || members == nil {
		return "", storage.ErrInvalid
	}
	allowed, _ := redirectReadFields(operation)
	values := url.Values{}
	for name, value := range members {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return "", storage.ErrInvalid
		}
		if name == "limit" {
			var n int
			if json.Unmarshal(value, &n) != nil {
				return "", storage.ErrInvalid
			}
			values.Set(name, strconv.Itoa(n))
		} else {
			var text string
			if json.Unmarshal(value, &text) != nil {
				return "", storage.ErrInvalid
			}
			values.Set(name, text)
		}
	}
	query := values.Encode()
	if _, err := redirectservice.ParseQuery(operation, query); err != nil {
		return "", err
	}
	return query, nil
}
func (s *Server) redirectReadTool(ctx context.Context, remote storage.RemoteMCPAuthority, operation string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, operation)
	if err != nil {
		return toolFailure("Redirect discovery is unavailable."), nil
	}
	raw, err := parseRedirectRead(operation, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid redirect discovery arguments."), nil
	}
	service := redirectservice.Service{Store: s.Store, HostID: s.HostID, PrefixEnabled: s.PrefixRedirects}
	result, err := service.Read(ctx, authority, operation, raw)
	if err != nil {
		return toolFailure("Redirect discovery is unavailable."), nil
	}
	body, err := service.EncodeAndFence(ctx, result)
	if err != nil {
		return toolFailure("Redirect discovery is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
