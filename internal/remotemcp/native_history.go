package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"pressprout/internal/editorialservice"
	"pressprout/internal/storage"
)

type nativeHistoryListInput struct {
	Before *int64 `json:"before,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
}
type nativeHistoryRevisionInput struct {
	Revision int64 `json:"revision"`
}

func (s *Server) registerHistoryTools(server *mcp.Server, scope storage.EditorialMCPScope, remote storage.RemoteMCPAuthority) {
	if !scope.ShareFullRead || !scope.ShareHistory {
		return
	}
	service := editorialservice.Service{Store: s.Store}
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	integer := func(max int64) map[string]any {
		property := map[string]any{"type": "integer", "minimum": 1}
		if max > 0 {
			property["maximum"] = max
		}
		return property
	}
	listSchema := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"before": integer(0), "limit": integer(100)}}
	server.AddTool(&mcp.Tool{Name: "list_article_revisions", Description: "List private revisions of the selected article under the explicit history grant.", InputSchema: listSchema, Annotations: readonly}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		input := new(nativeHistoryListInput)
		if len(req.Params.Arguments) > 0 {
			if jsonv2.Unmarshal(req.Params.Arguments, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil {
				return toolFailure("Invalid tool arguments."), nil
			}
			// Explicit null selectors are not positive revision/page values.
			var fields map[string]json.RawMessage
			if jsonv2.Unmarshal(req.Params.Arguments, &fields) != nil {
				return toolFailure("Invalid tool arguments."), nil
			}
			if _, ok := fields["before"]; ok && input.Before == nil {
				return toolFailure("Invalid tool arguments."), nil
			}
			if _, ok := fields["limit"]; ok && input.Limit == nil {
				return toolFailure("Invalid tool arguments."), nil
			}
		}
		before := int64(0)
		limit := 20
		if input.Before != nil {
			before = *input.Before
			if before < 1 {
				return toolFailure("Invalid tool arguments."), nil
			}
		}
		if input.Limit != nil {
			limit = *input.Limit
			if limit < 1 || limit > 100 {
				return toolFailure("Invalid tool arguments."), nil
			}
		}
		authority, id, err := s.Store.LookupRemoteMCPEditorial(ctx, remote, storage.PersonalKeyHistory)
		if err != nil {
			return toolFailure("The shared article is unavailable."), nil
		}
		current, err := service.ReadRevisions(ctx, authority, id, before, limit)
		if err != nil {
			return toolFailure("The shared article is unavailable."), nil
		}
		body, err := service.EncodeRevisionsAndFence(ctx, current)
		if err != nil {
			return toolFailure("The shared article is unavailable."), nil
		}
		result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}
		if err := s.Store.FenceEditorialDraftRelease(ctx, current.Release); err != nil {
			return toolFailure("The shared article is unavailable."), nil
		}
		return result, nil
	})
	revisionSchema := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"revision"}, "properties": map[string]any{"revision": integer(0)}}
	server.AddTool(&mcp.Tool{Name: "get_article_revision", Description: "Read one retained private revision of the selected article using today's field permissions.", InputSchema: revisionSchema, Annotations: readonly}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var input *nativeHistoryRevisionInput
		if len(req.Params.Arguments) == 0 || jsonv2.Unmarshal(req.Params.Arguments, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || input.Revision < 1 {
			return toolFailure("Invalid tool arguments."), nil
		}
		authority, id, err := s.Store.LookupRemoteMCPEditorial(ctx, remote, storage.PersonalKeyHistory)
		if err != nil {
			return toolFailure("The shared article is unavailable."), nil
		}
		current, err := service.ReadRevision(ctx, authority, id, input.Revision)
		if err != nil {
			return toolFailure("The shared article is unavailable."), nil
		}
		body, err := service.EncodeRevisionAndFence(ctx, current)
		if err != nil {
			return toolFailure("The shared article is unavailable."), nil
		}
		result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}
		if err := s.Store.FenceEditorialDraftRelease(ctx, current.Release); err != nil {
			return toolFailure("The shared article is unavailable."), nil
		}
		return result, nil
	})
}
