package remotemcp

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func toolFailure(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}
func strongDraftTag(version int64) string { return `"` + strconv.FormatInt(version, 10) + `"` }

func articleViewField(agent bool) map[string]any {
	description := "Default full (or content when block or find is set). Use summary for metadata only, or content for compact blocks and fields with editable value IDs."
	if agent {
		description = "Default content: blocks and fields with short, editable value IDs. Use summary for metadata only, or full only to replace a complete article with draft."
	}
	return map[string]any{"type": "string", "enum": []string{"content", "summary", "full"}, "description": description}
}

func articleReadSchema(includeContentID, agent bool) map[string]any {
	props := map[string]any{
		"view":  articleViewField(agent),
		"block": map[string]any{"type": "string", "description": "Return only this block container in compact content form, or scope find to this block."},
		"find":  map[string]any{"type": "string", "description": "Find text across title, slug, body and custom fields. Returns matching value_id, block_id, path and snippet."},
	}
	if includeContentID {
		props["content_id"] = map[string]any{"type": "string", "format": "uuid"}
		return objectSchema(props, "content_id")
	}
	return objectSchema(props)
}

type articleReadArgs struct {
	View  string  `json:"view"`
	Block *string `json:"block"`
	Find  *string `json:"find"`
}

func (a articleReadArgs) validate() *toolProblem {
	if a.View != "" && a.View != "full" && a.View != "summary" && a.View != "content" {
		return inputProblem("/view", "Choose full, summary, or content.")
	}
	if a.Block != nil && (*a.Block == "" || *a.Block == uuid.Nil.String()) {
		return inputProblem("/block", "Supply the ID of a block from get_article.")
	}
	if a.Find != nil && strings.TrimSpace(*a.Find) == "" {
		return inputProblem("/find", "Supply non-empty search text for find.")
	}
	if (a.Block != nil || a.Find != nil) && a.View != "" && a.View != "content" {
		return inputProblem("/view", "block and find can only be used with view=content (or omitted view).")
	}
	return nil
}

func (s *Server) editorialService() editorialservice.Service {
	return editorialservice.Service{
		Store:        s.Store,
		Layouts:      s.Layouts,
		SiteID:       s.Site,
		HostID:       s.HostID,
		PublicOrigin: s.PublicOrigin,
	}
}

// renderArticleRead answers with the selected view. An agent reads the compact
// content unless it asks for the complete article, with short value IDs.
func (s *Server) renderArticleRead(ctx context.Context, service editorialservice.Service, current storage.EditorialDraftResult, args articleReadArgs, includeCanEdit, agent bool, unavailable string) (*mcp.CallToolResult, error) {
	tag := strongDraftTag(current.Status.Version)
	ids := editorialservice.ValueShortIDs(current.Snapshot.Values)
	compact := func(body []byte) *mcp.CallToolResult {
		if agent {
			body = ids.Shorten(body)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.TrimSpace(string(body))}}}
	}
	if agent && args.View == "" && args.Find == nil && args.Block == nil {
		args.View = "content"
	}
	var block *uuid.UUID
	if args.Block != nil {
		if id, ok := ids.Resolve(*args.Block); ok {
			block = &id
		} else {
			block = &uuid.Max // No block has this ID, so the answer is the usual "not found".
		}
	}
	var canEditPtr *bool
	if includeCanEdit {
		v := current.CanEdit
		canEditPtr = &v
	}
	if args.Find != nil {
		matches, ok := editorialservice.FindInDraft(current, *args.Find, block)
		if !ok {
			if s.Store.FenceEditorialDraftRelease(ctx, current.Release) != nil {
				return toolFailure(unavailable), nil
			}
			return inputProblem("/block", fmt.Sprintf("Block %s was not found in this article.", *args.Block)).result(), nil
		}
		payload := map[string]any{
			"etag":       tag,
			"content_id": current.Status.ContentID,
			"query":      *args.Find,
			"matches":    matches,
		}
		if includeCanEdit {
			payload["can_edit"] = current.CanEdit
		}
		if agent {
			for i := range matches {
				if matches[i].FieldKey != "" {
					matches[i].FieldID = nil // The path names the field already.
				}
			}
		}
		body, err := service.EncodePayloadAndFence(ctx, current.Release, payload)
		if err != nil {
			return toolFailure(unavailable), nil
		}
		return compact(body), nil
	}
	if block != nil {
		lookup, ok := editorialservice.BuildBlockView(current, *block)
		if !ok {
			if s.Store.FenceEditorialDraftRelease(ctx, current.Release) != nil {
				return toolFailure(unavailable), nil
			}
			return inputProblem("/block", fmt.Sprintf("Block %s was not found in this article.", *args.Block)).result(), nil
		}
		payload := map[string]any{
			"etag":       tag,
			"content_id": current.Status.ContentID,
			"field_key":  lookup.FieldKey,
			"index":      lookup.Index,
			"block":      lookup.Block,
		}
		if includeCanEdit {
			payload["can_edit"] = current.CanEdit
		}
		body, err := service.EncodePayloadAndFence(ctx, current.Release, payload)
		if err != nil {
			return toolFailure(unavailable), nil
		}
		return compact(body), nil
	}
	if args.View == "content" {
		current.Status.PublicURL = service.PublicURL(ctx, current.Status)
		payload := editorialservice.BuildContentView(tag, canEditPtr, current)
		body, err := service.EncodePayloadAndFence(ctx, current.Release, payload)
		if err != nil {
			return toolFailure(unavailable), nil
		}
		return compact(body), nil
	}
	if args.View == "summary" {
		return s.articleSummaryWithChanges(ctx, current, false, false, nil)
	}
	body, err := service.EncodeAndFence(ctx, current)
	if err != nil {
		return toolFailure(unavailable), nil
	}
	var text string
	if includeCanEdit {
		text = fmt.Sprintf(`{"etag":%s,"can_edit":%t,"article":%s}`, strconv.Quote(tag), current.CanEdit, body)
	} else {
		text = fmt.Sprintf(`{"etag":%s,"article":%s}`, strconv.Quote(tag), body)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
}

