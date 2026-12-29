package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// New fields can omit IDs. Preserve every supplied ID, including those used
// by child fields, conditional rules and existing values.
func assignFieldIDs(fields []storage.FieldDefinition) error {
	for i := range fields {
		if fields[i].ID == uuid.Nil {
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			fields[i].ID = id
		}
	}
	return nil
}

func fieldDefinitionSchema() map[string]any {
	return map[string]any{
		"type": "object", "required": []string{"key", "kind"},
		"properties": map[string]any{
			"id":     map[string]any{"type": "string", "format": "uuid"},
			"key":    map[string]any{"type": "string"},
			"label":  map[string]any{"type": "string"},
			"kind":   map[string]any{"type": "string", "description": "For example text, integer, boolean, date, reference, container."},
			"public": map[string]any{"type": "boolean"},
			"group":  map[string]any{"type": "string", "description": "Key in groups for a top-level field."},
		},
	}
}

func typeDefinitionSchema() map[string]any {
	return map[string]any{
		"type":        "object",
		"description": "Complete definition. Preserve IDs from export_schema.envelope.definition when editing. New fields may omit id and can set required to true. Supply explicit UUIDs for parents referenced by parent_id.",
		"properties": map[string]any{
			"namespace": map[string]any{"type": "string"},
			"key":       map[string]any{"type": "string"},
			"label":     map[string]any{"type": "string"},
			"fields":    map[string]any{"type": []string{"array", "null"}, "items": fieldDefinitionSchema()},
			"groups":    map[string]any{"type": "array", "items": map[string]any{"type": "object", "description": "A field group with key and title."}},
		},
	}
}

const invalidVisualDesign = "Invalid visual design settings, localized part copy, or menu placement."

const typeExists = "A content type already uses that ID or namespace and key."

// newTypeDefinition binds a submitted definition to this site and gives it the
// IDs that it leaves out.
func (s *Server) newTypeDefinition(def storage.TypeDefinition) (storage.TypeDefinition, error) {
	if def.SiteID != uuid.Nil && def.SiteID != s.Site {
		return def, errors.New("definition.site_id does not match this site.")
	}
	def.SiteID = s.Site
	if err := assignFieldIDs(def.Fields); err != nil {
		return def, errors.New("Could not allocate field IDs.")
	}
	if def.TypeID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return def, errors.New("Could not allocate content type ID.")
		}
		def.TypeID = id
	}
	return def, nil
}

func (s *Server) runCreateContentType(ctx context.Context, raw []byte) (*mcp.CallToolResult, error) {
	in, ok := decodeTool[struct {
		Definition *storage.TypeDefinition `json:"definition"`
	}](raw, storage.MaxSchemaTransferBytes)
	if !ok || in.Definition == nil {
		return toolFailure("Provide a valid content type definition object."), nil
	}
	def, err := s.newTypeDefinition(*in.Definition)
	if err != nil {
		return toolFailure(err.Error()), nil
	}
	if err := s.Store.CreateType(ctx, def); err != nil {
		if errors.Is(err, storage.ErrConflict) {
			return toolFailure(typeExists), nil
		}
		return toolFailure("Could not create content type: " + err.Error()), nil
	}
	return jsonResult(storage.TypeSchemaStatus{Version: 1, Definition: def})
}

func (s *Server) runUpdateContentTypeSchema(ctx context.Context, raw []byte) (*mcp.CallToolResult, error) {
	in, ok := decodeTool[struct {
		TypeID          uuid.UUID               `json:"type_id"`
		ExpectedVersion int64                   `json:"expected_version"`
		Definition      *storage.TypeDefinition `json:"definition"`
	}](raw, storage.MaxSchemaTransferBytes)
	if !ok || in.TypeID == uuid.Nil || in.ExpectedVersion < 1 || in.Definition == nil {
		return toolFailure("Provide type_id, expected_version >= 1, and definition."), nil
	}
	def := *in.Definition
	def.SiteID = s.Site
	if err := assignFieldIDs(def.Fields); err != nil {
		return toolFailure("Could not allocate field IDs."), nil
	}
	def.TypeID = in.TypeID
	version, err := s.Store.UpdateTypeSchema(ctx, def, in.ExpectedVersion)
	switch {
	case errors.Is(err, storage.ErrConflict):
		return toolFailure("The content type schema changed. Reload export_schema before saving again."), nil
	case err != nil:
		return toolFailure("Could not update content type schema: " + err.Error()), nil
	}
	return jsonResult(map[string]any{"version": version, "etag": strongDraftTag(version), "definition": def})
}

