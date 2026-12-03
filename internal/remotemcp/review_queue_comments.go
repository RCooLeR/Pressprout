package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"pressprout/internal/reviewservice"
	"pressprout/internal/storage"
)

func reviewQueueCommentOperation(op string) bool {
	return op == "listEditorialReviews" || op == "listEditorialReviewComments" || op == "appendEditorialReviewComment"
}

type reviewQueueCommentInput struct {
	ContentID string  `json:"content_id"`
	Revision  int64   `json:"revision"`
	After     *string `json:"after"`
	Limit     *int    `json:"limit"`
	Locale    *string `json:"locale"`
	Pending   *bool   `json:"pending"`
	Assigned  *bool   `json:"assigned_to_me"`
	RequestID string  `json:"request_id"`
	Body      string  `json:"body"`
}

func reviewQueueCommentFields(op string) (map[string]any, []string) {
	fields := map[string]any{}
	required := []string{}
	if op != "listEditorialReviews" {
		fields["content_id"] = map[string]any{"type": "string", "format": "uuid"}
		fields["revision"] = map[string]any{"type": "integer", "minimum": 1}
		required = append(required, "content_id", "revision")
	}
	if op == "appendEditorialReviewComment" {
		fields["request_id"] = map[string]any{"type": "string", "format": "uuid"}
		fields["body"] = map[string]any{"type": "string", "minLength": 1, "maxLength": storage.MaxEditorialReviewNoteBytes}
		required = append(required, "request_id", "body")
	} else {
		fields["after"] = map[string]any{"type": "string", "format": "uuid"}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1}
		if op == "listEditorialReviews" {
			fields["locale"] = map[string]any{"type": "string", "maxLength": 35}
			fields["pending"] = map[string]any{"type": "boolean"}
			fields["assigned_to_me"] = map[string]any{"type": "boolean"}
		}
	}
	return fields, required
}
func parseReviewQueueCommentInput(op string, raw []byte) (reviewQueueCommentInput, error) {
	var in *reviewQueueCommentInput
	var members map[string]json.RawMessage
	if !reviewQueueCommentOperation(op) || len(raw) == 0 || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil || json.Unmarshal(raw, &members) != nil {
		return reviewQueueCommentInput{}, storage.ErrInvalid
	}
	allowed, required := reviewQueueCommentFields(op)
	for key, value := range members {
		if _, ok := allowed[key]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return reviewQueueCommentInput{}, storage.ErrInvalid
		}
	}
	for _, key := range required {
		if _, ok := members[key]; !ok {
			return reviewQueueCommentInput{}, storage.ErrInvalid
		}
	}
	if op != "listEditorialReviews" {
		id, err := uuid.Parse(in.ContentID)
		if err != nil || id == uuid.Nil || id.String() != in.ContentID || in.Revision < 1 {
			return reviewQueueCommentInput{}, storage.ErrInvalid
		}
	}
	if op == "appendEditorialReviewComment" {
		id, err := uuid.Parse(in.RequestID)
		if err != nil || id == uuid.Nil || id.String() != in.RequestID {
			return reviewQueueCommentInput{}, storage.ErrInvalid
		}
		native, err := json.Marshal(reviewservice.CommentInput{RequestID: id, Body: in.Body})
		if err != nil || len(native) > reviewservice.InputLimit {
			return reviewQueueCommentInput{}, storage.ErrInvalid
		}
	}
	return *in, nil
}
func reviewQueueCommentQuery(in reviewQueueCommentInput) string {
	q := url.Values{}
	if in.After != nil {
		q.Set("after", *in.After)
	}
	if in.Limit != nil {
		q.Set("limit", strconv.Itoa(*in.Limit))
	}
	if in.Locale != nil {
		q.Set("locale", *in.Locale)
	}
	if in.Pending != nil {
		q.Set("pending", strconv.FormatBool(*in.Pending))
	}
	if in.Assigned != nil {
		q.Set("assigned_to_me", strconv.FormatBool(*in.Assigned))
	}
	return q.Encode()
}
func (s *Server) reviewQueueCommentTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	a, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("Editorial review is unavailable."), nil
	}
	in, err := parseReviewQueueCommentInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid review arguments."), nil
	}
	if op == "listEditorialReviews" {
		prepared, err := s.Store.PrepareReviewQueue(ctx, a)
		if err != nil {
			return toolFailure("Editorial review is unavailable."), nil
		}
		query, err := reviewservice.ParseQuery(reviewQueueCommentQuery(in), true)
		if err != nil {
			return toolFailure("Invalid review arguments."), nil
		}
		limit := query.Limit
		query.Limit++
		result, err := s.Store.ReadReviewQueue(ctx, a, query)
		if err != nil {
			if fence := s.Store.FenceReviewQueueRelease(ctx, prepared); fence != nil {
				return toolFailure("Editorial review is unavailable."), nil
			}
			return toolFailure("Editorial review is unavailable."), nil
		}
		data := reviewservice.Paginate(result.Items, limit, func(v storage.EditorialReview) uuid.UUID { return v.ID })
		body, err := reviewservice.EncodeQueueAndFence(ctx, s.Store, result, data)
		if err != nil {
			return toolFailure("Editorial review is unavailable."), nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
	}
	id, _ := uuid.Parse(in.ContentID)
	prepared, err := reviewservice.PrepareComment(ctx, s.Store, a, op, id, in.Revision)
	if err != nil {
		return toolFailure("Editorial review is unavailable."), nil
	}
	var result storage.ReviewCommentResult
	var data any
	if op == "appendEditorialReviewComment" {
		request, _ := uuid.Parse(in.RequestID)
		result, err = reviewservice.AppendComment(ctx, s.Store, a, prepared, id, in.Revision, reviewservice.CommentInput{RequestID: request, Body: in.Body})
		data = result.Comment
	} else {
		after, limit, parseErr := reviewservice.ParsePage(reviewQueueCommentQuery(in))
		if parseErr != nil {
			return toolFailure("Invalid review arguments."), nil
		}
		result, err = s.Store.ReadReviewCommentsOperation(ctx, a, id, in.Revision, after, limit+1)
		data = reviewservice.Paginate(result.Items, limit, func(v storage.EditorialReviewComment) uuid.UUID { return v.ID })
	}
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return reviewCommentUnknownTool(), nil
	}
	if err != nil {
		if fence := s.Store.FenceReviewCommentRelease(ctx, prepared); fence != nil {
			return toolFailure("Editorial review is unavailable."), nil
		}
		return toolFailure("Editorial review is unavailable or its arguments are invalid."), nil
	}
	body, err := reviewservice.EncodeCommentAndFence(ctx, s.Store, result, data)
	if err != nil {
		if result.Access.Target.Release.Committed() {
			return reviewCommentUnknownTool(), nil
		}
		return toolFailure("Editorial review is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
func reviewCommentUnknownTool() *mcp.CallToolResult {
	return toolFailure(`{"outcome":"unknown","retry":"same_request_id_target_and_body"}`)
}
