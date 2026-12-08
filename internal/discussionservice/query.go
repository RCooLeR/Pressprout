// Package discussionservice shares native discussion validation and private
// administration projections across Desk, personal keys and delegated MCP.
package discussionservice

import (
	"encoding/base64"
	"github.com/google/uuid"
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strconv"
	"strings"
	"time"
)

func positiveNumber(raw string) (int64, bool) {
	n, err := strconv.ParseInt(raw, 10, 64)
	return n, err == nil && n > 0 && strconv.FormatInt(n, 10) == raw
}

type Item struct {
	ID               uuid.UUID                `json:"id"`
	ParentID         *uuid.UUID               `json:"parent_id,omitempty"`
	ParentAuthorName string                   `json:"parent_author_name,omitempty"`
	Status           storage.DiscussionStatus `json:"status"`
	Kind             storage.DiscussionKind   `json:"kind"`
	AuthorName       string                   `json:"author_name"`
	Body             string                   `json:"body"`
	CreatedAt        time.Time                `json:"created_at"`
	Version          int64                    `json:"version"`
}

func View(comment storage.DiscussionComment) Item {
	item := Item{
		ID: comment.ID, Status: comment.Status, Kind: comment.Kind, AuthorName: comment.AuthorName,
		Body: comment.Body, CreatedAt: comment.CreatedAt.UTC(), Version: comment.Version, ParentAuthorName: comment.ParentAuthorName,
	}
	if comment.ParentID != uuid.Nil {
		item.ParentID = &comment.ParentID
	}
	return item
}

func ModerationStatus(status storage.DiscussionStatus) bool {
	switch status {
	case storage.DiscussionApproved, storage.DiscussionPending, storage.DiscussionSpam, storage.DiscussionTrash:
		return true
	default:
		return false
	}
}

func ParseQuery(rawQuery string) (storage.DiscussionQuery, error) {
	query := storage.DiscussionQuery{Limit: 20}
	values, err := url.ParseQuery(rawQuery)
	if err != nil || len(values["status"]) > 1 || len(values["limit"]) > 1 || len(values["after"]) > 1 {
		return query, storage.ErrInvalid
	}
	if values.Has("status") {
		query.Status = storage.DiscussionStatus(values.Get("status"))
		if !ModerationStatus(query.Status) && query.Status != storage.DiscussionPostTrashed {
			return query, storage.ErrInvalid
		}
	}
	if values.Has("limit") {
		n, valid := positiveNumber(values.Get("limit"))
		if !valid || n > 100 {
			return query, storage.ErrInvalid
		}
		query.Limit = int(n)
	}
	if values.Has("after") {
		token := values.Get("after")
		if len(token) > 100 {
			return query, storage.ErrInvalid
		}
		raw, err := base64.RawURLEncoding.DecodeString(token)
		date, idText, found := strings.Cut(string(raw), "/")
		when, dateErr := time.Parse(time.RFC3339Nano, date)
		id, idErr := uuid.Parse(idText)
		if err != nil || !found || dateErr != nil || when.IsZero() || idErr != nil || id == uuid.Nil ||
			Cursor(storage.DiscussionCursor{CreatedAt: when, ID: id}) != token {
			return query, storage.ErrInvalid
		}
		query.After = &storage.DiscussionCursor{CreatedAt: when, ID: id}
	}
	return query, nil
}

func Cursor(cursor storage.DiscussionCursor) string {
	raw := cursor.CreatedAt.UTC().Format(time.RFC3339Nano) + "/" + cursor.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}
