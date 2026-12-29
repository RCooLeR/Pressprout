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

	"github.com/RCooLeR/Pressprout/internal/redirectservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func redirectReadFields(operation string) (map[string]any, []string) {
	fields := map[string]any{
		"garden_id": map[string]any{"type": "string", "format": "uuid", "description": "Target garden UUID (use list_gardens). Optional when your account covers all gardens or a single garden."},
		"garden":    map[string]any{"type": "string", "description": "Optional target garden key or UUID (alternative to garden_id)."},
		"after":     map[string]any{"type": "string", "minLength": 1},
		"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
	}
	if operation == "listSiteRedirects" {
		fields["q"] = map[string]any{"type": "string", "maxLength": 256, "description": "Literal path fragment, at most 256 UTF-8 bytes."}
	}
	return fields, nil
}

type parsedRedirectRead struct {
	query    string
	gardenID uuid.UUID
	garden   string
}

func parseRedirectRead(operation string, raw []byte) (string, error) {
	parsed, err := parseRedirectReadWithGarden(operation, raw)
	if err != nil {
		return "", err
	}
	return parsed.query, nil
}

func parseRedirectReadWithGarden(operation string, raw []byte) (parsedRedirectRead, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var members map[string]json.RawMessage
	if len(raw) > 16<<10 || jsonv2.Unmarshal(raw, &members) != nil || members == nil {
		return parsedRedirectRead{}, storage.ErrInvalid
	}
	allowed, _ := redirectReadFields(operation)
	values := url.Values{}
	var out parsedRedirectRead
	for name, value := range members {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return parsedRedirectRead{}, storage.ErrInvalid
		}
		switch name {
		case "limit":
			var n int
			if json.Unmarshal(value, &n) != nil {
				return parsedRedirectRead{}, storage.ErrInvalid
			}
			values.Set(name, strconv.Itoa(n))
		case "garden_id":
			var text string
			if json.Unmarshal(value, &text) != nil {
				return parsedRedirectRead{}, storage.ErrInvalid
			}
			id, err := uuid.Parse(text)
			if err != nil || id == uuid.Nil || id.String() != text {
				return parsedRedirectRead{}, storage.ErrInvalid
			}
			out.gardenID = id
		case "garden":
			var text string
			if json.Unmarshal(value, &text) != nil || text == "" {
				return parsedRedirectRead{}, storage.ErrInvalid
			}
			out.garden = text
		default:
			var text string
			if json.Unmarshal(value, &text) != nil {
				return parsedRedirectRead{}, storage.ErrInvalid
			}
			values.Set(name, text)
		}
	}
	out.query = values.Encode()
	if _, err := redirectservice.ParseQueryForHost(operation, out.query, false); err != nil {
		return parsedRedirectRead{}, err
	}
	return out, nil
}

func (s *Server) redirectReadTool(ctx context.Context, remote caller, operation string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, operation)
	if err != nil {
		return toolFailure("Redirect discovery is unavailable."), nil
	}
	parsed, err := parseRedirectReadWithGarden(operation, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid redirect discovery arguments."), nil
	}
	live, gErr := s.readCallerGrant(ctx, remote)
	if gErr != nil {
		return toolFailure("Redirect discovery is unavailable."), nil
	}
	hostID, msg := s.resolvePlaceGarden(ctx, live.Access, storage.CapSEO, parsed.gardenID, parsed.garden, "Redirect discovery is unavailable for this garden.")
	if msg != "" {
		return toolFailure(msg), nil
	}
	service := redirectservice.Service{Store: s.Store, HostID: hostID}
	result, err := service.Read(ctx, authority, operation, parsed.query)
	if err != nil {
		return toolFailure("Redirect discovery is unavailable."), nil
	}
	body, err := service.EncodeAndFence(ctx, result)
	if err != nil {
		return toolFailure("Redirect discovery is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
