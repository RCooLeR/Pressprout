package editorialmcp

import (
	"context"
	"fmt"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Older CMS versions ignore the view filter. Decode only the flags even when
// the response includes the full pinned draft. Older versions omit false artwork.
type sharedFields struct {
	Text    *bool `json:"share_text"`
	SEO     *bool `json:"share_seo"`
	Media   *bool `json:"share_media"`
	Artwork *bool `json:"share_artwork"`
}

type proposalInputSchema struct {
	Type                 string         `json:"type"`
	AdditionalProperties bool           `json:"additionalProperties"`
	MinProperties        int            `json:"minProperties"`
	Properties           map[string]any `json:"properties"`
}

func (f sharedFields) proposalSchema() proposalInputSchema {
	properties := make(map[string]any, 4)
	if *f.Text {
		properties["paragraph"] = map[string]any{
			"type": "string", "minLength": 1, "maxLength": storage.MaxEditorialMCPParagraphBytes,
			"description": fmt.Sprintf("One nonblank plain-text paragraph without control characters, up to %d UTF-8 bytes.", storage.MaxEditorialMCPParagraphBytes),
		}
	}
	if *f.SEO {
		properties["seo_description"] = map[string]any{
			"type": "string", "maxLength": storage.MaxEditorialMCPSEOBytes,
			"description": fmt.Sprintf("Localized search description without control characters, up to %d UTF-8 bytes. An empty string clears it.", storage.MaxEditorialMCPSEOBytes),
		}
	}
	if *f.Media {
		properties["featured_image_version_id"] = map[string]any{
			"type": "string", "format": "uuid",
			"description": "Eligible cover version UUID returned by list_cover_images.",
		}
	}
	if f.Artwork != nil && *f.Artwork {
		properties["artwork_brief"] = map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"brief", "placement"},
			"description": "One artwork brief for separate operator approval.",
			"properties": map[string]any{
				"brief": map[string]any{
					"type": "string", "minLength": 1, "maxLength": storage.MaxEditorialMCPArtworkBriefBytes,
					"description": fmt.Sprintf("Nonblank multiline artwork prompt, up to %d UTF-8 bytes.", storage.MaxEditorialMCPArtworkBriefBytes),
				},
				"placement": map[string]any{"type": "string", "enum": []string{"featured", "inline"}, "description": "Intended placement for editor review."},
			},
		}
	}
	return proposalInputSchema{Type: "object", MinProperties: 1, Properties: properties}
}

// Scope discovery per request without sharing mutable tool metadata with the SDK.
// Calling a tool still goes through the CMS's live grant and revision checks.
func (c articleConnection) scopeDiscovery(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, request)
		if method != "tools/list" || err != nil {
			return result, err
		}
		var fields sharedFields
		err = c.call(ctx, "draft", url.Values{"view": {"permissions"}}, nil, &fields)
		if err == nil && (fields.Text == nil || fields.SEO == nil || fields.Media == nil) {
			err = errInvalidResponse
		}
		if err != nil {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: err.Error()}
		}
		list := result.(*mcp.ListToolsResult)
		// These descriptors belong to one live grant. A client listing
		// tools again must recheck its scope, including after revocation.
		list.Cacheable = mcp.Cacheable{CacheScope: "private", TTLMs: 0}
		schema := fields.proposalSchema()
		tools := make([]*mcp.Tool, 0, len(list.Tools))
		for _, tool := range list.Tools {
			switch tool.Name {
			case "list_cover_images":
				if !*fields.Media {
					continue
				}
			case "submit_proposal":
				if len(schema.Properties) == 0 {
					continue
				}
				scoped := *tool
				scoped.InputSchema = schema
				tool = &scoped
			}
			tools = append(tools, tool)
		}
		list.Tools = tools
		return list, nil
	}
}
