package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/diagnosticsservice"
	"pressprout/internal/storage"
)

func validDiagnosticArguments(raw []byte) bool {
	if len(raw) == 0 {
		return true
	}
	var fields map[string]json.RawMessage
	return len(raw) <= 1024 && jsonv2.Unmarshal(raw, &fields) == nil && fields != nil && len(fields) == 0
}
func (s *Server) diagnosticReadTool(ctx context.Context, remote storage.RemoteMCPAuthority, operation string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, operation)
	if err != nil {
		return toolFailure("Operational report is unavailable."), nil
	}
	if !validDiagnosticArguments(req.Params.Arguments) {
		return toolFailure("This report takes no arguments."), nil
	}
	service := diagnosticsservice.Service{Store: s.Store, Crawler: s.CrawlerReadiness}
	result, err := service.Read(ctx, authority, operation)
	if err != nil {
		return toolFailure("Operational report is unavailable."), nil
	}
	body, err := service.EncodeAndFence(ctx, result)
	if err != nil {
		return toolFailure("Operational report is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
