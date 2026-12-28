package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func taxonomyWriteFields(op string) (map[string]any, []string) {
	if op == "deleteTaxonomyTerm" {
		fields, _ := taxonomyWriteFields("updateTaxonomyTerm")
		return map[string]any{"term_id": fields["term_id"], "locale": fields["locale"], "expected_state": fields["expected_state"]}, []string{"term_id", "locale", "expected_state"}
	}
	fields := map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"category", "tag"}}, "locale": map[string]any{"type": "string"}, "label": map[string]any{"type": "string"}, "slug": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "parent_id": map[string]any{"type": "string"}}
	required := []string{"kind", "locale", "label", "slug"}
	if op == "createTaxonomyTerm" {
		fields["garden_id"] = map[string]any{"type": "string", "format": "uuid", "description": "Garden of the new term (list_gardens). Omit for the main garden."}
	}
	if op == "updateTaxonomyTerm" {
		fields["term_id"] = map[string]any{"type": "string", "format": "uuid"}
		fields["expected_state"] = map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"label": map[string]any{"type": "string"}, "slug": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "parent_id": map[string]any{"type": "string", "format": "uuid"}}, "required": []string{"label", "slug", "description", "parent_id"}}
		required = append(required, "term_id", "expected_state")
	}
	return fields, required
}
func parseTaxonomyWrite(raw []byte, op string) (contentservice.TaxonomyWriteInput, error) {
	var fields map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return contentservice.TaxonomyWriteInput{}, storage.ErrInvalid
	}
	allowed, required := taxonomyWriteFields(op)
	for name, value := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return contentservice.TaxonomyWriteInput{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return contentservice.TaxonomyWriteInput{}, storage.ErrInvalid
		}
	}
	var in *contentservice.TaxonomyWriteInput
	if len(raw) == 0 || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil || in.Expected != nil {
		return contentservice.TaxonomyWriteInput{}, storage.ErrInvalid
	}
	if op == "createTaxonomyTerm" && (in.ID != uuid.Nil || in.ExpectedState != nil) || op == "updateTaxonomyTerm" && (in.ID == uuid.Nil || in.ExpectedState == nil) {
		return contentservice.TaxonomyWriteInput{}, storage.ErrInvalid
	}
	return *in, nil
}
func (s *Server) taxonomyWriteTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if op == "deleteTaxonomyTerm" {
		return s.taxonomyDeleteTool(ctx, remote, req)
	}
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("Taxonomy operation is unavailable."), nil
	}
	in, err := parseTaxonomyWrite(req.Params.Arguments, op)
	if err != nil {
		return toolFailure("Invalid taxonomy arguments."), nil
	}
	service := contentservice.Service{Store: s.Store}
	result, err := service.WriteTaxonomy(ctx, authority, in, op == "updateTaxonomyTerm")
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return toolFailure("The term may have changed. Check current terms before retrying."), nil
		}
		if problem := knownReason(err); problem != nil {
			return problem.result(), nil
		}
		return toolFailure("Taxonomy operation is unavailable or invalid."), nil
	}
	body, err := service.EncodeTaxonomyWrite(ctx, result)
	if err != nil {
		return toolFailure("The term may have changed. Check current terms before retrying."), nil
	}
	if result.Current != nil {
		return toolFailure("The term changed. Reload the current state before saving."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
