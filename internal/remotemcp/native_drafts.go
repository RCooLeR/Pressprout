package remotemcp

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func toolFailure(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}
func strongDraftTag(version int64) string { return `"` + strconv.FormatInt(version, 10) + `"` }

func articleViewField() map[string]any {
	return map[string]any{"type": "string", "enum": []string{"full", "summary"}, "description": "Default full. Use summary for title, slug, content_id, version, draft_revision and etag without the block document."}
}

func (s *Server) articleSummary(ctx context.Context, current storage.EditorialDraftResult, saved bool) (*mcp.CallToolResult, error) {
	data := map[string]any{
		"etag": strongDraftTag(current.Status.Version), "can_edit": current.CanEdit,
		"summary": map[string]any{"content_id": current.Status.ContentID, "title": current.Snapshot.Title, "slug": current.Snapshot.Slug, "version": current.Status.Version, "draft_revision": current.Snapshot.Revision},
	}
	if hidden := editorialservice.HiddenRichTextFields(current.RetainedFields, current.ActiveFields, current.Snapshot.Values); len(hidden) > 0 {
		data["hidden_rich_text_fields"] = hidden
	}
	out, err := jsonResult(data)
	if err != nil || s.Store.FenceEditorialDraftRelease(ctx, current.Release) != nil {
		if saved {
			return unknownSave(), nil
		}
		return toolFailure("The article is unavailable."), nil
	}
	return out, nil
}

func (s *Server) saveArticle(ctx context.Context, service editorialservice.Service, authority storage.EditorialAuthority, current storage.EditorialDraftResult, edit articleEdit) (*mcp.CallToolResult, error) {
	if !current.CanEdit {
		return toolFailure("The selected article cannot be edited."), nil
	}
	if edit.IfMatch != strongDraftTag(current.Status.Version) {
		if err := s.Store.FenceEditorialDraftRelease(ctx, current.Release); err != nil {
			return toolFailure("The article is unavailable."), nil
		}
		return staleDraft(strongDraftTag(current.Status.Version)), nil
	}
	saved, err := service.Save(ctx, authority, current, edit.apply(current.Snapshot))
	switch {
	case errors.Is(err, editorialservice.ErrInvalidLayout):
		field := "/draft/layout_key"
		if edit.Changes != nil {
			field = "/changes/layout_key"
		}
		return inputProblem(field, "The selected layout is unavailable.").result(), nil
	case errors.Is(err, storage.ErrInvalid):
		return inputProblem("", "The submitted draft is invalid. Check the block document, custom fields and referenced media.").result(), nil
	case errors.Is(err, storage.ErrConflict):
		return staleDraft(""), nil
	case errors.Is(err, storage.ErrEditingLocked):
		return toolProblem{Code: "editing_locked", Retry: "wait", Message: "Another editor is editing this article exclusively. Try again after they leave."}.result(), nil
	case err != nil:
		return unknownSave(), nil
	}
	if edit.Changes != nil {
		return s.articleSummary(ctx, saved, true)
	}
	body, err := service.EncodeAndFence(ctx, saved)
	if err != nil {
		return unknownSave(), nil
	}
	text := fmt.Sprintf(`{"etag":%s,"article":%s}`, strconv.Quote(strongDraftTag(saved.Status.Version)), body)
	result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	if err := s.Store.FenceEditorialDraftRelease(ctx, saved.Release); err != nil {
		return unknownSave(), nil
	}
	return result, nil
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
		saveSchema := articleSaveSchema(true)
		server.AddTool(&mcp.Tool{Name: "save_draft", Description: "Save without publishing. Copy etag from get_saved_article to if_match. Pass changes for a partial edit and compact summary, or the edited article as draft for a full replacement.", InputSchema: saveSchema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var input articleEdit
			if err := jsonv2.Unmarshal(req.Params.Arguments, &input, jsonv2.RejectUnknownMembers(true)); err != nil {
				return articleDecodeProblem(err).result(), nil
			}
			authority, id, err := s.Store.LookupRemoteMCPEditorial(ctx, remote.OAuth, "save")
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			if problem := input.validate(id); problem != nil {
				return problem.result(), nil
			}
			current, err := service.Read(ctx, authority, id)
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			return s.saveArticle(ctx, service, authority, current, input)
		})
	}
}
