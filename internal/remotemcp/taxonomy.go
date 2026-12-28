package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func taxonomyInputFields() (map[string]any, []string) {
	return map[string]any{
		"locale":    map[string]any{"type": "string", "maxLength": 35},
		"kind":      map[string]any{"type": "string", "enum": []string{"category", "tag"}},
		"garden_id": map[string]any{"type": "string", "format": "uuid", "description": "Target garden UUID (use list_gardens). Optional when your account covers all gardens or a single garden for this locale."},
		"after":     map[string]any{"type": "string", "format": "uuid"},
		"limit":     map[string]any{"type": "integer", "minimum": 1},
		"counts":    map[string]any{"type": "boolean", "description": "Published site-wide counts require an unrestricted site operator."},
	}, []string{"locale"}
}
func parseTaxonomyInput(raw []byte) (string, error) {
	if len(raw) > 64<<10 {
		return "", storage.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if len(raw) == 0 || jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return "", storage.ErrInvalid
	}
	allowed, _ := taxonomyInputFields()
	values := url.Values{}
	for name, value := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return "", storage.ErrInvalid
		}
		switch name {
		case "counts":
			var v bool
			if json.Unmarshal(value, &v) != nil {
				return "", storage.ErrInvalid
			}
			if v {
				values.Set(name, "1")
			}
		case "limit":
			var n int
			if json.Unmarshal(value, &n) != nil {
				return "", storage.ErrInvalid
			}
			values.Set(name, strconv.Itoa(n))
		default:
			var v string
			if json.Unmarshal(value, &v) != nil {
				return "", storage.ErrInvalid
			}
			values.Set(name, v)
		}
	}
	encoded := values.Encode()
	if _, err := contentservice.ParseTaxonomyQuery(encoded); err != nil {
		return "", err
	}
	return encoded, nil
}
func (s *Server) taxonomyTool(ctx context.Context, remote caller, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, "listTaxonomyTerms")
	if err != nil {
		return toolFailure("Taxonomy terms are unavailable."), nil
	}
	raw, err := parseTaxonomyInput(req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid taxonomy arguments."), nil
	}
	parsed, err := contentservice.ParseTaxonomyQuery(raw)
	if err != nil {
		return toolFailure("Invalid taxonomy arguments."), nil
	}
	service := contentservice.Service{Store: s.Store, HostID: s.HostID}
	if parsed.GardenID == uuid.Nil {
		if live, gErr := s.readCallerGrant(ctx, remote); gErr == nil {
			resolved, msg := s.resolveTaxonomyGarden(ctx, live.Access, parsed.Locale)
			if msg != "" {
				return toolFailure(msg), nil
			}
			service.GardenID = resolved
		}
	}
	result, err := service.Taxonomy(ctx, authority, raw)
	if missing, ok := errors.AsType[*storage.CapabilityError](err); ok {
		return toolFailure(missing.Error() + "."), nil
	}
	if err != nil {
		return toolFailure("Taxonomy terms are unavailable for this garden and locale. Check list_gardens and pass garden_id."), nil
	}
	body, err := service.EncodeTaxonomy(ctx, result)
	if err != nil {
		return toolFailure("Taxonomy terms are unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
