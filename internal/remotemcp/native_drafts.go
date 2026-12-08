package remotemcp

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func toolFailure(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}
func strongDraftTag(version int64) string { return `"` + strconv.FormatInt(version, 10) + `"` }

type nativeSaveInput struct {
	IfMatch string                  `json:"if_match"`
	Draft   *editorialservice.Draft `json:"draft"`
}

// Native tools expose one text representation. Returning the same large draft
// in structuredContent as well would duplicate it in the SDK response.
func (s *Server) registerNativeTools(server *mcp.Server, scope storage.EditorialMCPScope, remote caller) {
	s.registerHistoryTools(server, scope, remote)
	service := editorialservice.Service{Store: s.Store, Layouts: s.Layouts}
	schema := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{}}
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	if scope.ShareFullRead {
		server.AddTool(&mcp.Tool{Name: "get_saved_article", Description: "Read the selected saved article body and fields permitted to its owner.", InputSchema: schema, Annotations: readonly}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if len(req.Params.Arguments) != 0 {
				var input *struct{}
				if jsonv2.Unmarshal(req.Params.Arguments, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil {
					return toolFailure("Invalid tool arguments."), nil
				}
			}
			authority, id, err := s.Store.LookupRemoteMCPEditorial(ctx, remote.OAuth, "article")
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			current, err := service.Read(ctx, authority, id)
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			body, err := service.EncodeAndFence(ctx, current)
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			text := fmt.Sprintf(`{"etag":%s,"article":%s}`, strconv.Quote(strongDraftTag(current.Status.Version)), body)
			result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
			if err := s.Store.FenceEditorialDraftRelease(ctx, current.Release); err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			return result, nil
		})
	}
	if scope.ShareFullRead && scope.ShareSave {
		draftSchema := map[string]any{"type": "object", "additionalProperties": false, "description": "Native complete draft input; preserve fields from the saved article and supply edited values.", "properties": map[string]any{
			"title": map[string]any{"type": "string"}, "slug": map[string]any{"type": "string"},
			"body":                      map[string]any{"description": "Native editor document."},
			"values":                    map[string]any{"type": []string{"array", "null"}, "items": map[string]any{"type": "object"}},
			"term_ids":                  map[string]any{"type": []string{"array", "null"}, "items": map[string]any{"type": "string"}},
			"layout_key":                map[string]any{"type": []string{"string", "null"}},
			"featured_image_version_id": map[string]any{"type": []string{"string", "null"}},
			"module_overrides":          map[string]any{"type": []string{"object", "null"}},
		}}
		saveSchema := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"if_match", "draft"}, "properties": map[string]any{"if_match": map[string]any{"type": "string", "description": "Exact strong ETag returned by get_saved_article."}, "draft": draftSchema}}
		server.AddTool(&mcp.Tool{Name: "save_draft", Description: "Save the selected article draft with the strong ETag returned by get_saved_article. This does not publish.", InputSchema: saveSchema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var input *nativeSaveInput
			if len(req.Params.Arguments) == 0 || jsonv2.Unmarshal(req.Params.Arguments, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || input.Draft == nil || input.IfMatch == "" {
				return toolFailure("Invalid tool arguments."), nil
			}
			authority, id, err := s.Store.LookupRemoteMCPEditorial(ctx, remote.OAuth, "save")
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			current, err := service.Read(ctx, authority, id)
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			if !current.CanEdit || input.IfMatch != strongDraftTag(current.Status.Version) {
				if err := s.Store.FenceEditorialDraftRelease(ctx, current.Release); err != nil {
					return toolFailure("The shared article is unavailable."), nil
				}
				return toolFailure("The draft cannot be saved with this version. Read it again before saving."), nil
			}
			saved, err := service.Save(ctx, authority, current, *input.Draft)
			if errors.Is(err, editorialservice.ErrInvalidLayout) {
				return toolFailure("The selected layout is unavailable."), nil
			}
			if errors.Is(err, storage.ErrInvalid) {
				return toolFailure("The submitted draft is invalid."), nil
			}
			if errors.Is(err, storage.ErrConflict) {
				return toolFailure("The shared article is unavailable or changed. Reconnect before saving."), nil
			}
			if errors.Is(err, storage.ErrEditingLocked) {
				return toolFailure("Another editor is editing this article exclusively. Try again after they leave."), nil
			}
			if err != nil {
				return toolFailure("The save may have completed. Reconnect and read the draft before another save."), nil
			}
			body, err := service.EncodeAndFence(ctx, saved)
			if err != nil {
				return toolFailure("The save may have completed. Reconnect and read the draft before another save."), nil
			}
			text := fmt.Sprintf(`{"etag":%s,"article":%s}`, strconv.Quote(strongDraftTag(saved.Status.Version)), body)
			result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
			if err := s.Store.FenceEditorialDraftRelease(ctx, saved.Release); err != nil {
				return toolFailure("The save may have completed. Reconnect and read the draft before another save."), nil
			}
			return result, nil
		})
	}
}