func (s *Server) runSaveSiteDesign(ctx context.Context, raw []byte, receiptOnly bool) (*mcp.CallToolResult, error) {
	if s.Themes == nil {
		return toolFailure("Managed theme releases are unavailable on this site."), nil
	}
	in, ok := decodeTool[struct {
		Design *themes.VisualDesign `json:"design"`
	}](raw, 16<<10)
	if !ok || in.Design == nil {
		return toolFailure("Provide a design object."), nil
	}
	release, err := s.Themes.InstallVisual(s.Site, *in.Design)
	if errors.Is(err, themes.ErrInvalidVisualDesign) {
		return toolFailure(invalidVisualDesign), nil
	}
	if err != nil {
		return toolFailure("Could not save site design."), nil
	}
	design, err := s.Themes.VisualDesign(s.Site, release.Reference)
	if err != nil {
		return toolFailure("Saved design could not be read back."), nil
	}
	if receiptOnly {
		// Keep the release address intact in the 512-byte approval outcome.
		return jsonResult(map[string]any{"release": release.Reference})
	}
	return jsonResult(map[string]any{"design": design, "release": release.Reference})
}

// registerSchemaAndDesignTools exposes content-type schema authoring and
// theme/visual site design inspection and saving. High-impact mutations route
// through the desk Approval Inbox when direct execution is disabled.
func (s *Server) registerSchemaAndDesignTools(server toolRegistrar, c caller, grant callerGrant, direct bool) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}
	writePublic := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(true)}

	if grant.Access.Site(storage.CapSettings) {
		server.AddTool(&mcp.Tool{
			Name:        "export_schema",
			Description: "Export a content type's complete Pressprout schema definition envelope and current strong ETag. Requires a site-wide settings grant.",
			InputSchema: objectSchema(map[string]any{
				"type_id": map[string]any{"type": "string", "format": "uuid"},
			}, "type_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				TypeID uuid.UUID `json:"type_id"`
			}](req.Params.Arguments, 1024)
			if !ok || in.TypeID == uuid.Nil {
				return toolFailure("Provide type_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapSettings) {
				return toolFailure("Exporting schemas requires a site-wide settings grant."), nil
			}
			current, err := s.Store.TypeSchemaStatus(ctx, s.Site, in.TypeID)
			if err != nil {
				return toolFailure("Content type not found."), nil
			}
			return jsonResult(map[string]any{
				"version":  current.Version,
				"etag":     strongDraftTag(current.Version),
				"envelope": storage.NewSchemaEnvelope(current),
			})
		})

		if grant.CanMutatePublic() {
			createDesc := "Create a new content type and field schema. Requires a site-wide settings OAuth grant."
			if !direct {
				createDesc = "Ask to create a new content type: queues a pending request in the desk approval inbox for an operator to approve. Returns request_id; poll get_approval_request."
			}
			server.AddTool(&mcp.Tool{
				Name:        "create_content_type",
				Description: createDesc,
				InputSchema: objectSchema(map[string]any{
					"definition": typeDefinitionSchema(),
				}, "definition"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Creating content types requires a site-wide settings OAuth grant."), nil
				}
				if !live.Direct {
					return s.requestSiteApproval(ctx, c, "createContentType", req.Params.Arguments)
				}
				return s.runCreateContentType(ctx, req.Params.Arguments)
			})

			updateDesc := "Update an existing content type's schema definition using its current expected_version. Requires a site-wide settings OAuth grant."
			if !direct {
				updateDesc = "Ask to update a content type schema: queues a pending request in the desk approval inbox for an operator to approve. Returns request_id; poll get_approval_request."
			}
			server.AddTool(&mcp.Tool{
				Name:        "update_content_type_schema",
				Description: updateDesc,
				InputSchema: objectSchema(map[string]any{
					"type_id":          map[string]any{"type": "string", "format": "uuid"},
					"expected_version": map[string]any{"type": "integer", "minimum": 1},
					"definition":       typeDefinitionSchema(),
				}, "type_id", "expected_version", "definition"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Updating content type schemas requires a site-wide settings OAuth grant."), nil
				}
				if !live.Direct {
					return s.requestSiteApproval(ctx, c, "updateContentTypeSchema", req.Params.Arguments)
				}
				return s.runUpdateContentTypeSchema(ctx, req.Params.Arguments)
			})

			server.AddTool(&mcp.Tool{
				Name:        "set_type_settings",
				Description: "Update a content type's desk presentation settings (labels, archive slug, editor features) using its current expected_version. Requires a site-wide settings OAuth grant.",
				InputSchema: objectSchema(map[string]any{
					"type_id":          map[string]any{"type": "string", "format": "uuid"},
					"expected_version": map[string]any{"type": "integer", "minimum": 0},
					"settings":         map[string]any{"type": "object", "description": "Pressprout TypeSettings object (read current via getTypeSettings)."},
				}, "type_id", "expected_version", "settings"),
				Annotations: write,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				in, ok := decodeTool[struct {
					TypeID          uuid.UUID             `json:"type_id"`
					ExpectedVersion int64                 `json:"expected_version"`
					Settings        *storage.TypeSettings `json:"settings"`
				}](req.Params.Arguments, 16<<10)
				if !ok || in.TypeID == uuid.Nil || in.ExpectedVersion < 0 || in.Settings == nil {
					return toolFailure("Provide type_id, expected_version >= 0, and settings."), nil
				}
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapSettings) || !live.CanMutatePublic() {
					return toolFailure("Updating content type settings requires a site-wide settings OAuth grant."), nil
				}
				if err := storage.ValidateTypeSettings(*in.Settings); err != nil {
					return toolFailure(strings.TrimPrefix(err.Error(), storage.ErrInvalid.Error()+": ")), nil
				}
				status, err := s.Store.SaveTypeSettings(ctx, s.Site, in.TypeID, in.ExpectedVersion, *in.Settings)
				switch {
				case errors.Is(err, storage.ErrConflict):
					return toolFailure("These type settings changed. Reload them with getTypeSettings first."), nil
				case errors.Is(err, storage.ErrInvalid):
					return toolFailure(strings.TrimPrefix(err.Error(), storage.ErrInvalid.Error()+": ")), nil
				case err != nil:
					return toolFailure("Could not save content type settings."), nil
				}
				return jsonResult(map[string]any{"status": status, "etag": strongDraftTag(status.Version)})
			})
		}
	}

	if (grant.Access.Anywhere(storage.CapReadDraft) || grant.Access.Site(storage.CapThemes)) && s.Themes != nil {
		server.AddTool(&mcp.Tool{
			Name:        "list_theme_releases",
			Description: "List installed managed theme releases available to this site.",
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
				in.Limit = 20
			}
			if in.Limit < 1 || in.Limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Access.Anywhere(storage.CapReadDraft) && !live.Access.Site(storage.CapThemes)) {
				return toolFailure("Listing theme releases requires editorial or themes access."), nil
			}
			items, next, err := s.Themes.ListForSite(ctx, s.Site, in.After, in.Limit)
			if err != nil {
				return toolFailure("Could not list theme releases."), nil
			}
			if items == nil {
				items = []themes.Reference{}
			}
			return jsonResult(map[string]any{"items": items, "next": next})
		})
	}

	if grant.Access.Site(storage.CapThemes) || grant.Access.Site(storage.CapSettings) {
		server.AddTool(&mcp.Tool{
			Name:        "get_theme_selection",
			Description: "Read the site's active theme selection, previous release, and generation.",
			InputSchema: objectSchema(nil),
			Annotations: readonly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || (!live.Access.Site(storage.CapThemes) && !live.Access.Site(storage.CapSettings)) {
				return toolFailure("Reading theme selection requires a site-wide themes or settings grant."), nil
			}
			state, err := s.Store.ThemeStatus(ctx, s.Site)
			if err != nil {
				return toolFailure("Could not load theme selection."), nil
			}
			return jsonResult(state)
		})
	}

	if grant.Access.Site(storage.CapThemes) && s.Themes != nil {
		server.AddTool(&mcp.Tool{
			Name:        "get_site_design",
			Description: "Read the site's current Visual Site Design (colors, typography, header/footer parts, template block order, and active release reference).",
			InputSchema: objectSchema(map[string]any{
				"id":      map[string]any{"type": "string", "description": "Optional specific visual theme release ID."},
				"version": map[string]any{"type": "string", "description": "Optional specific release version (requires id and digest)."},
				"digest":  map[string]any{"type": "string", "description": "Optional specific release digest (requires id and version)."},
			}),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				ID      string `json:"id"`
				Version string `json:"version"`
				Digest  string `json:"digest"`
			}](req.Params.Arguments, 2048)
			if !ok {
				in = struct {
					ID      string `json:"id"`
					Version string `json:"version"`
					Digest  string `json:"digest"`
				}{}
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.Access.Site(storage.CapThemes) {
				return toolFailure("Reading visual site design requires a site-wide themes grant."), nil
			}
			var ref *themes.Reference
			if in.ID != "" || in.Version != "" || in.Digest != "" {
				if in.ID == "" || in.Version == "" || in.Digest == "" {
					return toolFailure("Supply id, version, and digest together, or omit all three for the active design."), nil
				}
				ref = &themes.Reference{ID: in.ID, Version: in.Version, Digest: in.Digest}
			} else {
				state, err := s.Store.ThemeStatus(ctx, s.Site)
				if err != nil {
					return toolFailure("Could not read theme status."), nil
				}
				if state.Active == nil || state.Active.ID != themes.VisualThemeID(s.Site) {
					return jsonResult(map[string]any{"design": themes.DefaultVisualDesign()})
				}
				ref = state.Active
			}
			design, err := s.Themes.VisualDesign(s.Site, *ref)
			if err != nil {
				return toolFailure("Visual site design is unavailable."), nil
			}
			return jsonResult(map[string]any{"design": design, "release": ref})
		})

		if grant.CanMutatePublic() {
			saveDesc := "Install a new Visual Site Design release candidate (colors, typography, parts, template order). Requires a site-wide themes OAuth grant."
			if !direct {
				saveDesc = "Ask to save a Visual Site Design release candidate: queues a pending request in the desk approval inbox for a theme operator to approve. Returns request_id; poll get_approval_request."
			}
			server.AddTool(&mcp.Tool{
				Name:        "save_site_design",
				Description: saveDesc,
				InputSchema: objectSchema(map[string]any{
					"design": map[string]any{"type": "object", "description": "Complete Pressprout VisualDesign object (start from get_site_design)."},
				}, "design"),
				Annotations: writePublic,
			}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				live, err := s.readCallerGrant(ctx, c)
				if err != nil || !live.Access.Site(storage.CapThemes) || !live.CanMutatePublic() {
					return toolFailure("Saving visual site design requires a site-wide themes OAuth grant."), nil
				}
				if !live.Direct {
					return s.requestSiteApproval(ctx, c, "saveSiteDesign", req.Params.Arguments)
				}
				return s.runSaveSiteDesign(ctx, req.Params.Arguments, false)
			})
		}
	}
}

