package remotemcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

func (s *Server) gardenPlace(gardenID uuid.UUID) storage.Place {
	if gardenID != uuid.Nil {
		return storage.PlaceIn(gardenID)
	}
	if s.HostID != uuid.Nil {
		return storage.PlaceIn(s.HostID)
	}
	return storage.WholeSite
}

func (s *Server) resolveGarden(ctx context.Context, raw string) (uuid.UUID, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return s.HostID, nil
	}
	if id, err := uuid.Parse(key); err == nil && id != uuid.Nil {
		g, err := s.Store.Garden(ctx, s.Site, id)
		if err != nil {
			return uuid.Nil, err
		}
		return g.GardenID, nil
	}
	g, err := s.Store.GardenByKey(ctx, s.Site, key)
	if err != nil {
		return uuid.Nil, err
	}
	return g.GardenID, nil
}

func (s *Server) canAccessMediaVersion(ctx context.Context, acc storage.Access, versionID uuid.UUID, allowShared bool) bool {
	if acc.MediaIn(storage.WholeSite) {
		return true
	}
	if !acc.AnyMedia() {
		return false
	}
	fileGarden, shared, err := s.Store.MediaVersionGarden(ctx, s.Site, versionID)
	if err != nil {
		return false
	}
	return acc.MediaIn(storage.PlaceIn(fileGarden)) || (allowShared && shared)
}