func (s *Server) articleSummary(ctx context.Context, current storage.EditorialDraftResult, saved bool) (*mcp.CallToolResult, error) {
	return s.articleSummaryWithChanges(ctx, current, saved, false, nil)
}

// compactChanges names each changed value by its short ID and field key. The
// agent sent the rest itself.
func compactChanges(entries []editorialservice.ValueChangeEntry, ids editorialservice.ShortIDs) []map[string]any {
	out := make([]map[string]any, len(entries))
	for i, entry := range entries {
		out[i] = map[string]any{"value_id": ids.Of(entry.ValueID), "field": entry.FieldKey}
		if entry.FieldKey == "" {
			out[i]["field"] = entry.FieldID
		}
		if entry.ParentID != nil {
			out[i]["parent_value_id"] = ids.Of(*entry.ParentID)
		}
	}
	return out
}

func (s *Server) articleSummaryWithChanges(ctx context.Context, current storage.EditorialDraftResult, saved, agent bool, changes *editorialservice.ValuePatchSummary) (*mcp.CallToolResult, error) {
	ids := editorialservice.ValueShortIDs(current.Snapshot.Values)
	summary := map[string]any{"content_id": current.Status.ContentID, "title": current.Snapshot.Title, "slug": current.Snapshot.Slug, "version": current.Status.Version, "draft_revision": current.Snapshot.Revision}
	if pubURL := s.editorialService().PublicURL(ctx, current.Status); pubURL != "" {
		summary["public_url"] = pubURL
	}
	data := map[string]any{
		"etag": strongDraftTag(current.Status.Version), "can_edit": current.CanEdit,
		"summary": summary,
	}
	if changes != nil && agent {
		// The values that were set need no list: each kept its ID.
		if len(changes.UpdatedValues) > 0 {
			data["updated_count"] = len(changes.UpdatedValues)
		}
		if len(changes.AddedValues) > 0 {
			data["added_values"] = compactChanges(changes.AddedValues, ids)
		}
	} else if changes != nil {
		if len(changes.UpdatedValues) > 0 {
			data["updated_values"] = changes.UpdatedValues
		}
		if len(changes.AddedValues) > 0 {
			data["added_values"] = changes.AddedValues
		}
	}
	if changes != nil {
		if changes.HasRemovals || changes.RemovedCount > 0 {
			data["removed_count"] = changes.RemovedCount
		}
	}
	if len(current.Snapshot.DroppedFieldIDs) > 0 {
		data["dropped_field_ids"] = current.Snapshot.DroppedFieldIDs
	}
	if len(current.Snapshot.DroppedTermIDs) > 0 {
		data["dropped_term_ids"] = current.Snapshot.DroppedTermIDs
	}
	if hidden := editorialservice.HiddenRichTextFields(current.RetainedFields, current.ActiveFields, current.Snapshot.Values); len(hidden) > 0 {
		data["hidden_rich_text_fields"] = hidden
	}
	out, err := jsonResult(data)
	if err == nil && agent {
		out.Content[0].(*mcp.TextContent).Text = string(ids.Shorten([]byte(out.Content[0].(*mcp.TextContent).Text)))
		out.StructuredContent = nil
	}
	if err != nil || s.Store.FenceEditorialDraftRelease(ctx, current.Release) != nil {
		if saved {
			return unknownSave(), nil
		}
		return toolFailure("The article is unavailable."), nil
	}
	return out, nil
}

