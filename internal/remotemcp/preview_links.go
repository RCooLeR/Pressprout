package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// PreviewLinks issues draft preview links held by agent connections.
type PreviewLinks interface {
	IssueForAgent(context.Context, storage.RemoteMCPAuthority, preview.Request) (preview.Link, error)
}

type previewLinkInput struct {
	ContentID uuid.UUID `json:"content_id"`
	Revision  int64     `json:"revision"`
}

type previewLinkResult struct {
	PreviewID uuid.UUID `json:"preview_id"`
	Revision  int64     `json:"revision"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func previewLinkErrorMessage(err error) string {
	switch {
	case errors.Is(err, storage.ErrConflict):
		return "This connection has too many unexpired preview links; each expires within ten minutes."
	case errors.Is(err, storage.ErrInvalid):
		return "Invalid tool arguments."
	}
	return "The article or revision is unavailable to you."
}

// registerPreviewLinkTool adds create_preview_link: the desk's Preview button
// for an agent connection, so the user can see a draft as the site renders it.
func (s *Server) registerPreviewLinkTool(server toolRegistrar, c caller, service editorialservice.Service, annotations *mcp.ToolAnnotations) {
	schema := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"content_id"}, "properties": map[string]any{
		"content_id": map[string]any{"type": "string", "format": "uuid"},
		"revision":   map[string]any{"type": "integer", "minimum": 1, "description": "The revision to show; omit it for the current draft."},
	}}
	server.AddTool(&mcp.Tool{Name: "create_preview_link", Description: "Create a private link that shows an article's draft as the site renders it, like the desk's Preview button. " +
		"Anyone with the link can open it until expires_at: ten minutes at most, never past this connection. Give it only to your user.",
		InputSchema: schema, Annotations: annotations}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in, ok := decodeTool[previewLinkInput](req.Params.Arguments, 1024)
		if !ok || in.ContentID == uuid.Nil || in.Revision < 0 {
			return toolFailure("Invalid tool arguments."), nil
		}
		if in.Revision == 0 {
			authority, err := s.editorial(ctx, c, storage.PersonalKeyArticle)
			if err != nil {
				return toolFailure(previewLinkErrorMessage(err)), nil
			}
			current, err := service.Read(ctx, authority, in.ContentID)
			if err != nil {
				return toolFailure(previewLinkErrorMessage(err)), nil
			}
			in.Revision = current.Snapshot.Revision
		}
		link, err := s.Previews.IssueForAgent(ctx, c.OAuth, preview.Request{ContentID: in.ContentID, Revision: in.Revision})
		if err != nil {
			return toolFailure(previewLinkErrorMessage(err)), nil
		}
		text, err := json.Marshal(previewLinkResult{PreviewID: link.ID, Revision: in.Revision, URL: link.URL, ExpiresAt: link.ExpiresAt.UTC()})
		if err != nil {
			return nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil
	})
}
