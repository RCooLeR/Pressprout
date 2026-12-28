package remotemcp

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func htmlConversionFields() (map[string]any, []string) {
	image := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"src", "version_id"}, "properties": map[string]any{
		"src":        map[string]any{"type": "string", "minLength": 1, "description": "The img src exactly as the fragment's attribute reads it."},
		"version_id": map[string]any{"type": "string", "format": "uuid", "description": "An editor-shared image version."},
	}}
	return map[string]any{
		"html":   map[string]any{"type": "string", "description": "UTF-8 HTML fragment of at most 1 MiB, as a body element would hold it."},
		"images": map[string]any{"type": "array", "maxItems": importer.MaxHTMLFragmentImages, "items": image, "description": "Image mappings; each src once. Omit them first to list the fragment's images."},
	}, []string{"html"}
}

func parseHTMLConversion(raw []byte) (importer.HTMLFragmentRequest, error) {
	var in *importer.HTMLFragmentRequest
	if len(raw) == 0 || len(raw) > importer.MaxHTMLFragmentRequestBytes || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil {
		return importer.HTMLFragmentRequest{}, storage.ErrInvalid
	}
	return *in, nil
}

func (s *Server) convertHTMLTool(ctx context.Context, remote caller, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, "convertHTMLFragment")
	if err != nil {
		return toolFailure("HTML conversion is unavailable."), nil
	}
	in, err := parseHTMLConversion(req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid HTML conversion arguments: send html, and optionally images as src and version_id pairs."), nil
	}
	service := editorialservice.Service{Store: s.Store}
	result, err := service.ConvertHTML(ctx, authority, in)
	if err != nil {
		return toolFailure(htmlConversionErrorMessage(err)), nil
	}
	body, err := service.EncodeConversionAndFence(ctx, result)
	if err != nil {
		return toolFailure("HTML conversion is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}

func htmlConversionErrorMessage(err error) string {
	if input, ok := errors.AsType[*importer.HTMLFragmentInputError](err); ok {
		return input.Rule
	}
	switch {
	case errors.Is(err, importer.ErrHTMLFragmentLimits):
		return "The converted document exceeds the native size limit. Split the fragment."
	case errors.Is(err, storage.ErrMediaReferenceUnavailable):
		return "A mapped version_id is not an editor-shared image you can place; choose another image version (listMediaSelections)." + privateMediaHint
	case errors.Is(err, storage.ErrForbidden):
		return "Converting HTML requires the content capability."
	}
	return "HTML conversion is unavailable."
}