func (s *Server) saveArticle(ctx context.Context, service editorialservice.Service, authority storage.EditorialAuthority, current storage.EditorialDraftResult, edit articleEdit, agent bool) (*mcp.CallToolResult, error) {
	if !current.CanEdit {
		return toolFailure("The selected article cannot be edited."), nil
	}
	if edit.IfMatch != strongDraftTag(current.Status.Version) {
		if err := s.Store.FenceEditorialDraftRelease(ctx, current.Release); err != nil {
			return toolFailure("The article is unavailable."), nil
		}
		return staleDraft(strongDraftTag(current.Status.Version)), nil
	}
	draft, patchResult, patchErr := edit.applyWithFields(current.Snapshot, current.Fields)
	if patchErr != nil {
		if err := s.Store.FenceEditorialDraftRelease(ctx, current.Release); err != nil {
			return toolFailure("The article is unavailable."), nil
		}
		return inputProblem(patchErr.Pointer, patchErr.Error()).result(), nil
	}
	saved, err := service.Save(ctx, authority, current, draft)
	switch {
	case errors.Is(err, editorialservice.ErrInvalidLayout):
		field := "/draft/layout_key"
		if edit.Changes != nil {
			field = "/changes/layout_key"
		}
		return inputProblem(field, "The selected layout is unavailable.").result(), nil
	case errors.Is(err, storage.ErrMediaReferenceUnavailable):
		return inputProblem("", unavailableMedia).result(), nil
	case errors.Is(err, storage.ErrInvalid):
		if patchResult != nil {
			if detail := patchResult.MapFieldValidationError(err); detail != nil {
				return inputProblem(detail.Pointer, detail.Error()).result(), nil
			}
		}
		defaultPtr := "/draft/values"
		if edit.Changes != nil {
			defaultPtr = "/changes/values"
		}
		if detail := editorialservice.FormatFieldValidationError(err, defaultPtr); detail != nil {
			return inputProblem(detail.Pointer, detail.Error()).result(), nil
		}
		return refusedInput(err, "The submitted draft is invalid. Check the block document, custom fields and referenced media.").result(), nil
	case errors.Is(err, storage.ErrConflict):
		return staleDraft(""), nil
	case errors.Is(err, storage.ErrEditingLocked):
		return toolProblem{Code: "editing_locked", Retry: "wait", Message: "Another editor is editing this article exclusively. Try again after they leave."}.result(), nil
	case err != nil:
		return unknownSave(), nil
	}
	if edit.Changes != nil {
		var summary *editorialservice.ValuePatchSummary
		if patchResult != nil {
			summary = &patchResult.Summary
		}
		return s.articleSummaryWithChanges(ctx, saved, true, agent, summary)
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
	service := s.editorialService()
	schema := articleReadSchema(false, false)
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	if scope.ShareFullRead {
		server.AddTool(&mcp.Tool{Name: "get_saved_article", Description: "Read the selected saved article body and fields permitted to its owner. Optional view (full, summary, content), block and find narrow the response.", InputSchema: schema, Annotations: readonly}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args articleReadArgs
			if len(req.Params.Arguments) != 0 {
				if len(req.Params.Arguments) > 4096 {
					return toolFailure("Invalid tool arguments."), nil
				}
				var input *articleReadArgs
				if jsonv2.Unmarshal(req.Params.Arguments, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil {
					return toolFailure("Invalid tool arguments."), nil
				}
				args = *input
			}
			if problem := args.validate(); problem != nil {
				return problem.result(), nil
			}
			authority, id, err := s.Store.LookupRemoteMCPEditorial(ctx, remote.OAuth, "article")
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			current, err := service.Read(ctx, authority, id)
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			return s.renderArticleRead(ctx, service, current, args, false, false, "The shared article is unavailable.")
		})
	}
	if scope.ShareFullRead && scope.ShareSave {
		saveSchema := articleSaveSchema(true)
		server.AddTool(&mcp.Tool{Name: "save_draft", Description: "Save without publishing. Copy etag from get_saved_article to if_match. Pass changes (including set_values, add_values and remove_values) for a partial edit and compact summary, or the edited article as draft for a full replacement.", InputSchema: saveSchema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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
			if problem := input.prepareValues(req.Params.Arguments); problem != nil {
				return problem.result(), nil
			}
			current, err := service.Read(ctx, authority, id)
			if err != nil {
				return toolFailure("The shared article is unavailable."), nil
			}
			return s.saveArticle(ctx, service, authority, current, input, false)
		})
	}
}

