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

	"github.com/RCooLeR/Pressprout/internal/reviewservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type reviewInput struct {
	ContentID  string  `json:"content_id"`
	After      *string `json:"after"`
	Limit      *int    `json:"limit"`
	Revision   int64   `json:"revision"`
	IfMatch    string  `json:"if_match"`
	ReviewerID string  `json:"reviewer_id"`
	Decision   string  `json:"decision"`
	Note       string  `json:"note"`
}

func reviewInputFields(op string) (map[string]any, []string) {
	if reviewQueueCommentOperation(op) {
		return reviewQueueCommentFields(op)
	}
	fields := map[string]any{"content_id": map[string]any{"type": "string", "format": "uuid"}}
	required := []string{"content_id"}
	if op == "listArticleEditorialReviews" || op == "listEligibleEditorialReviewers" {
		fields["after"] = map[string]any{"type": "string", "format": "uuid"}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1}
	} else {
		fields["revision"] = map[string]any{"type": "integer", "minimum": 1}
		fields["if_match"] = map[string]any{"type": "string", "maxLength": 32}
		fields["note"] = map[string]any{"type": "string", "maxLength": storage.MaxEditorialReviewNoteBytes}
		required = append(required, "revision", "if_match")
		if op == "requestEditorialReview" {
			fields["reviewer_id"] = map[string]any{"type": "string", "format": "uuid"}
		} else {
			fields["decision"] = map[string]any{"type": "string", "enum": []string{"approved", "changes_requested"}}
			required = append(required, "decision")
		}
	}
	return fields, required
}
func parseReviewInput(op string, raw []byte) (reviewInput, error) {
	var in *reviewInput
	var fields map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil || json.Unmarshal(raw, &fields) != nil {
		return reviewInput{}, storage.ErrInvalid
	}
	allowed, required := reviewInputFields(op)
	for key, value := range fields {
		if _, ok := allowed[key]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return reviewInput{}, storage.ErrInvalid
		}
	}
	for _, key := range required {
		if _, ok := fields[key]; !ok {
			return reviewInput{}, storage.ErrInvalid
		}
	}
	id, err := uuid.Parse(in.ContentID)
	if err != nil || id == uuid.Nil || id.String() != in.ContentID {
		return reviewInput{}, storage.ErrInvalid
	}
	if _, ok := fields["reviewer_id"]; ok {
		id, err = uuid.Parse(in.ReviewerID)
		if err != nil || id.String() != in.ReviewerID {
			return reviewInput{}, storage.ErrInvalid
		}
	}
	if op != "listArticleEditorialReviews" && op != "listEligibleEditorialReviewers" {
		if op != "requestEditorialReview" && op != "decideEditorialReview" || in.Revision < 1 || in.IfMatch == "" {
			return reviewInput{}, storage.ErrInvalid
		}
		// Framing IDs and CAS are outside the native JSON body; retain its own bound.
		var native any = reviewservice.Request{Revision: in.Revision, Note: in.Note}
		if op == "decideEditorialReview" {
			native = reviewservice.Decision{Decision: in.Decision, Note: in.Note}
		}
		body, err := json.Marshal(native)
		if err != nil || len(body) > reviewservice.InputLimit {
			return reviewInput{}, storage.ErrInvalid
		}
	}
	return *in, nil
}
func (s *Server) reviewTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if reviewQueueCommentOperation(op) {
		return s.reviewQueueCommentTool(ctx, remote, op, req)
	}
	a, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("Editorial review is unavailable."), nil
	}
	in, err := parseReviewInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid review arguments."), nil
	}
	id, _ := uuid.Parse(in.ContentID)
	prepared, err := s.Store.PrepareReviewOperation(ctx, a, op, id)
	if err != nil {
		return toolFailure("Editorial review is unavailable."), nil
	}
	var data any
	var result storage.ReviewOperationResult
	if op == "listArticleEditorialReviews" || op == "listEligibleEditorialReviewers" {
		q := url.Values{}
		if in.After != nil {
			q.Set("after", *in.After)
		}
		if in.Limit != nil {
			q.Set("limit", strconv.Itoa(*in.Limit))
		}
		after, limit, parseErr := reviewservice.ParsePage(q.Encode())
		if parseErr != nil {
			return toolFailure("Invalid review arguments."), nil
		}
		result, err = s.Store.ReadReviewOperation(ctx, a, op, id, after, limit+1)
		if err == nil {
			if op == "listArticleEditorialReviews" {
				data = reviewservice.Paginate(result.Reviews, limit, func(v storage.EditorialReview) uuid.UUID { return v.ID })
			} else {
				data = reviewservice.Paginate(result.Reviewers, limit, func(v storage.EditorialReviewer) uuid.UUID { return v.ID })
			}
		}
	} else {
		if len(in.IfMatch) < 3 {
			return toolFailure("Use the current strong ETag."), nil
		}
		expected, parseErr := strconv.ParseInt(in.IfMatch[1:len(in.IfMatch)-1], 10, 64)
		if parseErr != nil || expected < 1 || strongDraftTag(expected) != in.IfMatch {
			return toolFailure("Use the current strong ETag."), nil
		}
		if op == "requestEditorialReview" {
			if err = s.Store.FenceReviewRelease(ctx, prepared); err != nil {
				return toolFailure("Editorial review is unavailable."), nil
			}
			if prepared.Status.Version != expected {
				return toolFailure(`{"conflict":true,"etag":` + strconv.Quote(strongDraftTag(prepared.Status.Version)) + `}`), nil
			}
		}
		reviewer := uuid.Nil
		if in.ReviewerID != "" {
			reviewer, _ = uuid.Parse(in.ReviewerID)
		}
		result, err = reviewservice.Command(ctx, s.Store, a, prepared, op, id, in.Revision, expected, reviewer, in.Decision, in.Note)
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return toolFailure(`{"outcome":"unknown"}`), nil
		}
		if native, ok := errors.AsType[*reviewservice.CommandError](err); ok {
			return toolFailure(`{"conflict":true,"etag":` + strconv.Quote(strongDraftTag(native.Version)) + `}`), nil
		}
		if err == nil {
			data = struct {
				Data storage.EditorialReview `json:"data"`
				ETag string                  `json:"etag"`
			}{result.Review, strongDraftTag(result.Review.Version)}
		}
	}
	if err != nil {
		if fence := s.Store.FenceReviewRelease(ctx, prepared); fence != nil {
			return toolFailure("Editorial review is unavailable."), nil
		}
		if errors.Is(err, storage.ErrNoReviewer) {
			return toolFailure("An independent publisher with access to this language is required for review."), nil
		}
		return toolFailure("Editorial review is unavailable or its arguments are invalid."), nil
	}
	body, err := reviewservice.EncodeAndFence(ctx, s.Store, result.Access, data)
	if err != nil {
		if result.Access.Release.Committed() {
			return toolFailure(`{"outcome":"unknown"}`), nil
		}
		return toolFailure("Editorial review is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
