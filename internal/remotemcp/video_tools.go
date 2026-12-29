package remotemcp

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/mp4"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// registerVideoTools adds the steps between uploading an MP4 and selecting it
// in a video field: the poster and subtitles, and public playback.
func (s *Server) registerVideoTools(server toolRegistrar, c caller, grant callerGrant) {
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: new(false)}
	id := map[string]any{"type": "string", "format": "uuid"}
	allowedRead := func(ctx context.Context, versionID uuid.UUID) bool {
		live, err := s.readCallerGrant(ctx, c)
		return err == nil && live.CanMutatePublic() && s.canAccessMediaVersion(ctx, live.Access, versionID, true)
	}
	const denied = "Managing public videos requires an unrestricted media OAuth grant covering this file's garden."

	if grant.Access.AnyPlace(storage.CapMedia) {
		server.AddTool(&mcp.Tool{
			Name: "set_public_video",
			Description: "Allow (enabled=true) or withdraw (enabled=false) public playback of a media version's original MP4. It must be a progressive MP4 with H.264 video and AAC audio. " +
				"Published articles play it where a public field with reference_editor video selects the version.",
			InputSchema: objectSchema(map[string]any{
				"version_id": id,
				"enabled":    map[string]any{"type": "boolean", "description": "true to let visitors play and download the original file; false to withdraw it at once."},
			}, "version_id", "enabled"),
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
				return toolFailure(denied), nil
			}
			if err := s.Store.AuthorizeMediaPublicRendition(ctx, s.Site, in.VersionID, live.Access, "video", *in.Enabled); err != nil {
				if errors.Is(err, storage.ErrNotFound) {
					return toolFailure("Media version not found."), nil
				}
				if !*in.Enabled {
					return toolFailure("Withdrawing public video playback requires an unrestricted media grant for its garden, and publishing rights when a live page shows it."), nil
				}
				return toolFailure(denied), nil
			}
			if !*in.Enabled {
				if err := s.Store.SetPublicVideo(ctx, s.Site, in.VersionID, nil); err != nil {
					return videoToolFailure(err), nil
				}
				return jsonResult(map[string]any{"version_id": in.VersionID, "public_video": false})
			}
			video, err := downloads.PreparePublicVideo(ctx, s.PrivateFilesDir, s.Store, s.Site, in.VersionID)
			if err != nil {
				return videoToolFailure(err), nil
			}
			return jsonResult(map[string]any{"version_id": in.VersionID, "public_video": true,
				"width": video.Width, "height": video.Height, "duration_ms": video.DurationMS})
		})
	}

	server.AddTool(&mcp.Tool{
		Name:        "get_video_companions",
		Description: "Read the poster image and the subtitle files shown with an MP4 media version.",
		InputSchema: objectSchema(map[string]any{"version_id": id}, "version_id"),
		Annotations: readonly,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in, ok := decodeTool[struct {
			VersionID uuid.UUID `json:"version_id"`
		}](req.Params.Arguments, 1024)
		if !ok || in.VersionID == uuid.Nil {
			return toolFailure("Provide a valid version_id."), nil
		}
		if !allowedRead(ctx, in.VersionID) {
			return toolFailure(denied), nil
		}
		companions, err := s.Store.VideoCompanions(ctx, s.Site, in.VersionID)
		if err != nil {
			return videoToolFailure(err), nil
		}
		return jsonResult(companions)
	})

	server.AddTool(&mcp.Tool{
		Name: "set_video_companions",
		Description: "Replace the poster image and the subtitle files shown with an MP4 media version, wherever it plays. " +
			"The poster must be an image with an approved inline rendition (set_inline_rendition); subtitles are uploaded WebVTT files, one per language and track kind.",
		InputSchema: objectSchema(map[string]any{
			"version_id":        id,
			"revision":          map[string]any{"type": "string", "description": "Revision from get_video_companions to prevent overwriting another change."},
			"poster_version_id": map[string]any{"type": []string{"string", "null"}, "format": "uuid", "description": "Omit or null for no poster."},
			"subtitles": map[string]any{"type": "array", "maxItems": storage.MaxVideoSubtitles, "description": "The complete list; an empty list removes all subtitles.",
				"items": objectSchema(map[string]any{
					"version_id": id,
					"kind":       map[string]any{"type": "string", "enum": []string{"subtitles", "captions"}, "default": "subtitles"},
					"locale":     map[string]any{"type": "string", "maxLength": 35, "description": "BCP 47 language of the text, for example uk."},
					"label":      map[string]any{"type": "string", "maxLength": storage.MaxVideoLabel, "description": "Name in the player's menu."},
				}, "version_id", "locale", "label")},
		}, "version_id", "subtitles"),
		Annotations: write,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in, ok := decodeTool[struct {
			VersionID       uuid.UUID                 `json:"version_id"`
			Revision        string                    `json:"revision"`
			PosterVersionID *uuid.UUID                `json:"poster_version_id"`
			Subtitles       *[]storage.VideoSubtitles `json:"subtitles"`
		}](req.Params.Arguments, 32<<10)
		if !ok || in.VersionID == uuid.Nil || in.Subtitles == nil {
			return toolFailure("Provide version_id and the complete subtitles list (it may be empty)."), nil
		}
		live, err := s.readCallerGrant(ctx, c)
		if err != nil || !live.CanMutatePublic() {
			return toolFailure(denied), nil
		}
		if err := s.Store.AuthorizeMediaVersionChange(ctx, s.Site, in.VersionID, live.ActorID, live.Access); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return toolFailure("Media version not found."), nil
			}
			return toolFailure("Updating video companions requires an unrestricted media grant for this file's garden, or it must be your own upload unused outside your access limits."), nil
		}
		proposed := storage.VideoCompanions{Revision: in.Revision, PosterVersionID: in.PosterVersionID, Subtitles: *in.Subtitles}
		if err := s.Store.AuthorizeVideoCompanionsChange(ctx, s.Site, in.VersionID, live.ActorID, proposed, live.Access); errors.Is(err, storage.ErrForbidden) {
			return toolFailure("Changing video companions requires access to the companion files in this garden, and publishing rights on every live page showing this video."), nil
		} else if err != nil {
			return videoToolFailure(err), nil
		}
		companions, err := downloads.SaveVideoCompanions(ctx, s.PrivateFilesDir, s.Store, s.Site, in.VersionID, proposed)
		if err != nil {
			return videoToolFailure(err), nil
		}
		return jsonResult(companions)
	})
}

func videoToolFailure(err error) *mcp.CallToolResult {
	switch {
	case errors.Is(err, mp4.ErrUnsupported):
		return toolFailure(err.Error() + ".")
	case errors.Is(err, storage.ErrConflict):
		return toolFailure("The poster or subtitles changed. Read get_video_companions again before saving.")
	case errors.Is(err, storage.ErrVideoPoster):
		return toolFailure("The poster must be an image with an approved inline rendition. Call set_inline_rendition first.")
	case errors.Is(err, storage.ErrVideoSubtitles):
		return toolFailure("Subtitles must be UTF-8 WebVTT (.vtt) files of at most 2 MiB with at least one timed cue.")
	case errors.Is(err, storage.ErrNotFound):
		return toolFailure("Media version not found.")
	case errors.Is(err, storage.ErrInvalid):
		return toolFailure("The version must be an MP4, with one subtitle file and a label of at most 100 characters per language and track kind.")
	}
	return toolFailure("Could not update the video.")
}
