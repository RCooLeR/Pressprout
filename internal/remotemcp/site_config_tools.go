package remotemcp

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/schemaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const optionEditionInputBytes = storage.MaxFieldsDocumentBytes + 4096

type publicFormInput struct {
	Key string `json:"key"`
	storage.FormEdit
}

// registerSiteConfigTools exposes site option pages, permalink bases,
// operational settings (read-only), and the visual public form builder.
func (s *Server) registerSiteConfigTools(server toolRegistrar, c caller, grant callerGrant, modules builtinmodules.Set) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}
	writePublic := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(true)}

	if grant.Access.Site(storage.CapSettings) {
		server.AddTool(&mcp.Tool{
			Name:        "list_option_pages",
			Description: "List configured site option pages (global structured site fields). Requires a site-wide settings grant.",
			InputSchema: objectSchema(map[string]any{
				"after": map[string]any{"type": "string"},
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeListTool[struct {
				After string `json:"after"`
				Limit int    `json:"limit"`
			}](req.Params.Arguments, 1024)
			if !ok {
				return toolFailure("Invalid list filters."), nil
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
			if err != nil || !live.Access.Site(storage.CapSettings) {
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
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Reading option pages requires a site-wide settings grant."), nil
			}
			edition, err := s.Store.OptionEdition(ctx, s.Site, in.Key, in.Locale)
			if err != nil {
				return toolFailure("Option page edition not found."), nil
			}
			return jsonResult(struct {
				storage.OptionPageEdition
				SchemaVersion int64 `json:"schema_version"`
			}{edition, edition.Page.Version})
		})

		if grant.CanMutatePublic() {
			server.AddTool(&mcp.Tool{
				Name: "define_field_group", Description: "Create or revise a complete options page, category, tag or user field group. Use expected_version 0 for a new group. For edits preserve IDs from getFieldGroup. For post fields use update_content_type_schema.",
				InputSchema: objectSchema(map[string]any{
					"location": map[string]any{"type": "string", "enum": []string{"options", "category", "tag", "users"}},
					"key":      map[string]any{"type": "string"}, "title": map[string]any{"type": "string"},
					"expected_version": map[string]any{"type": "integer", "minimum": 0},
					"fields":           map[string]any{"type": "array", "items": fieldDefinitionSchema()},
				}, "location", "key", "title", "fields", "expected_version"), Annotations: write,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					Location        string                    `json:"location"`
					Key             string                    `json:"key"`
					Title           string                    `json:"title"`
					Fields          []storage.FieldDefinition `json:"fields"`
					ExpectedVersion *int64                    `json:"expected_version"`
				}](req.Params.Arguments, storage.MaxFieldGroupTransferBytes)
				if !ok || in.ExpectedVersion == nil || *in.ExpectedVersion < 0 || in.Fields == nil || !schemaservice.ValidFieldGroupLocation(in.Location) || !storage.ValidOptionPageKey(in.Key) {
					return toolFailure("Provide location, key, title, a fields array and expected_version."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Defining a field group requires site-wide settings access over OAuth."), nil
				}
				if err := assignFieldIDs(in.Fields); err != nil {
					return toolFailure("Could not allocate field IDs."), nil
				}
				group, err := schemaservice.DefineFieldGroup(ctx, s.Store, s.Site, in.Location, in.Key, *in.ExpectedVersion, in.Title, in.Fields)
				if errors.Is(err, storage.ErrConflict) {
					return toolFailure("Reload getFieldGroup. Check its version and that the new definition still fits its saved values."), nil
				}
				if err != nil {
					return toolFailure("Could not define group. Check its key, title, field kinds and IDs."), nil
				}
				return jsonResult(group)
			})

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
				}](req.Params.Arguments, optionEditionInputBytes)
				if !ok || !storage.ValidOptionPageKey(in.Key) || in.Locale == "" || in.SchemaVersion < 1 || in.ExpectedVersion < 0 || in.Values == nil {
					return toolFailure("Provide key, locale, schema_version >= 1, expected_version >= 0, and values."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Saving option editions requires a site-wide settings OAuth grant."), nil
				}
				if err := fillNewFieldValues(req.Params.Arguments, in.Values); err != nil {
					return toolFailure("Provide field values with distinct sibling ordinals or omit all ordinals."), nil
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
			if err != nil || !live.Access.Site(storage.CapSettings) {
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
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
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
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Reading operational settings requires a site-wide settings grant."), nil
			}
			settings, err := s.Store.ReadOperationalSettings(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not read operational settings."), nil
			}
			return jsonResult(settings)
		})
	}

	if modules.On(builtinmodules.Forms) && (grant.Access.Anywhere(storage.CapForms) || grant.Access.Anywhere(storage.CapSettings)) {
		server.AddTool(&mcp.Tool{
			Name:        "list_public_forms",
			Description: "List up to 200 configured public forms. Pass next_cursor as after to continue.",
			InputSchema: objectSchema(map[string]any{
				"after":  map[string]any{"type": "string"},
				"garden": map[string]any{"type": "string", "description": "Optional garden key or UUID filter."},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			type cursor struct {
				After  string `json:"after"`
				Garden string `json:"garden"`
			}
			var in cursor
			if len(req.Params.Arguments) > 0 {
				var ok bool
				in, ok = decodeTool[cursor](req.Params.Arguments, 1024)
				if !ok {
					return toolFailure("Invalid form cursor."), nil
				}
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Access.Anywhere(storage.CapForms) && !live.Access.Anywhere(storage.CapSettings)) || !s.Store.ModuleOn(ctx, builtinmodules.Forms) {
				return toolFailure("Listing public forms requires forms or settings capability."), nil
			}
			scope := live.EditorialScope(s.Site, storage.CapForms, storage.CapSettings)
			if in.Garden != "" {
				gid, gErr := s.resolveGarden(ctx, in.Garden)
				if gErr != nil {
					return toolFailure("Garden not found."), nil
				}
				scope.GardenID = gid
			}
			page, err := s.Store.ListSiteForms(ctx, scope, in.After)
			if err != nil {
				if errors.Is(err, storage.ErrNotFound) {
					return toolFailure("Garden not found."), nil
				}
				return toolFailure("Could not list public forms."), nil
			}
			return jsonResult(page)
		})
	}

	if modules.On(builtinmodules.Forms) && (grant.Access.AnyPlace(storage.CapForms) || grant.Access.AnyPlace(storage.CapSettings)) && grant.CanMutatePublic() {
		canManageForm := func(acc storage.Access, gardenID uuid.UUID, allGardens bool) bool {
			if acc.Site(storage.CapSettings) || acc.Place(storage.CapForms, storage.WholeSite) {
				return true
			}
			if allGardens {
				return false
			}
			place := s.gardenPlace(gardenID)
			return acc.Place(storage.CapForms, place) || acc.Place(storage.CapSettings, place)
		}
		server.AddTool(&mcp.Tool{
			Name: "submit_public_form", Description: "Submit real responses to an enabled form, including any configured notifications. Use version from list_public_forms and field IDs as keys. Reuse the same submission_id and exact input if delivery is uncertain.",
			InputSchema: objectSchema(map[string]any{
				"key":           map[string]any{"type": "string"},
				"version":       map[string]any{"type": "integer", "minimum": 1},
				"submission_id": map[string]any{"type": "string", "format": "uuid"},
				"fields":        map[string]any{"type": "object", "maxProperties": 200, "additionalProperties": map[string]any{"type": "string"}, "description": "Map each field UUID to its string value, including numbers as strings."},
			}, "key", "version", "submission_id", "fields"), Annotations: writePublic,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Key     string               `json:"key"`
				Version int64                `json:"version"`
				ID      uuid.UUID            `json:"submission_id"`
				Fields  map[uuid.UUID]string `json:"fields"`
			}](req.Params.Arguments, 1<<20)
			if !ok || in.Version < 1 || in.ID == uuid.Nil || in.Fields == nil {
				return toolFailure("Provide key, version, submission_id and fields keyed by field UUID."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.CanMutatePublic() || !s.Store.ModuleOn(ctx, builtinmodules.Forms) {
				return toolFailure("Submitting forms requires forms or settings access over OAuth."), nil
			}
			formStatus, _, fErr := s.Store.FormStatus(ctx, s.Site, in.Key)
			if fErr != nil {
				if !live.Access.AnyPlace(storage.CapForms) && !live.Access.AnyPlace(storage.CapSettings) {
					return toolFailure("Submitting forms requires forms or settings access over OAuth."), nil
				}
				return toolFailure("Could not confirm submission. Check the enabled form, field IDs, values and existing submission before retrying."), nil
			}
			if !canManageForm(live.Access, formStatus.GardenID, formStatus.AllGardens) {
				return toolFailure("Submitting forms in this garden requires forms or settings access over OAuth."), nil
			}
			receipt, err := s.Store.SubmitForm(ctx, s.Site, in.Key, in.Version, in.ID, in.Fields)
			switch {
			case errors.Is(err, storage.ErrConflict):
				return toolFailure("The form changed or that submission ID already has different answers. Review the form and receipt."), nil
			case errors.Is(err, storage.ErrFormRateLimit):
				return toolFailure("The form is busy. Retry with the same submission ID later."), nil
			case err != nil:
				return toolFailure("Could not confirm submission. Check the enabled form, field IDs, values and existing submission before retrying."), nil
			}
			return jsonResult(receipt)
		})

		server.AddTool(&mcp.Tool{
			Name:        "save_public_form",
			Description: "Create (expected_version=0) or update a public form definition (title, locale, backing type_id, field_ids, enabled, delivery preserved unless you supply notification_action with key and version, both inline addresses, or clear_notification=true). Requires forms or settings OAuth grant covering the garden.",
			InputSchema: objectSchema(map[string]any{
				"key":                 map[string]any{"type": "string"},
				"expected_version":    map[string]any{"type": "integer", "minimum": 0},
				"garden_id":           map[string]any{"type": "string", "format": "uuid"},
				"all_gardens":         map[string]any{"type": "boolean"},
				"title":               map[string]any{"type": "string"},
				"locale":              map[string]any{"type": "string"},
				"type_id":             map[string]any{"type": "string", "format": "uuid"},
				"field_ids":           map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}},
				"enabled":             map[string]any{"type": "boolean"},
				"notify_from":         map[string]any{"type": "string"},
				"notify_to":           map[string]any{"type": "string"},
				"clear_notification":  map[string]any{"type": "boolean"},
				"notification_action": objectSchema(map[string]any{"key": map[string]any{"type": "string"}, "version": map[string]any{"type": "integer", "minimum": 1}}, "key", "version"),
			}, "key", "expected_version", "title", "locale", "type_id", "field_ids", "enabled"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[publicFormInput](req.Params.Arguments, 32<<10)
			if !ok || in.Key == "" || in.ExpectedVersion < 0 || in.TypeID == uuid.Nil {
				return toolFailure("Invalid public form definition."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.CanMutatePublic() || !s.Store.ModuleOn(ctx, builtinmodules.Forms) {
				return toolFailure("Saving public forms requires a forms or settings OAuth grant."), nil
			}
			targetGarden := in.GardenID
			if in.ExpectedVersion == 0 {
				if targetGarden == uuid.Nil && !in.AllGardens {
					capKind := storage.CapForms
					if !live.Access.AnyPlace(storage.CapForms) {
						capKind = storage.CapSettings
					}
					resolved, msg := s.resolvePlaceGarden(ctx, live.Access, capKind, uuid.Nil, "", "Saving public forms in this garden requires a forms or settings OAuth grant.")
					if msg != "" {
						return toolFailure(msg), nil
					}
					targetGarden = resolved
					in.GardenID = targetGarden
				} else if targetGarden == uuid.Nil {
					targetGarden = s.HostID
					in.GardenID = targetGarden
				}
				if !canManageForm(live.Access, targetGarden, in.AllGardens) {
					return toolFailure("Saving public forms in this garden requires a forms or settings OAuth grant."), nil
				}
			} else {
				current, _, fErr := s.Store.FormStatus(ctx, s.Site, in.Key)
				if fErr != nil {
					if !canManageForm(live.Access, targetGarden, in.AllGardens) {
						return toolFailure("Saving public forms in this garden requires a forms or settings OAuth grant."), nil
					}
					return toolFailure("Could not save public form: " + fErr.Error()), nil
				}
				if !canManageForm(live.Access, current.GardenID, current.AllGardens || in.AllGardens) {
					return toolFailure("Saving public forms in this garden requires a forms or settings OAuth grant."), nil
				}
				if targetGarden != uuid.Nil && targetGarden != current.GardenID && !canManageForm(live.Access, targetGarden, in.AllGardens) {
					return toolFailure("Moving a form requires a forms or settings OAuth grant on both gardens."), nil
				}
			}
			saved, err := s.Store.SaveFormEdit(ctx, s.Site, in.Key, in.FormEdit)
			if err != nil {
				return toolFailure("Could not save public form: " + err.Error()), nil
			}
			return jsonResult(saved)
		})

		server.AddTool(&mcp.Tool{
			Name:        "delete_public_form",
			Description: "Delete an unused public form at the version returned by list_public_forms. Requires forms or settings OAuth grant covering the garden.",
			InputSchema: objectSchema(map[string]any{
				"key":              map[string]any{"type": "string"},
				"expected_version": map[string]any{"type": "integer", "minimum": 1},
			}, "key", "expected_version"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Key             string `json:"key"`
				ExpectedVersion int64  `json:"expected_version"`
			}](req.Params.Arguments, 1024)
			if !ok || in.Key == "" || in.ExpectedVersion < 1 {
				return toolFailure("Provide key and expected_version."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.CanMutatePublic() || !s.Store.ModuleOn(ctx, builtinmodules.Forms) {
				return toolFailure("Deleting public forms requires a forms or settings OAuth grant."), nil
			}
			current, _, fErr := s.Store.FormStatus(ctx, s.Site, in.Key)
			if fErr != nil {
				if !live.Access.AnyPlace(storage.CapForms) && !live.Access.AnyPlace(storage.CapSettings) {
					return toolFailure("Deleting public forms requires a forms or settings OAuth grant."), nil
				}
				return toolFailure("Could not delete public form."), nil
			}
			if !canManageForm(live.Access, current.GardenID, current.AllGardens) {
				return toolFailure("Deleting public forms in this garden requires a forms or settings OAuth grant."), nil
			}
			if err := s.Store.DeletePublicForm(ctx, s.Site, in.Key, in.ExpectedVersion); err != nil {
				if errors.Is(err, storage.ErrConflict) {
					return toolFailure("The form changed. List forms again before deleting."), nil
				}
				if errors.Is(err, storage.ErrFormHasSubmissions) {
					return toolFailure("This form has retained submissions. Set enabled=false to stop new submissions."), nil
				}
				return toolFailure("Could not delete public form."), nil
			}
			return jsonResult(map[string]any{"deleted": true, "key": in.Key})
		})
	}
}
