package remotemcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type mediaChunk struct {
	UploadID uuid.UUID `json:"upload_id"`
	Name     string    `json:"name"`
	Total    int64     `json:"total_bytes"`
	Digest   string    `json:"sha256"`
	Offset   *int64    `json:"offset"`
	Data     string    `json:"data_base64"`
	GardenID uuid.UUID `json:"garden_id"`
	Garden   string    `json:"garden"`
}

func (s *Server) registerChunkUpload(server toolRegistrar, c caller) {
	limits := s.limits()
	maxFileBytes := limits.MaxUploadBytes()
	maxPartBytes := limits.MCPMaxUploadBytes()
	server.AddTool(&mcp.Tool{
		Name:        "upload_media_chunk",
		Description: fmt.Sprintf("Upload a local file up to %d MiB in order to a garden's media library. Choose a new upload_id UUID. Repeat it, name, total_bytes, full-file SHA-256, and optional garden_id (or garden, see list_gardens) on each call. Start at offset 0, use next_offset, and encode each part separately (up to %d MiB decoded). The final call returns complete=true and version_id.", limits.MaxUploadMiB, limits.MCPMaxUploadMiB),
		InputSchema: objectSchema(map[string]any{
			"upload_id":   map[string]any{"type": "string", "format": "uuid"},
			"name":        map[string]any{"type": "string", "maxLength": 255},
			"total_bytes": map[string]any{"type": "integer", "minimum": 1, "maximum": maxFileBytes},
			"sha256":      map[string]any{"type": "string", "pattern": "^[0-9a-fA-F]{64}$"},
			"offset":      map[string]any{"type": "integer", "minimum": 0},
			"data_base64": map[string]any{"type": "string", "contentEncoding": "base64", "maxLength": base64.StdEncoding.EncodedLen(maxPartBytes)},
			"garden_id":   map[string]any{"type": "string", "format": "uuid", "description": "Target garden UUID (use list_gardens). Optional when your account covers all gardens or a single garden."},
			"garden":      map[string]any{"type": "string", "description": "Optional target garden key or UUID (alternative to garden_id)."},
		}, "upload_id", "name", "total_bytes", "sha256", "offset", "data_base64"),
		Annotations: &mcp.ToolAnnotations{OpenWorldHint: new(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		liveLimits := s.limits()
		liveMaxFile := liveLimits.MaxUploadBytes()
		liveMaxPart := liveLimits.MCPMaxUploadBytes()
		in, ok := decodeTool[mediaChunk](req.Params.Arguments, base64.StdEncoding.EncodedLen(liveMaxPart)+4096)
		if ok && in.Total == 0 {
			return toolFailure("The file is empty."), nil
		}
		digest, err := hex.DecodeString(in.Digest)
		if !ok || err != nil || len(digest) != sha256.Size || in.UploadID == uuid.Nil || !validFileName(in.Name) || in.Total < 1 || in.Total > liveMaxFile || in.Offset == nil || *in.Offset < 0 || *in.Offset >= in.Total {
			return toolFailure("Provide upload_id, filename, total_bytes, full SHA-256 in hex and a valid byte offset."), nil
		}
		data, err := base64.StdEncoding.DecodeString(in.Data)
		if err != nil || len(data) == 0 || len(data) > liveMaxPart || int64(len(data)) > in.Total-*in.Offset {
			return toolFailure(fmt.Sprintf("Each part must contain 1 to %d bytes and fit within total_bytes.", liveMaxPart)), nil
		}
		actor, targetGarden, msg := s.resolveMediaUploadTarget(ctx, c, in.GardenID, in.Garden)
		if msg != "" {
			return toolFailure(msg), nil
		}
		root, err := os.OpenRoot(s.PrivateFilesDir)
		if err != nil {
			return toolFailure("Private file storage is unavailable."), nil
		}
		defer root.Close()
		// Use the existing staging namespace so abandoned uploads are pruned.
		key := fmt.Sprintf("%s/%s/%s/%d/%s/%s", actor, targetGarden, in.UploadID, in.Total, strings.ToLower(in.Digest), in.Name)
		stage := ".upload-" + uuid.NewHash(sha256.New(), s.Site, []byte(key), 8).String()
		next, ready, err := s.stageMediaChunk(root, stage, *in.Offset, in.Total, data)
		if errors.Is(err, storage.ErrConflict) {
			return toolFailure("The part does not match this upload. Check offset, metadata and upload_id. Check listMedia if the last response was lost."), nil
		}
		if err != nil {
			return toolFailure("Could not stage this part. Retry with identical data and offset."), nil
		}
		if ready == "" {
			return jsonResult(map[string]any{"upload_id": in.UploadID, "next_offset": next, "complete": false})
		}
		defer root.Remove(ready)
		file, err := root.Open(ready)
		if err != nil {
			return toolFailure("The completed staging file is unavailable."), nil
		}
		defer file.Close()
		version, err := downloads.ImportToGardenAs(ctx, s.PrivateFilesDir, s.Store, s.Site, targetGarden, uuid.Nil, actor, in.Name, in.Digest, file)
		if err != nil {
			return toolFailure("Could not confirm file import. Check the full SHA-256 and listMedia before restarting."), nil
		}
		return jsonResult(struct {
			storedMedia
			Complete bool  `json:"complete"`
			Next     int64 `json:"next_offset"`
		}{storedMedia{version, mediaNextStep(c)}, true, next})
	})
}

// Serialize offset checks with appends. Claim the completed file by rename
// before unlocking so the digest check and import do not block other parts.
func (s *Server) stageMediaChunk(root *os.Root, stage string, offset, total int64, data []byte) (int64, string, error) {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	flags := os.O_RDWR
	if offset == 0 {
		flags |= os.O_CREATE
	}
	f, err := root.OpenFile(stage, flags, 0600)
	if errors.Is(err, os.ErrNotExist) {
		return 0, "", storage.ErrConflict
	}
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, "", err
	}
	size := info.Size()
	end := offset + int64(len(data))
	switch {
	case !info.Mode().IsRegular() || size > total || offset > size:
		return 0, "", storage.ErrConflict
	case offset < size:
		prior := make([]byte, len(data))
		if _, err := f.ReadAt(prior, offset); err != nil || !bytes.Equal(prior, data) {
			return 0, "", storage.ErrConflict
		}
	default:
		if _, err := f.WriteAt(data, offset); err != nil {
			_ = f.Truncate(offset)
			return 0, "", err
		}
		size = end
	}
	if err := f.Sync(); err != nil {
		return 0, "", err
	}
	if size < total {
		return size, "", nil
	}
	if err := f.Close(); err != nil {
		return 0, "", err
	}
	ready := ".upload-" + uuid.NewString()
	if err := root.Rename(stage, ready); err != nil {
		return 0, "", err
	}
	return size, ready, nil
}