// registerMediaWorkflowTools closes the media library workflow dead-ends:
// sharing uploaded files with editors, preparing public featured/inline
// renditions, inspecting where a media version is referenced, and checking
// expiring media rights.
func (s *Server) registerMediaWorkflowTools(server toolRegistrar, c caller, grant callerGrant) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}

	if grant.Access.AnyMedia() && s.PrivateFilesDir != "" && !grant.PersonalKey {
		maxChunk := s.limits().MCPMaxReadChunkBytes()
		server.AddTool(&mcp.Tool{
			Name:        "read_media_file",
			Description: "Inspect or download a media or package version_id. For raster images (JPEG, PNG, GIF, WebP) with omitted offset/limit and format=auto (default) or format=image, returns an MCP image preview (downscaled JPEG up to 1024px, EXIF stripped) alongside JSON metadata. For other files, format=bytes, or explicit offset/limit, returns chunked raw bytes (decode each data_base64 chunk separately and continue at next_offset until eof).",
			InputSchema: objectSchema(map[string]any{
				"version_id": map[string]any{"type": "string", "format": "uuid"},
				"format":     map[string]any{"type": "string", "enum": []string{"auto", "image", "bytes"}, "default": "auto", "description": "auto returns an MCP image block for raster images when offset and limit are omitted; image requires an image preview; bytes always returns raw base64 chunks."},
				"offset":     map[string]any{"type": "integer", "minimum": 0, "default": 0},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": maxChunk, "default": 32768},
			}, "version_id"), Annotations: readonly,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			liveLimits := s.limits()
			liveMaxChunk := liveLimits.MCPMaxReadChunkBytes()
			in, ok := decodeTool[struct {
				VersionID uuid.UUID `json:"version_id"`
				Format    string    `json:"format"`
				Offset    *int64    `json:"offset"`
				Limit     *int      `json:"limit"`
			}](req.Params.Arguments, 1024)
			if !ok || in.VersionID == uuid.Nil || (in.Offset != nil && *in.Offset < 0) || (in.Limit != nil && (*in.Limit < 1 || *in.Limit > liveMaxChunk)) || (in.Format != "" && in.Format != "auto" && in.Format != "image" && in.Format != "bytes") {
				return toolFailure(fmt.Sprintf("Provide version_id, optional format (auto, image, bytes), a non-negative offset and a limit of 1 to %d bytes.", liveMaxChunk)), nil
			}
			if in.Format == "image" && (in.Offset != nil || in.Limit != nil) {
				return toolFailure("format=image cannot be combined with offset or limit. Omit them to inspect the image, or use format=bytes for chunked downloads."), nil
			}
			live, err := s.readCallerGrant(ctx, c)
			if err != nil || c.personalKey() || !s.canAccessMediaVersion(ctx, live.Access, in.VersionID, true) {
				return toolFailure("Reading original files requires a media OAuth grant covering this file's garden."), nil
			}
			version, err := s.Store.PrivateFileBlob(ctx, s.Site, in.VersionID)
			if err != nil {
				return toolFailure("Media version not found."), nil
			}
			wantImage := in.Format == "image" || (in.Format != "bytes" && in.Offset == nil && in.Limit == nil && downloads.IsRasterImageType(version.ContentType))
			if wantImage {
				if !downloads.IsRasterImageType(version.ContentType) {
					return toolFailure("Image inspection requires a JPEG, PNG, GIF or WebP file. Use format=bytes to download raw bytes."), nil
				}
				preview, width, height, imgErr := downloads.RenderInspectionJPEGWithLimits(ctx, s.PrivateFilesDir, version, downloads.InspectionMaxEdge, liveLimits)
				if imgErr == nil {
					if liveNow, err := s.readCallerGrant(ctx, c); err != nil || c.personalKey() || !s.canAccessMediaVersion(ctx, liveNow.Access, in.VersionID, true) {
						return toolFailure("Reading original files requires a media OAuth grant covering this file's garden."), nil
					}
					meta, err := json.Marshal(map[string]any{
						"version_id":     version.ID,
						"sha256":         version.Checksum,
						"bytes":          version.Size,
						"detected_type":  version.ContentType,
						"preview_type":   "image/jpeg",
						"preview_width":  width,
						"preview_height": height,
						"preview_bytes":  len(preview),
					})
					if err != nil {
						return toolFailure("The result could not be encoded."), nil
					}
					return &mcp.CallToolResult{
						Content: []mcp.Content{
							&mcp.ImageContent{Data: preview, MIMEType: "image/jpeg"},
							&mcp.TextContent{Text: string(meta)},
						},
						StructuredContent: json.RawMessage(meta),
					}, nil
				}
				if errors.Is(imgErr, downloads.ErrFeaturedImageFormat) {
					if in.Format == "image" {
						return toolFailure(fmt.Sprintf("This file could not be decoded as a JPEG, PNG, GIF or WebP image (max %d megapixels). Use format=bytes to download raw bytes.", liveLimits.MaxImageMegapixels)), nil
					}
					// In auto mode, fall through to raw chunked bytes if a raster-typed blob exceeds decode limits.
				} else {
					return toolFailure("Could not read the original file from local storage."), nil
				}
			}
			var offset int64
			if in.Offset != nil {
				offset = *in.Offset
			}
			if offset >= version.Size {
				return toolFailure("The offset is past the last byte of this version."), nil
			}
			limit := 32768
			if in.Limit != nil {
				limit = *in.Limit
			}
			data := make([]byte, min(int64(limit), version.Size-offset))
			if err := downloads.ReadBlobAt(s.PrivateFilesDir, version, offset, data); err != nil {
				return toolFailure("Could not read the original file from local storage."), nil
			}
			next := offset + int64(len(data))
			return jsonResult(map[string]any{"version_id": version.ID, "sha256": version.Checksum, "bytes": version.Size, "detected_type": version.ContentType, "offset": offset, "next_offset": next, "eof": next == version.Size, "data_base64": base64.StdEncoding.EncodeToString(data)})
		})
	}

	if grant.Access.AnyMedia() && grant.CanMutatePublic() {
		server.AddTool(&mcp.Tool{
			Name:        "set_media_editorial",
			Description: "Share a media version with editors (editorial=true) so it can be picked for drafts, or return it to private (editorial=false). Requires a media grant covering the file's garden.",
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
			if err != nil || !live.CanMutatePublic() {
				return toolFailure("Changing media sharing requires a media OAuth grant covering this file's garden."), nil
			}
			if err := s.Store.AuthorizeMediaVersionChange(ctx, s.Site, in.VersionID, live.ActorID, live.Access); err != nil {
				if errors.Is(err, storage.ErrNotFound) {
					return toolFailure("Media version not found."), nil
				}
				return toolFailure("Changing media sharing requires an unrestricted media grant for this file's garden, or it must be your own upload unused outside your access limits."), nil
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
			if grant.Access.AnyPlace(storage.CapMedia) {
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
						if err != nil || !live.CanMutatePublic() {
							return toolFailure("Managing public image renditions requires an unrestricted media OAuth grant covering this file's garden."), nil
						}
						kind := "featured"
						if inline {
							kind = "inline"
						}
						if err := s.Store.AuthorizeMediaPublicRenditionAs(ctx, s.Site, in.VersionID, live.ActorID, live.Access, kind, *in.Enabled); err != nil {
							if errors.Is(err, storage.ErrNotFound) {
								return toolFailure("Media version not found."), nil
							}
							if !*in.Enabled {
								return toolFailure("Withdrawing a public image rendition requires an unrestricted media grant for its garden, and publishing rights when a live page shows it."), nil
							}
							return toolFailure("Approving a public image rendition requires an unrestricted media grant for its garden, or it must be your own upload unused outside your access limits."), nil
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
								return toolFailure(fmt.Sprintf("Inline images require a decodable JPEG, PNG, GIF or WebP of at most %d megapixels, or an SVG.", s.limits().MaxImageMegapixels)), nil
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
			}
			s.registerVideoTools(server, c, grant)
		}
	}

	if grant.Access.Anywhere(storage.CapReadDraft) {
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
			if err != nil || !live.Access.Anywhere(storage.CapReadDraft) {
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
			summaries, err := s.Store.EditorialMediaSummaries(ctx, s.Site, []uuid.UUID{in.VersionID}, s.canAccessMediaVersion(ctx, live.Access, in.VersionID, true))
			if err != nil || len(summaries) != 1 {
				return toolFailure("Media version not found or not accessible."), nil
			}
			items, err := s.Store.ReferenceUsage(ctx, storage.ReferenceUsageQuery{
				Scope: live.EditorialScope(s.Site, storage.CapReadDraft), Kind: "media", Stage: stage, TargetID: in.VersionID, After: after, Limit: limit + 1,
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

	if grant.Access.Place(storage.CapMedia, storage.WholeSite) {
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
			if err != nil || !live.Access.Place(storage.CapMedia, storage.WholeSite) {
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
