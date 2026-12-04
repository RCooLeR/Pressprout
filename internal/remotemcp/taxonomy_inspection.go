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
	"pressprout/internal/contentservice"
	"pressprout/internal/storage"
)

func taxonomyInspectionFields(operation string) (map[string]any, []string) {
	fields := map[string]any{"term_id": map[string]any{"type": "string", "format": "uuid"}}
	required := []string{"term_id"}
	if operation != "listTaxonomyTranslations" {
		fields["locale"] = map[string]any{"type": "string", "maxLength": 35}
		required = append(required, "locale")
	}
	if operation != "taxonomyTermUsage" {
		fields["after"] = map[string]any{"type": "string", "minLength": 1}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 100}
	}
	return fields, required
}
func parseTaxonomyInspection(raw []byte, operation string) (uuid.UUID, string, error) {
	invalid := func() (uuid.UUID, string, error) { return uuid.Nil, "", storage.ErrInvalid }
	if operation != "taxonomyTermUsage" && operation != "listTaxonomyTranslations" && operation != "listTaxonomyAliases" {
		return invalid()
	}
	var members map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 8<<10 || jsonv2.Unmarshal(raw, &members) != nil || members == nil {
		return invalid()
	}
	fields, required := taxonomyInspectionFields(operation)
	for _, name := range required {
		if _, ok := members[name]; !ok {
			return invalid()
		}
	}
	var id uuid.UUID
	values := url.Values{}
	for name, raw := range members {
		if _, ok := fields[name]; !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return invalid()
		}
		if name == "limit" {
			var limit int
			if json.Unmarshal(raw, &limit) != nil {
				return invalid()
			}
			values.Set(name, strconv.Itoa(limit))
			continue
		}
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return invalid()
		}
		if name == "term_id" {
			var err error
			id, err = uuid.Parse(value)
			if err != nil || id == uuid.Nil || id.String() != value {
				return invalid()
			}
		} else {
			values.Set(name, value)
		}
	}
	query := values.Encode()
	if _, err := contentservice.ParseTaxonomyInspectionQuery(operation, query); err != nil {
		return invalid()
	}
	return id, query, nil
}
func (s *Server) taxonomyInspectionTool(ctx context.Context, remote storage.RemoteMCPAuthority, operation string, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, operation)
	if err != nil {
		return toolFailure("Taxonomy inspection is unavailable."), nil
	}
	id, query, err := parseTaxonomyInspection(request.Params.Arguments, operation)
	if err != nil {
		return toolFailure("Invalid taxonomy inspection arguments."), nil
	}
	service := contentservice.Service{Store: s.Store}
	result, err := service.TaxonomyInspection(ctx, authority, operation, id, query)
	if err != nil {
		return toolFailure("Taxonomy inspection is unavailable."), nil
	}
	body, err := service.EncodeTaxonomyInspection(ctx, result)
	if err != nil {
		return toolFailure("Taxonomy inspection is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