// validateSiteApprovalPayload ensures site-wide approval payloads are structurally
// valid JSON matching the target operation before placing them in the inbox.
func validateSiteApprovalPayload(op string, raw []byte) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	switch op {
	case "purgeCache":
		var empty struct{}
		if _, ok := decodeTool[struct{}](raw, 512); !ok {
			if string(raw) != "{}" {
				_ = empty
				return storage.ErrInvalid
			}
		}
		return nil
	case "saveSiteDesign":
		in, ok := decodeTool[struct {
			Design *themes.VisualDesign `json:"design"`
		}](raw, 16<<10)
		if !ok || in.Design == nil {
			return storage.ErrInvalid
		}
		return nil
	case "createContentType":
		in, ok := decodeTool[struct {
			Definition *storage.TypeDefinition `json:"definition"`
		}](raw, storage.MaxAgentRequestArguments)
		if !ok || in.Definition == nil {
			return storage.ErrInvalid
		}
		return nil
	case "updateContentTypeSchema":
		in, ok := decodeTool[struct {
			TypeID          uuid.UUID               `json:"type_id"`
			ExpectedVersion int64                   `json:"expected_version"`
			Definition      *storage.TypeDefinition `json:"definition"`
		}](raw, storage.MaxAgentRequestArguments)
		if !ok || in.TypeID == uuid.Nil || in.ExpectedVersion < 1 || in.Definition == nil {
			return storage.ErrInvalid
		}
		return nil
	default:
		return storage.ErrInvalid
	}
}

