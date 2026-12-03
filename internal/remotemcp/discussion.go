package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/url"
	"pressprout/internal/discussionservice"
	"pressprout/internal/storage"
	"strconv"
)

type discussionInput struct {
	ContentID    string `json:"content_id,omitempty"`
	CommentID    string `json:"comment_id,omitempty"`
	Status       string `json:"status,omitempty"`
	Limit        *int   `json:"limit,omitempty"`
	After        string `json:"after,omitempty"`
	IfMatch      string `json:"if_match,omitempty"`
	CommentsOpen *bool  `json:"comments_open,omitempty"`
	ClientLimit  *int   `json:"client_limit,omitempty"`
	SiteLimit    *int   `json:"site_limit,omitempty"`
}

func discussionInputFields(operation string) (map[string]any, []string) {
	fields := map[string]any{}
	required := []string{}
	stringField := func(name string) { fields[name] = map[string]any{"type": "string"} }
	if operation != "getDiscussionSettings" && operation != "setDiscussionSettings" {
		stringField("content_id")
		required = append(required, "content_id")
	}
	switch operation {
	case "listDiscussion":
		fields["status"] = map[string]any{"type": "string", "enum": []string{"approved", "pending", "spam", "trash", "post_trashed"}}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 100}
		stringField("after")
	case "moderateDiscussion":
		stringField("comment_id")
		fields["status"] = map[string]any{"type": "string", "enum": []string{"approved", "pending", "spam", "trash"}}
		required = append(required, "comment_id", "status")
	case "setDiscussionPolicy":
		fields["comments_open"] = map[string]any{"type": "boolean"}
		required = append(required, "comments_open")
	case "setDiscussionSettings":
		fields["client_limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 255}
		fields["site_limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 100000}
		required = append(required, "client_limit", "site_limit")
	}
	if operation == "moderateDiscussion" || operation == "setDiscussionPolicy" || operation == "setDiscussionSettings" {
		stringField("if_match")
		required = append(required, "if_match")
	}
	return fields, required
}
func parseDiscussionInput(operation string, raw []byte) (discussionInput, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var input *discussionInput
	var supplied map[string]json.RawMessage
	if len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &supplied) != nil {
		return discussionInput{}, storage.ErrInvalid
	}
	fields, required := discussionInputFields(operation)
	for name, value := range supplied {
		if _, ok := fields[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return discussionInput{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := supplied[name]; !ok {
			return discussionInput{}, storage.ErrInvalid
		}
	}
	if operation == "listDiscussion" {
		for _, name := range []string{"status", "after"} {
			if value, ok := supplied[name]; ok && bytes.Equal(value, []byte(`""`)) {
				return discussionInput{}, storage.ErrInvalid
			}
		}
	}
	if operation == "listDiscussion" && input.Limit != nil && (*input.Limit < 1 || *input.Limit > 100) {
		return discussionInput{}, storage.ErrInvalid
	}
	if operation == "moderateDiscussion" && !discussionservice.ModerationStatus(storage.DiscussionStatus(input.Status)) {
		return discussionInput{}, storage.ErrInvalid
	}
	return *input, nil
}
func discussionToolResult[T any](ctx context.Context, s *Server, result discussionservice.Result[T], err error) (*mcp.CallToolResult, error) {
	if err != nil {
		return toolFailure("The discussion operation is unavailable or its arguments are invalid."), nil
	}
	body, err := discussionservice.EncodeAndFence(ctx, discussionservice.Service{Store: s.Store}, result)
	if err != nil {
		return toolFailure("The discussion operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}

type discussionEnvelope[T any] struct {
	Data T      `json:"data"`
	ETag string `json:"etag"`
}

func discussionMutationResult[T any](ctx context.Context, s *Server, result discussionservice.Mutation[T], err error) (*mcp.CallToolResult, error) {
	if err != nil {
		return toolFailure("The discussion change could not be saved."), nil
	}
	if result.Conflict {
		out, err := discussionToolResult(ctx, s, discussionservice.Result[map[string]any]{Data: map[string]any{"conflict": true, "etag": strongDraftTag(result.Version)}, Release: result.Release}, nil)
		if out != nil {
			out.IsError = true
		}
		return out, err
	}
	out, err := discussionToolResult(ctx, s, discussionservice.Result[discussionEnvelope[T]]{Data: discussionEnvelope[T]{result.Data, strongDraftTag(result.Version)}, Release: result.Release}, nil)
	if err != nil || out.IsError {
		return toolFailure(`{"outcome":"unknown","message":"The discussion change may have been saved. Read it before retrying."}`), nil
	}
	return out, nil
}
func (s *Server) discussionTool(ctx context.Context, remote storage.RemoteMCPAuthority, operation string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	a, err := s.Store.LookupRemoteMCPOperation(ctx, remote, operation)
	if err != nil {
		return toolFailure("The discussion operation is unavailable."), nil
	}
	in, err := parseDiscussionInput(operation, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid tool arguments."), nil
	}
	id := uuid.Nil
	if operation != "getDiscussionSettings" && operation != "setDiscussionSettings" {
		id, err = uuid.Parse(in.ContentID)
		if err != nil || id == uuid.Nil || id.String() != in.ContentID {
			return toolFailure("Invalid content_id."), nil
		}
	}
	service := discussionservice.Service{Store: s.Store}
	expected := int64(0)
	if in.IfMatch != "" {
		if len(in.IfMatch) < 3 {
			return toolFailure("Supply one strong if_match version."), nil
		}
		expected, err = strconv.ParseInt(in.IfMatch[1:len(in.IfMatch)-1], 10, 64)
		if err != nil || expected < 0 || strongDraftTag(expected) != in.IfMatch {
			return toolFailure("Supply one strong if_match version."), nil
		}
	}
	switch operation {
	case "listDiscussion":
		values := url.Values{}
		if in.Status != "" {
			values.Set("status", in.Status)
		}
		if in.After != "" {
			values.Set("after", in.After)
		}
		if in.Limit != nil {
			values.Set("limit", strconv.Itoa(*in.Limit))
		}
		q, err := discussionservice.ParseQuery(values.Encode())
		if err != nil {
			return toolFailure("Invalid tool arguments."), nil
		}
		r, err := service.List(ctx, a, id, q)
		return discussionToolResult(ctx, s, r, err)
	case "getDiscussionPolicy":
		r, err := service.Policy(ctx, a, operation, id)
		return discussionToolResult(ctx, s, discussionservice.Result[discussionEnvelope[storage.DiscussionPolicy]]{Data: discussionEnvelope[storage.DiscussionPolicy]{r.Data, strongDraftTag(r.Data.Version)}, Release: r.Release}, err)
	case "getDiscussionSettings":
		r, err := service.Settings(ctx, a, operation)
		return discussionToolResult(ctx, s, discussionservice.Result[discussionEnvelope[storage.DiscussionRatePolicy]]{Data: discussionEnvelope[storage.DiscussionRatePolicy]{r.Data, strongDraftTag(r.Data.Version)}, Release: r.Release}, err)
	case "setDiscussionPolicy":
		if in.CommentsOpen == nil || in.IfMatch == "" {
			return toolFailure("Supply comments_open and if_match."), nil
		}
		r, err := service.WritePolicy(ctx, a, id, expected, *in.CommentsOpen)
		return discussionMutationResult(ctx, s, r, err)
	case "moderateDiscussion":
		comment, err := uuid.Parse(in.CommentID)
		if err != nil || comment == uuid.Nil || comment.String() != in.CommentID || in.IfMatch == "" || !discussionservice.ModerationStatus(storage.DiscussionStatus(in.Status)) {
			return toolFailure("Invalid moderation arguments."), nil
		}
		r, err := service.Moderate(ctx, a, id, comment, expected, storage.DiscussionStatus(in.Status))
		return discussionMutationResult(ctx, s, r, err)
	case "setDiscussionSettings":
		if in.ClientLimit == nil || in.SiteLimit == nil || in.IfMatch == "" {
			return toolFailure("Supply both limits and if_match."), nil
		}
		r, err := service.WriteSettings(ctx, a, expected, *in.ClientLimit, *in.SiteLimit)
		return discussionMutationResult(ctx, s, r, err)
	}
	return toolFailure("Unsupported discussion operation."), nil
}
