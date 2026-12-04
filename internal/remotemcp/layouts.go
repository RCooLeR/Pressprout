package remotemcp

import (
	"context"
	jsonv2 "encoding/json/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/layoutservice"
	"pressprout/internal/storage"
)

func (s *Server) layoutsTool(ctx context.Context, remote storage.RemoteMCPAuthority, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, "listLayouts")
	if err != nil {
		return toolFailure("Layout discovery is unavailable."), nil
	}
	raw := req.Params.Arguments
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var fields map[string]any
	if len(raw) > 1024 || jsonv2.Unmarshal(raw, &fields) != nil || fields == nil || len(fields) != 0 {
		return toolFailure("Layout discovery accepts no arguments."), nil
	}
	result, err := layoutservice.Read(ctx, s.Store, authority, s.CurrentTheme)
	if err != nil {
		return toolFailure("Layout discovery is unavailable."), nil
	}
	body, err := layoutservice.EncodeAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("Layout discovery is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
