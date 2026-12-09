package remotemcp

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// registerSiteConfigTools exposes site option pages, permalink bases,
// operational settings (read-only), and the visual public form builder.
func (s *Server) registerSiteConfigTools(server *mcp.Server, c caller, grant callerGrant, modules builtinmodules.Set) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}
	writePublic := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(true)}

	if grant.SiteWide("settings") {
		server.AddTool(&mcp.Tool{
			Name:        "list_option_pages",
			Description: "List configured site option pages (global structured site fields). Requires a site-wide settings grant.",
			InputSchema: objectSchema(map[string]any{
				"after": map[string]any{"type": "string"},
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				After string `json:"after"`
				Limit int    `json:"limit"`
			}](req.Params.Arguments, 1024)
			if !ok {
				in.Limit = 25
			}
			if in.Limit == 0 {
				in.Limit = 25
			}
			if in.Limit < 1 || in.Limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			if in.After != "" && !storage.ValidOptionPageKey(in.After) {
				return toolFailure("Invalid option page key cursor."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.SiteWide("settings") {
				return toolFailure("Listing option pages requires a site-wide settings grant."), nil
			}
			items, err := s.Store.ListOptionPages(ctx, s.Site, in.After, in.Limit+1)
			if err != nil {
				return toolFailure("Could not list option pages."), nil
			}
			var next string
			if len(items) > in.Limit {
				items, next = items[:in.Limit], items[in.Limit-1].Key
			}
			return jsonResult(map[string]any{"items": items, "next": next})
		})

		server.AddTool(&mcp.Tool{
			Name:        "get_option_edition",
			Description: "Read one locale edition of a site option page along with its schema_version and edition version.",
			InputSchema: objectSchema(map[string]any{
				"key":    map[string]any{"type": "string"},
				"locale": map[string]any{"type": "string"},
			}, "key", "locale"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Key    string `json:"key"`
				Locale string `json:"locale"`
			}](req.Params.Arguments, 1024)
			if !ok || !storage.ValidOptionPageKey(in.Key) || in.Locale == "" {
				return toolFailure("Provide a valid option page key and locale."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.SiteWide("settings") {
				return toolFailure("Reading option pages requires a site-wide settings grant."), nil
			}
			edition, err := s.Store.OptionEdition(ctx, s.Site, in.Key, in.Locale)
			if err != nil {
				return toolFailure("Option page edition not found."), nil
			}
			return jsonResult(edition)
		})

		if grant.CanMutatePublic() {
			server.AddTool(&mcp.Tool{
				Name:        "save_option_edition",
				Description: "Save field values for one locale edition of a site option page using its current schema_version and expected_version. Requires a site-wide settings OAuth grant.",
				InputSchema: objectSchema(map[string]any{
					"key":              map[string]any{"type": "string"},
					"locale":           map[string]any{"type": "string"},
					"schema_version":   map[string]any{"type": "integer", "minimum": 1},
					"expected_version": map[string]any{"type": "integer", "minimum": 0},
					"values":           map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
				}, "key", "locale", "schema_version", "expected_version", "values"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					Key             string               `json:"key"`
					Locale          string               `json:"locale"`
					SchemaVersion   int64                `json:"schema_version"`
					ExpectedVersion int64                `json:"expected_version"`
					Values          []storage.FieldValue `json:"values"`
				}](req.Params.Arguments, int(storage.MaxFieldsDocumentBytes+4096))
				if !ok || !storage.ValidOptionPageKey(in.Key) || in.Locale == "" || in.SchemaVersion < 1 || in.ExpectedVersion < 0 || in.Values == nil {
					return toolFailure("Provide key, locale, schema_version >= 1, expected_version >= 0, and values."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.SiteWide("settings") || !live.CanMutatePublic() {
					return toolFailure("Saving option editions requires a site-wide settings OAuth grant."), nil
				}
				saved, err := s.Store.SaveOptionEditionForAgent(ctx, c.OAuth, in.Key, in.Locale, in.ExpectedVersion, in.SchemaVersion, in.Values)
				switch {
				case errors.Is(err, storage.ErrConflict):
					return toolFailure("The option page definition or locale edition changed. Reload get_option_edition first."), nil
				case err != nil:
					return toolFailure("Could not save option edition: " + err.Error()), nil
				}
				return jsonResult(saved)
			})
		}

		server.AddTool(&mcp.Tool{
			Name:        "get_permalink_bases",
			Description: "Read the site's public URL permalink bases (category_base, tag_base, search_base, feed_base) and current version.",
			InputSchema: objectSchema(nil),
			Annotations: readonly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.SiteWide("settings") {
				return toolFailure("Reading permalink bases requires a site-wide settings grant."), nil
			}
			bases, err := s.Store.ReadPermalinkBases(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not read permalink bases."), nil
			}
			return jsonResult(bases)
		})

		if grant.CanMutatePublic() {
			server.AddTool(&mcp.Tool{
				Name:        "save_permalink_bases",
				Description: "Update the site's permalink URL bases (category_base, tag_base, search_base, feed_base) using expected_version from get_permalink_bases. Requires a site-wide settings OAuth grant.",
				InputSchema: objectSchema(map[string]any{
					"expected_version": map[string]any{"type": "integer", "minimum": 0},
					"category_base":    map[string]any{"type": "string"},
					"tag_base":         map[string]any{"type": "string"},
					"search_base":      map[string]any{"type": "string"},
					"feed_base":        map[string]any{"type": "string"},
				}, "expected_version", "category_base", "tag_base", "search_base", "feed_base"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					ExpectedVersion *int64 `json:"expected_version"`
					CategoryBase    string `json:"category_base"`
					TagBase         string `json:"tag_base"`
					SearchBase      string `json:"search_base"`
					FeedBase        string `json:"feed_base"`
				}](req.Params.Arguments, 4<<10)
				if !ok || in.ExpectedVersion == nil || *in.ExpectedVersion < 0 {
					return toolFailure("Provide expected_version >= 0 and permalink base strings."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.SiteWide("settings") || !live.CanMutatePublic() {
					return toolFailure("Changing permalink bases requires a site-wide settings OAuth grant."), nil
				}
				saved, err := s.Store.SavePermalinkBases(ctx, s.Site, *in.ExpectedVersion, storage.PermalinkBases{
					CategoryBase: in.CategoryBase, TagBase: in.TagBase, SearchBase: in.SearchBase, FeedBase: in.FeedBase,
				})
				switch {
				case errors.Is(err, storage.ErrConflict):
					return toolFailure("Permalink bases changed elsewhere. Reload get_permalink_bases first."), nil
				case err != nil:
					return toolFailure("Could not save permalink bases: " + err.Error()), nil
				}
				return jsonResult(saved)
			})
		}

		server.AddTool(&mcp.Tool{
			Name:        "get_operational_settings",
			Description: "Read live site operational settings (maintenance mode, fallback locales, trace sampling rate, client IP header, news publication name).",
			InputSchema: objectSchema(nil),
			Annotations: readonly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.SiteWide("settings") {
				return toolFailure("Reading operational settings requires a site-wide settings grant."), nil
			}
			settings, err := s.Store.ReadOperationalSettings(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not read operational settings."), nil
			}
			return jsonResult(settings)
		})
	}

	if modules.On(builtinmodules.Forms) && (grant.Has("forms") || grant.SiteWide("settings")) {
		server.AddTool(&mcp.Tool{
			Name:        "list_public_forms",
			Description: "List configured public forms (keys, titles, locales, target content type, field IDs, and enabled state).",
			InputSchema: objectSchema(nil),
			Annotations: readonly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Has("forms") && !live.SiteWide("settings")) || !s.Store.ModuleOn(ctx, builtinmodules.Forms) {
				return toolFailure("Listing public forms requires forms or settings capability."), nil
			}
			items, err := s.Store.ListSiteForms(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not list public forms."), nil
			}
			return jsonResult(map[string]any{"items": items})
		})
	}

	if modules.On(builtinmodules.Forms) && (grant.SiteWide("forms") || grant.SiteWide("settings")) && grant.CanMutatePublic() {
		server.AddTool(&mcp.Tool{
			Name:        "save_public_form",
			Description: "Create (expected_version=0) or update a public form definition (title, locale, backing type_id, field_ids, enabled, optional notification sender/recipient). Requires site-wide forms or settings OAuth grant.",
			InputSchema: objectSchema(map[string]any{
				"key":              map[string]any{"type": "string"},
				"expected_version": map[string]any{"type": "integer", "minimum": 0},
				"title":            map[string]any{"type": "string"},
				"locale":           map[string]any{"type": "string"},
				"type_id":          map[string]any{"type": "string", "format": "uuid"},
				"field_ids":        map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}},
				"enabled":          map[string]any{"type": "boolean"},
				"notify_from":      map[string]any{"type": "string"},
				"notify_to":        map[string]any{"type": "string"},
			}, "key", "expected_version", "title", "locale", "type_id", "field_ids", "enabled"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Key             string      `json:"key"`
				ExpectedVersion int64       `json:"expected_version"`
				Title           string      `json:"title"`
				Locale          string      `json:"locale"`
				TypeID          uuid.UUID   `json:"type_id"`
				FieldIDs        []uuid.UUID `json:"field_ids"`
				Enabled         bool        `json:"enabled"`
				NotifyFrom      string      `json:"notify_from"`
				NotifyTo        string      `json:"notify_to"`
			}](req.Params.Arguments, 32<<10)
			if !ok || in.Key == "" || in.ExpectedVersion < 0 || in.TypeID == uuid.Nil {
				return toolFailure("Invalid public form definition."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.SiteWide("forms") && !live.SiteWide("settings")) || !live.CanMutatePublic() || !s.Store.ModuleOn(ctx, builtinmodules.Forms) {
				return toolFailure("Saving public forms requires a site-wide forms or settings OAuth grant."), nil
			}
			def := storage.FormDefinition{
				Key: in.Key, Title: in.Title, Locale: in.Locale, TypeID: in.TypeID, FieldIDs: in.FieldIDs,
				Enabled: in.Enabled, NotifyFrom: in.NotifyFrom, NotifyTo: in.NotifyTo,
			}
			version, err := s.Store.SaveForm(ctx, s.Site, in.ExpectedVersion, def)
			if err != nil {
				return toolFailure("Could not save public form: " + err.Error()), nil
			}
			return jsonResult(storage.SiteFormSummary{Key: in.Key, Version: version, Definition: def})
		})

		server.AddTool(&mcp.Tool{
			Name:        "delete_public_form",
			Description: "Delete a public form definition by key. Requires site-wide forms or settings OAuth grant.",
			InputSchema: objectSchema(map[string]any{
				"key": map[string]any{"type": "string"},
			}, "key"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Key string `json:"key"`
			}](req.Params.Arguments, 1024)
			if !ok || in.Key == "" {
				return toolFailure("Provide key."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.SiteWide("forms") && !live.SiteWide("settings")) || !live.CanMutatePublic() || !s.Store.ModuleOn(ctx, builtinmodules.Forms) {
				return toolFailure("Deleting public forms requires a site-wide forms or settings OAuth grant."), nil
			}
			if err := s.Store.DeletePublicForm(ctx, s.Site, in.Key); err != nil {
				return toolFailure("Could not delete public form."), nil
			}
			return jsonResult(map[string]any{"deleted": true, "key": in.Key})
		})
	}
}
