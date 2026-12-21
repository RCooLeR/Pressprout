package remotemcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

// registerMediaWorkflowTools closes the media library workflow dead-ends:
// sharing uploaded files with editors, preparing public featured/inline
// renditions, inspecting where a media version is referenced, and checking
// expiring media rights.
func (s *Server) registerMediaWorkflowTools(server toolRegistrar, c caller, grant callerGrant) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}

	if grant.SiteWide("media") && s.PrivateFilesDir != "" && !grant.PersonalKey {
		const maxChunk = 128 << 10
		server.AddTool(&mcp.Tool{
			Name:        "read_media_file",
			Description: "Download original bytes for a media or package version_id. Decode each data_base64 chunk separately and continue at next_offset until eof. Check total bytes and sha256 against the assembled file.",
			InputSchema: objectSchema(map[string]any{
				"version_id": map[string]any{"type": "string", "format": "uuid"},
				"offset":     map[string]any{"type": "integer", "minimum": 0, "default": 0},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": maxChunk, "default": 32768},
			}, "version_id"), Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				VersionID uuid.UUID `json:"version_id"`
				Offset    int64     `json:"offset"`
				Limit     *int      `json:"limit"`
			}](req.Params.Arguments, 1024)
			if !ok || in.VersionID == uuid.Nil || in.Offset < 0 || (in.Limit != nil && (*in.Limit < 1 || *in.Limit > maxChunk)) {
				return toolFailure("Provide version_id, a non-negative offset and a limit of 1 to 131072 bytes."), nil
			}
			if _, err := s.mediaActor(ctx, c); err != nil || c.personalKey() {
				return toolFailure("Reading original files requires a site-wide media OAuth grant."), nil
			}
			version, err := s.Store.PrivateFileBlob(ctx, s.Site, in.VersionID)
			if err != nil {
				return toolFailure("Media version not found."), nil
			}
			if in.Offset >= version.Size {
				return toolFailure("The offset is past the last byte of this version."), nil
			}
			limit := 32768
			if in.Limit != nil {
				limit = *in.Limit
			}
			data := make([]byte, min(int64(limit), version.Size-in.Offset))
			if err := downloads.ReadBlobAt(s.PrivateFilesDir, version, in.Offset, data); err != nil {
				return toolFailure("Could not read the original file from local storage."), nil
			}
			next := in.Offset + int64(len(data))
			return jsonResult(map[string]any{"version_id": version.ID, "sha256": version.Checksum, "bytes": version.Size, "detected_type": version.ContentType, "offset": in.Offset, "next_offset": next, "eof": next == version.Size, "data_base64": base64.StdEncoding.EncodeToString(data)})
		})
	}

	if grant.SiteWide("media") && grant.CanMutatePublic() {
		server.AddTool(&mcp.Tool{
			Name:        "set_media_editorial",
			Description: "Share a media version with editors (editorial=true) so it can be picked for drafts, or return it to private (editorial=false). Requires a site-wide media grant.",
			InputSchema: objectSchema(map[string]any{
				"version_id": map[string]any{"type": "string", "format": "uuid"},
				"editorial":  map[string]any{"type": "boolean"},
			}, "version_id", "editorial"),
			Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				VersionID uuid.UUID `json:"version_id"`
				Editorial *bool     `json:"editorial"`
			}](req.Params.Arguments, 1024)
			if !ok || in.VersionID == uuid.Nil || in.Editorial == nil {
				return toolFailure("Provide version_id and editorial (boolean)."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.SiteWide("media") || !live.CanMutatePublic() {
				return toolFailure("Changing media sharing requires a site-wide media OAuth grant."), nil
			}
			if err := s.Store.SetMediaEditorial(ctx, s.Site, in.VersionID, *in.Editorial); err != nil {
				if errors.Is(err, storage.ErrNotFound) {
					return toolFailure("Media version not found."), nil
				}
				return toolFailure("Could not update media editorial sharing."), nil
			}
			return jsonResult(map[string]any{"version_id": in.VersionID, "editorial": *in.Editorial})
		})

		if s.PrivateFilesDir != "" {
			renditionSchema := objectSchema(map[string]any{
				"version_id": map[string]any{"type": "string", "format": "uuid"},
				"enabled":    map[string]any{"type": "boolean", "description": "true to prepare and approve the public rendition; false to withdraw it."},
			}, "version_id", "enabled")

			registerRendition := func(name, field, desc string, inline bool) {
				server.AddTool(&mcp.Tool{
					Name:        name,
					Description: desc,
					InputSchema: renditionSchema,
					Annotations: write,
				}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					in, ok := decodeTool[struct {
						VersionID uuid.UUID `json:"version_id"`
						Enabled   *bool     `json:"enabled"`
					}](req.Params.Arguments, 1024)
					if !ok || in.VersionID == uuid.Nil || in.Enabled == nil {
						return toolFailure("Provide version_id and enabled (boolean)."), nil
					}
					live, err := s.readCallerGrant(ctx, c)
					if err != nil || !live.SiteWide("media") || !live.CanMutatePublic() {
						return toolFailure("Managing public image renditions requires a site-wide media OAuth grant."), nil
					}
					if *in.Enabled {
						if inline {
							err = downloads.PrepareInlineImage(ctx, s.PrivateFilesDir, s.Store, s.Site, in.VersionID)
						} else {
							err = downloads.PrepareFeaturedImage(ctx, s.PrivateFilesDir, s.Store, s.Site, in.VersionID)
						}
					} else {
						if inline {
							err = s.Store.SetInlineRendition(ctx, s.Site, in.VersionID, nil)
						} else {
							err = s.Store.SetFeaturedRendition(ctx, s.Site, in.VersionID, nil)
						}
					}
					switch {
					case errors.Is(err, svgsanitize.ErrRejected):
						return toolFailure(err.Error() + "."), nil
					case errors.Is(err, downloads.ErrFeaturedImageFormat):
						if inline {
							return toolFailure("Inline images require a decodable JPEG, PNG, GIF or WebP of at most 24 megapixels, or an SVG."), nil
						}
						return toolFailure(downloads.ErrFeaturedImageFormat.Error()), nil
					case errors.Is(err, storage.ErrNotFound):
						return toolFailure("Media version not found."), nil
					case err != nil:
						return toolFailure("Could not update the image rendition."), nil
					}
					return jsonResult(map[string]any{"version_id": in.VersionID, field: *in.Enabled})
				})
			}

			registerRendition("set_featured_rendition", "featured_rendition",
				"Prepare and approve (enabled=true) or withdraw (enabled=false) a media version's public cover/featured rendition so articles using it as a cover can be published.", false)
			registerRendition("set_inline_rendition", "inline_rendition",
				"Prepare and approve (enabled=true) or withdraw (enabled=false) a media version's public inline image rendition so articles embedding it in body blocks can be published.", true)
			s.registerVideoTools(server, c)
		}
	}

	if grant.CanReadDraft() {
		server.AddTool(&mcp.Tool{
			Name:        "list_media_version_usage",
			Description: "List articles referencing a media version in drafts, scheduled revisions, or published pages.",
			InputSchema: objectSchema(map[string]any{
				"version_id": map[string]any{"type": "string", "format": "uuid"},
				"scope":      map[string]any{"type": "string", "enum": []string{"draft", "scheduled", "public"}},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"after":      map[string]any{"type": "string"},
			}, "version_id"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				VersionID uuid.UUID `json:"version_id"`
				Scope     string    `json:"scope"`
				Limit     int       `json:"limit"`
				After     string    `json:"after"`
			}](req.Params.Arguments, 2048)
			if !ok || in.VersionID == uuid.Nil {
				return toolFailure("Provide a valid version_id."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.CanReadDraft() {
				return toolFailure("Reading media usage requires draft access."), nil
			}
			stage := in.Scope
			if stage == "" {
				stage = "draft"
			}
			if stage != "draft" && stage != "scheduled" && stage != "public" {
				return toolFailure("scope must be draft, scheduled, or public."), nil
			}
			limit := in.Limit
			if limit == 0 {
				limit = 30
			}
			if limit < 1 || limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			after, valid := decodeUsageCursor(in.After)
			if !valid {
				return toolFailure("Invalid pagination cursor."), nil
			}
			summaries, err := s.Store.EditorialMediaSummaries(ctx, s.Site, []uuid.UUID{in.VersionID}, live.SiteWide("media"))
			if err != nil || len(summaries) != 1 {
				return toolFailure("Media version not found or not accessible."), nil
			}
			items, err := s.Store.ReferenceUsage(ctx, storage.ReferenceUsageQuery{
				Scope: live.EditorialScope(s.Site), Kind: "media", Stage: stage, TargetID: in.VersionID, After: after, Limit: limit + 1,
			})
			if err != nil {
				return toolFailure("Could not load media usage."), nil
			}
			var next string
			if len(items) > limit {
				items = items[:limit]
				next = encodeUsageCursor(items[limit-1])
			}
			return jsonResult(map[string]any{"items": items, "next": next})
		})
	}

	if grant.SiteWide("media") {
		server.AddTool(&mcp.Tool{
			Name:        "list_expiring_media_rights",
			Description: "List media license rights expiring within a UTC [from, to) RFC 3339 interval. Requires a site-wide media grant.",
			InputSchema: objectSchema(map[string]any{
				"from":      map[string]any{"type": "string", "description": "Inclusive start RFC 3339 timestamp (UTC)."},
				"to":        map[string]any{"type": "string", "description": "Exclusive end RFC 3339 timestamp (UTC)."},
				"territory": map[string]any{"type": "string", "description": "Optional ISO territory filter."},
				"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"after":     map[string]any{"type": "string"},
			}, "from", "to"),
			Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				From      string `json:"from"`
				To        string `json:"to"`
				Territory string `json:"territory"`
				Limit     int    `json:"limit"`
				After     string `json:"after"`
			}](req.Params.Arguments, 2048)
			if !ok {
				return toolFailure("Invalid tool arguments."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || !live.SiteWide("media") {
				return toolFailure("Listing expiring media rights requires a site-wide media grant."), nil
			}
			from, err1 := time.Parse(time.RFC3339Nano, in.From)
			to, err2 := time.Parse(time.RFC3339Nano, in.To)
			if err1 != nil || err2 != nil || !from.Before(to) {
				return toolFailure("Provide valid RFC 3339 from and to timestamps with from < to."), nil
			}
			limit := in.Limit
			if limit == 0 {
				limit = 50
			}
			if limit < 1 || limit > 100 {
				return toolFailure("limit must be between 1 and 100."), nil
			}
			var after *storage.MediaRightsCursor
			if in.After != "" {
				if len(in.After) > 256 {
					return toolFailure("Invalid cursor."), nil
				}
				decoded, err := base64.RawURLEncoding.DecodeString(in.After)
				if err != nil || json.Unmarshal(decoded, &after) != nil || after == nil {
					return toolFailure("Invalid cursor."), nil
				}
			}
			items, err := s.Store.ExpiringMediaRights(ctx, storage.MediaRightsRange{
				SiteID: s.Site, From: from.UTC(), To: to.UTC(), Territory: in.Territory, After: after, Limit: limit + 1,
			})
			if err != nil {
				return toolFailure("Could not load expiring media rights."), nil
			}
			var next string
			if len(items) > limit {
				items = items[:limit]
				last := items[limit-1]
				if last.ExpiresAt != nil {
					if raw, err := json.Marshal(storage.MediaRightsCursor{ExpiresAt: *last.ExpiresAt, VersionID: last.VersionID, Territory: last.Territory}); err == nil {
						next = base64.RawURLEncoding.EncodeToString(raw)
					}
				}
			}
			return jsonResult(map[string]any{"items": items, "next": next})
		})
	}
}
