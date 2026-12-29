package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (s *Server) taxonomyDeleteTool(ctx context.Context, remote caller, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, "deleteTaxonomyTerm")
	if err != nil {
		return toolFailure("Taxonomy deletion is unavailable."), nil
	}
	raw := req.Params.Arguments
	fields, required := taxonomyWriteFields("deleteTaxonomyTerm")
	var members map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &members) != nil || members == nil {
		return toolFailure("Invalid taxonomy deletion arguments."), nil
	}
	for name, value := range members {
		if _, ok := fields[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return toolFailure("Invalid taxonomy deletion arguments."), nil
		}
	}
	for _, name := range required {
		if _, ok := members[name]; !ok {
			return toolFailure("Invalid taxonomy deletion arguments."), nil
		}
	}
	var in struct {
		ID       uuid.UUID                     `json:"term_id"`
		Locale   string                        `json:"locale"`
		Expected *storage.TaxonomyTermSnapshot `json:"expected_state"`
	}
	if jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in.ID == uuid.Nil || in.Expected == nil {
		return toolFailure("Invalid taxonomy deletion arguments."), nil
	}
	service := contentservice.Service{Store: s.Store}
	result, opErr := service.DeleteTaxonomy(ctx, authority, in.ID, in.Locale, *in.Expected)
	body, err := service.EncodeTaxonomyDelete(ctx, result)
	if err != nil {
		return taxonomyDeleteFenceFailure(result.Release.Committed() || result.Unknown), nil
	}
	if opErr != nil && !result.Release.Committed() && !result.Unknown {
		if problem := knownReason(opErr); problem != nil {
			return problem.result(), nil
		}
		return toolFailure("Taxonomy deletion is unavailable."), nil
	}
	return &mcp.CallToolResult{IsError: !result.Complete, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}

func taxonomyDeleteFenceFailure(committed bool) *mcp.CallToolResult {
	if committed {
		return toolFailure(`{"outcome":"unknown","retry":"inspect_term_and_affected_articles"}`)
	}
	return toolFailure("Taxonomy deletion is unavailable.")
}
