package remotemcp

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (s *Server) registerDiscussionSubmit(server toolRegistrar, c caller, r *http.Request) {
	clientIP := httpserver.ClientIP(r)
	id := map[string]any{"type": "string", "format": "uuid"}
	server.AddTool(&mcp.Tool{
		Name:        "submit_discussion",
		Description: "Submit a comment for moderation on a published article with open discussion. Use a new request_id UUID and keep it for retries. Read pending comments with listDiscussion.",
		InputSchema: objectSchema(map[string]any{
			"content_id": id, "request_id": id, "parent_id": id,
			"author_name": map[string]any{"type": "string", "maxLength": storage.DiscussionAuthorMaxBytes},
			"body":        map[string]any{"type": "string", "maxLength": storage.DiscussionBodyMaxBytes},
		}, "content_id", "request_id", "author_name", "body"), Annotations: &mcp.ToolAnnotations{OpenWorldHint: new(true)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in, ok := decodeTool[struct {
			ContentID  uuid.UUID `json:"content_id"`
			RequestID  uuid.UUID `json:"request_id"`
			ParentID   uuid.UUID `json:"parent_id"`
			AuthorName string    `json:"author_name"`
			Body       string    `json:"body"`
		}](req.Params.Arguments, 64<<10)
		if !ok || in.ContentID == uuid.Nil || in.RequestID == uuid.Nil || in.AuthorName == "" || in.Body == "" {
			return toolFailure("Provide content_id, request_id, author_name and body."), nil
		}
		live, err := s.readCallerGrant(ctx, c)
		if err != nil || !live.Access.Site(storage.CapDiscussion) || !live.CanMutatePublic() || !s.Store.ModuleOn(ctx, builtinmodules.Discussion) {
			return toolFailure("Submitting a comment requires site-wide discussion access over OAuth."), nil
		}
		err = s.Store.SubmitDiscussion(ctx, storage.DiscussionSubmission{SiteID: s.Site, HostID: s.HostID, ContentID: in.ContentID, RequestID: in.RequestID, ParentID: in.ParentID, AuthorName: in.AuthorName, Body: in.Body, ClientIP: clientIP})
		if err != nil {
			return toolFailure("Check that the article is public, comments are open, and any parent is approved. Reuse request_id for an identical retry."), nil
		}
		return jsonResult(map[string]any{"submitted": true, "request_id": in.RequestID, "content_id": in.ContentID})
	})
}