// trySiteRequest says what would refuse a type or design change when somebody
// approves it. It changes nothing, and approval checks everything again.
func (s *Server) trySiteRequest(ctx context.Context, op string, raw []byte) string {
	var in struct {
		TypeID          uuid.UUID               `json:"type_id"`
		ExpectedVersion int64                   `json:"expected_version"`
		Definition      *storage.TypeDefinition `json:"definition"`
		Design          *themes.VisualDesign    `json:"design"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "Invalid arguments."
	}
	var err error
	switch op {
	case "saveSiteDesign":
		if s.Themes == nil {
			return "Managed theme releases are unavailable on this site."
		}
		if in.Design.Check() != nil {
			return invalidVisualDesign
		}
	case "createContentType":
		def, defErr := s.newTypeDefinition(*in.Definition)
		if defErr != nil {
			return defErr.Error()
		}
		if err = storage.ValidateTypeDefinition(def); err != nil {
			break
		}
		conflicts, conflictErr := s.Store.TypeRegistrationConflicts(ctx, def)
		if conflictErr == nil && len(conflicts) > 0 {
			return typeExists
		}
	case "updateContentTypeSchema":
		def := *in.Definition
		def.SiteID, def.TypeID = s.Site, in.TypeID
		if assignFieldIDs(def.Fields) != nil {
			return "Could not allocate field IDs."
		}
		err = s.Store.CheckTypeSchemaUpdate(ctx, def, in.ExpectedVersion)
	}
	switch reason := storage.RefusalReason(err); {
	case reason != "":
		return reason
	case errors.Is(err, storage.ErrNotFound):
		return "The content type was not found."
	case errors.Is(err, storage.ErrInvalid), errors.Is(err, storage.ErrConflict):
		return "Invalid arguments."
	}
	// Anything else, such as a busy database, is no reason to refuse a request.
	return ""
}

func (s *Server) requestSiteApproval(ctx context.Context, c caller, op string, raw []byte) (*mcp.CallToolResult, error) {
	if c.personalKey() {
		return toolFailure("This operation is unavailable."), nil
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > storage.MaxAgentRequestArguments {
		return toolFailure("The arguments are too large for an approval request."), nil
	}
	if err := validateSiteApprovalPayload(op, raw); err != nil {
		return toolFailure("Invalid arguments."), nil
	}
	if problem := s.trySiteRequest(ctx, op, raw); problem != "" {
		return toolFailure(problem), nil
	}
	request, err := s.Store.CreateAgentRequest(ctx, c.OAuth, op, uuid.Nil, json.RawMessage(raw))
	if errors.Is(err, storage.ErrAgentInboxFull) {
		return toolFailure("Too many requests are waiting for approval. Ask a person to review the approval inbox."), nil
	}
	if err != nil {
		return toolFailure("The approval request could not be created."), nil
	}
	return jsonResult(map[string]any{
		"status":     "pending",
		"request_id": request.ID,
		"operation":  op,
		"expires_at": request.ExpiresAt,
		"message":    "A person who holds the needed capability must approve this in the desk approval inbox. Check the outcome with get_approval_request.",
	})
}
