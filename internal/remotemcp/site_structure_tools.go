package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// registerSiteStructureTools exposes the page tree, saved block
// patterns, and reusable blocks.
func (s *Server) registerSiteStructureTools(server toolRegistrar, c caller, grant callerGrant, _ builtinmodules.Set) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}

	if grant.Access.Anywhere(storage.CapReadDraft) {
		server.AddTool(&mcp.Tool{
			Name:        "get_page_tree",
			Description: "Read the page tree, version ETag and a page of unplaced groups visible to your account.",
			InputSchema: objectSchema(map[string]any{
				"garden":        map[string]any{"type": "string", "description": "Optional garden key or UUID filter."},
				"garden_id":     map[string]any{"type": "string", "format": "uuid", "description": "Optional garden UUID filter."},
				"outside_after": map[string]any{"type": "string", "format": "uuid", "description": "Pass tree.outside_next to read the next unplaced groups."},
				"under":         map[string]any{"type": "string", "format": "uuid", "description": "Read the branch below this translation_group_id. A large tree shows two levels first."},
				"view":          map[string]any{"type": "string", "enum": []string{"outline", "full"}, "description": "outline (default for AI agents) is one line per page, full lists every language with its content_id."},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
				return toolFailure("Reading the page tree requires editorial access."), nil
			}
			var after, gardenID, under uuid.UUID
			outline := !c.personalKey()
			if req != nil && req.Params != nil && len(req.Params.Arguments) > 0 {
				in, ok := decodeTool[struct {
					Garden   string    `json:"garden"`
					GardenID uuid.UUID `json:"garden_id"`
					After    uuid.UUID `json:"outside_after"`
					Under    uuid.UUID `json:"under"`
					View     string    `json:"view"`
				}](req.Params.Arguments, 2048)
				if !ok || in.View != "" && in.View != "outline" && in.View != "full" {
					return toolFailure("Use the outside_next cursor from the previous page."), nil
				}
				after, under = in.After, in.Under
				if in.View != "" {
					outline = in.View == "outline"
				}
				if in.GardenID != uuid.Nil {
					gardenID = in.GardenID
				} else if in.Garden != "" {
					resolved, gErr := s.resolveGarden(ctx, in.Garden)
					if gErr != nil {
						return toolFailure("Garden not found."), nil
					}
					gardenID = resolved
				}
			}
			scope := live.EditorialScope(s.Site, storage.CapReadDraft)
			scope.GardenID = gardenID
			tree, err := s.Store.PageTreeForScope(ctx, scope, after, uuid.Nil)
			if err != nil {
				if errors.Is(err, storage.ErrNotFound) {
					return toolFailure("Garden not found."), nil
				}
				return toolFailure("Could not load the page tree."), nil
			}
			if outline {
				short, found := compactTree(tree, under)
				if !found {
					return toolFailure("This tree has no such page. Read it without under."), nil
				}
				return jsonResult(map[string]any{"tree": short, "etag": strongDraftTag(tree.Version)})
			}
			return jsonResult(map[string]any{"tree": tree, "etag": strongDraftTag(tree.Version)})
		})

		server.AddTool(&mcp.Tool{
			Name:        "list_reusable_sections",
			Description: "List reusable content sections available in a locale.",
			InputSchema: objectSchema(map[string]any{
				"locale": map[string]any{"type": "string", "description": "BCP 47 language tag."},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"after":  map[string]any{"type": "string", "format": "uuid"},
			}, "locale"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Locale string    `json:"locale"`
				Limit  int       `json:"limit"`
				After  uuid.UUID `json:"after"`
			}](req.Params.Arguments, 2048)
			if !ok || in.Locale == "" {
				return toolFailure("Provide locale."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
				return toolFailure("Reading reusable sections requires draft access."), nil
			}
			limit := in.Limit
			if limit == 0 {
				limit = 50
			}
			if limit < 1 || limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			items, err := s.Store.EditorialSections(ctx, live.EditorialScope(s.Site, storage.CapReadDraft), in.Locale, in.After, limit+1)
			if err != nil {
				return toolFailure("Could not list reusable sections."), nil
			}
			var next string
			if len(items) > limit {
				items = items[:limit]
				next = items[limit-1].ContentID.String()
			}
			return jsonResult(map[string]any{"items": items, "next": next})
		})
	}

	if grant.Access.AnyPlace(storage.CapContent) && grant.CanMutatePublic() {
		server.AddTool(&mcp.Tool{
			Name:        "place_page_tree_node",
			Description: "Place or move a page translation group (group_id) in its garden's page tree under parent_group_id (omit for top level) at a zero-based position. Requires an all-language content OAuth grant covering the garden and current page tree version.",
			InputSchema: objectSchema(map[string]any{
				"group_id":         map[string]any{"type": "string", "format": "uuid"},
				"parent_group_id":  map[string]any{"type": "string", "format": "uuid", "description": "Optional parent group_id; omit for root level."},
				"position":         map[string]any{"type": "integer", "minimum": 0},
				"expected_version": map[string]any{"type": "integer", "minimum": 1, "description": "Current tree.version from get_page_tree."},
			}, "group_id", "position", "expected_version"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				GroupID         uuid.UUID `json:"group_id"`
				ParentGroupID   uuid.UUID `json:"parent_group_id"`
				Position        int       `json:"position"`
				ExpectedVersion int64     `json:"expected_version"`
			}](req.Params.Arguments, 2048)
			if !ok || in.GroupID == uuid.Nil || in.ExpectedVersion < 1 || in.Position < 0 {
				return toolFailure("Provide group_id, nonnegative position, and expected_version >= 1."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.AnyPlace(storage.CapContent) || !live.CanMutatePublic() {
				return toolFailure("Changing the page tree requires an all-language content OAuth grant."), nil
			}
			if !live.Access.Place(storage.CapContent, storage.WholeSite) {
				groupGarden, gErr := s.Store.TranslationGroupGarden(ctx, s.Site, in.GroupID)
				if gErr != nil {
					return toolFailure("Could not update the page tree."), nil
				}
				if !live.Access.Place(storage.CapContent, storage.PlaceIn(groupGarden)) {
					return toolFailure("Changing the page tree requires an all-language content OAuth grant covering this garden."), nil
				}
			}
			version, err := s.Store.PlacePageTreeNode(ctx, s.Site, in.GroupID, in.ParentGroupID, in.Position, in.ExpectedVersion)
			switch {
			case errors.Is(err, storage.ErrConflict):
				return toolFailure("The page tree changed. Reload it with get_page_tree before moving pages again."), nil
			case errors.Is(err, storage.ErrPageTreePlacement):
				return toolFailure(fmt.Sprintf("Choose a parent in the page tree that is not the page itself or below it, within %d levels.", s.limits().MaxPageTreeDepth)), nil
			case errors.Is(err, storage.ErrPageTreeFull):
				return toolFailure(fmt.Sprintf("The page tree holds at most %d pages.", s.limits().MaxPageTreeNodes)), nil
			case err != nil:
				return toolFailure("Could not update the page tree."), nil
			}
			return jsonResult(map[string]any{"version": version, "etag": strongDraftTag(version)})
		})

		server.AddTool(&mcp.Tool{
			Name:        "remove_page_tree_node",
			Description: "Remove a page translation group from its garden's page tree. Requires an all-language content OAuth grant covering the garden and current page tree version.",
			InputSchema: objectSchema(map[string]any{
				"group_id":         map[string]any{"type": "string", "format": "uuid"},
				"expected_version": map[string]any{"type": "integer", "minimum": 1},
			}, "group_id", "expected_version"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				GroupID         uuid.UUID `json:"group_id"`
				ExpectedVersion int64     `json:"expected_version"`
			}](req.Params.Arguments, 1024)
			if !ok || in.GroupID == uuid.Nil || in.ExpectedVersion < 1 {
				return toolFailure("Provide group_id and expected_version >= 1."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.AnyPlace(storage.CapContent) || !live.CanMutatePublic() {
				return toolFailure("Changing the page tree requires an all-language content OAuth grant."), nil
			}
			if !live.Access.Place(storage.CapContent, storage.WholeSite) {
				groupGarden, gErr := s.Store.TranslationGroupGarden(ctx, s.Site, in.GroupID)
				if gErr != nil {
					return toolFailure("Could not remove page from tree."), nil
				}
				if !live.Access.Place(storage.CapContent, storage.PlaceIn(groupGarden)) {
					return toolFailure("Changing the page tree requires an all-language content OAuth grant covering this garden."), nil
				}
			}
			version, err := s.Store.RemovePageTreeNode(ctx, s.Site, in.GroupID, in.ExpectedVersion)
			switch {
			case errors.Is(err, storage.ErrConflict):
				return toolFailure("The page tree changed. Reload it with get_page_tree first."), nil
			case err != nil:
				return toolFailure("Could not remove page from tree."), nil
			}
			return jsonResult(map[string]any{"version": version, "etag": strongDraftTag(version)})
		})
	}

	if grant.Access.Anywhere(storage.CapContent) {
		server.AddTool(&mcp.Tool{
			Name:        "list_block_patterns",
			Description: "List saved reusable block patterns available in the block editor inserter.",
			InputSchema: objectSchema(nil),
			Annotations: readonly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapContent) {
				return toolFailure("Saved block patterns require the content capability."), nil
			}
			patterns, err := s.Store.BlockPatterns(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not list block patterns."), nil
			}
			return jsonResult(map[string]any{"items": patterns})
		})

		server.AddTool(&mcp.Tool{
			Name:        "get_block_pattern",
			Description: "Read one saved block pattern including its full block document and version ETag.",
			InputSchema: objectSchema(map[string]any{
				"pattern_id": map[string]any{"type": "string", "format": "uuid"},
			}, "pattern_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				PatternID uuid.UUID `json:"pattern_id"`
			}](req.Params.Arguments, 1024)
			if !ok || in.PatternID == uuid.Nil {
				return toolFailure("Provide pattern_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapContent) {
				return toolFailure("Saved block patterns require the content capability."), nil
			}
			pattern, err := s.Store.BlockPattern(ctx, s.Site, in.PatternID)
			if err != nil {
				return toolFailure("Block pattern not found."), nil
			}
			return jsonResult(map[string]any{"pattern": pattern, "etag": strongDraftTag(pattern.Version)})
		})

		server.AddTool(&mcp.Tool{
			Name:        "create_block_pattern",
			Description: "Save a new reusable block pattern (title and block document JSON) for editors.",
			InputSchema: objectSchema(map[string]any{
				"title":    map[string]any{"type": "string", "maxLength": 120},
				"document": map[string]any{"type": "object", "description": "Valid Pressprout block document JSON."},
			}, "title", "document"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Title    string          `json:"title"`
				Document json.RawMessage `json:"document"`
			}](req.Params.Arguments, 6*storage.MaxBlockPatternBytes+4096)
			if !ok || in.Title == "" || len(in.Document) == 0 {
				return toolFailure("Provide title and document."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapContent) {
				return toolFailure("Saving block patterns requires the content capability."), nil
			}
			pattern, err := s.Store.CreateBlockPattern(ctx, s.Site, live.ActorID, in.Title, in.Document)
			if err != nil {
				return toolFailure("Could not save block pattern: " + err.Error()), nil
			}
			return jsonResult(map[string]any{"pattern": pattern, "etag": strongDraftTag(pattern.Version)})
		})

		server.AddTool(&mcp.Tool{
			Name:        "rename_block_pattern",
			Description: "Rename an existing saved block pattern using its current expected_version.",
			InputSchema: objectSchema(map[string]any{
				"pattern_id":       map[string]any{"type": "string", "format": "uuid"},
				"title":            map[string]any{"type": "string", "maxLength": 120},
				"expected_version": map[string]any{"type": "integer", "minimum": 1},
			}, "pattern_id", "title", "expected_version"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				PatternID       uuid.UUID `json:"pattern_id"`
				Title           string    `json:"title"`
				ExpectedVersion int64     `json:"expected_version"`
			}](req.Params.Arguments, 2048)
			if !ok || in.PatternID == uuid.Nil || in.Title == "" || in.ExpectedVersion < 1 {
				return toolFailure("Provide pattern_id, title, and expected_version >= 1."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapContent) {
				return toolFailure("Renaming block patterns requires the content capability."), nil
			}
			pattern, err := s.Store.RenameBlockPattern(ctx, s.Site, in.PatternID, live.ActorID, in.ExpectedVersion, in.Title)
			if err != nil {
				return toolFailure("Could not rename block pattern."), nil
			}
			return jsonResult(map[string]any{"pattern": pattern, "etag": strongDraftTag(pattern.Version)})
		})

		server.AddTool(&mcp.Tool{
			Name:        "delete_block_pattern",
			Description: "Delete a saved block pattern using its current expected_version.",
			InputSchema: objectSchema(map[string]any{
				"pattern_id":       map[string]any{"type": "string", "format": "uuid"},
				"expected_version": map[string]any{"type": "integer", "minimum": 1},
			}, "pattern_id", "expected_version"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				PatternID       uuid.UUID `json:"pattern_id"`
				ExpectedVersion int64     `json:"expected_version"`
			}](req.Params.Arguments, 1024)
			if !ok || in.PatternID == uuid.Nil || in.ExpectedVersion < 1 {
				return toolFailure("Provide pattern_id and expected_version >= 1."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Anywhere(storage.CapContent) {
				return toolFailure("Deleting block patterns requires the content capability."), nil
			}
			if err := s.Store.DeleteBlockPattern(ctx, s.Site, in.PatternID, live.ActorID, in.ExpectedVersion); err != nil {
				return toolFailure("Could not delete block pattern."), nil
			}
			return jsonResult(map[string]any{"deleted": true, "pattern_id": in.PatternID})
		})
	}
}
