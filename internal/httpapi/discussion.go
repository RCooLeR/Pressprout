package httpapi

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

type discussionItem struct {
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

func discussionView(comment storage.DiscussionComment) discussionItem {
	item := discussionItem{
		ID: comment.ID, Status: comment.Status, Kind: comment.Kind, AuthorName: comment.AuthorName,
		Body: comment.Body, CreatedAt: comment.CreatedAt.UTC(), Version: comment.Version, ParentAuthorName: comment.ParentAuthorName,
	}
	if comment.ParentID != uuid.Nil {
		item.ParentID = &comment.ParentID
	}
	return item
}

func moderationStatus(status storage.DiscussionStatus) bool {
	switch status {
	case storage.DiscussionApproved, storage.DiscussionPending, storage.DiscussionSpam, storage.DiscussionTrash:
		return true
	default:
		return false
	}
}

func discussionQuery(rawQuery string) (storage.DiscussionQuery, error) {
	query := storage.DiscussionQuery{Limit: 20}
	values, err := url.ParseQuery(rawQuery)
	if err != nil || len(values["status"]) > 1 || len(values["limit"]) > 1 || len(values["after"]) > 1 {
		return query, storage.ErrInvalid
	}
	if values.Has("status") {
		query.Status = storage.DiscussionStatus(values.Get("status"))
		if !moderationStatus(query.Status) && query.Status != storage.DiscussionPostTrashed {
			return query, storage.ErrInvalid
		}
	}
	if values.Has("limit") {
		n, valid := revisionNumber(values.Get("limit"))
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
			discussionCursor(storage.DiscussionCursor{CreatedAt: when, ID: id}) != token {
			return query, storage.ErrInvalid
		}
		query.After = &storage.DiscussionCursor{CreatedAt: when, ID: id}
	}
	return query, nil
}

func discussionCursor(cursor storage.DiscussionCursor) string {
	raw := cursor.CreatedAt.UTC().Format(time.RFC3339Nano) + "/" + cursor.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func (a *API) discussionTarget(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.ContentStatus, bool) {
	item, ok := a.target(w, r, p)
	if ok && !p.Allows(access.ModerateDiscussion, item.Locale, item.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot moderate discussion for this item.")
		return item, false
	}
	return item, ok
}

func (a *API) discussion(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.discussionTarget(w, r, p)
	if !ok {
		return
	}
	query, err := discussionQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, err)
		return
	}
	query.SiteID, query.ContentID = p.SiteID, item.ContentID
	page, err := a.store.ListDiscussion(r.Context(), query)
	if err != nil {
		failure(w, err)
		return
	}
	out := struct {
		Items []discussionItem `json:"items"`
		Next  string           `json:"next,omitempty"`
	}{Items: make([]discussionItem, 0, len(page.Comments))}
	for _, comment := range page.Comments {
		out.Items = append(out.Items, discussionView(comment))
	}
	if page.Next != nil {
		out.Next = discussionCursor(*page.Next)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) moderateDiscussion(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.discussionTarget(w, r, p)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("comment"))
	if err != nil || id == uuid.Nil {
		failure(w, storage.ErrNotFound)
		return
	}
	current, err := a.store.GetDiscussionComment(r.Context(), p.SiteID, item.ContentID, id)
	if err != nil {
		failure(w, err)
		return
	}
	if !condition(w, r, current.Version) {
		return
	}
	var in struct {
		Status storage.DiscussionStatus `json:"status"`
	}
	if !decode(w, r, &in, 512) {
		return
	}
	if !moderationStatus(in.Status) {
		failure(w, storage.ErrInvalid)
		return
	}
	updated, err := a.store.ModerateDiscussion(r.Context(), storage.DiscussionModeration{
		SiteID: p.SiteID, ContentID: item.ContentID, ID: id, ActorID: p.UserID, Status: in.Status, ExpectedVersion: current.Version,
	})
	if errors.Is(err, storage.ErrConflict) {
		current, err = a.store.GetDiscussionComment(r.Context(), p.SiteID, item.ContentID, id)
		if err == nil && condition(w, r, current.Version) {
			failure(w, storage.ErrConflict)
		} else if err != nil {
			failure(w, err)
		}
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(updated.Version))
	writeJSON(w, http.StatusOK, discussionView(updated))
}

func (a *API) discussionPolicy(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.discussionTarget(w, r, p)
	if !ok {
		return
	}
	policy, err := a.store.GetDiscussionPolicy(r.Context(), p.SiteID, item.ContentID)
	if err != nil {
		failure(w, err)
		return
	}
	if r.Method == http.MethodPut {
		if !condition(w, r, policy.Version) {
			return
		}
		var in struct {
			CommentsOpen *bool `json:"comments_open"`
		}
		if !decode(w, r, &in, 512) {
			return
		}
		if in.CommentsOpen == nil {
			failure(w, storage.ErrInvalid)
			return
		}
		policy, err = a.store.SetDiscussionPolicy(r.Context(), storage.DiscussionPolicyChange{
			SiteID: p.SiteID, ContentID: item.ContentID, ActorID: p.UserID,
			CommentsOpen: *in.CommentsOpen, ExpectedVersion: policy.Version,
		})
		if errors.Is(err, storage.ErrConflict) {
			policy, err = a.store.GetDiscussionPolicy(r.Context(), p.SiteID, item.ContentID)
			if err == nil && condition(w, r, policy.Version) {
				failure(w, storage.ErrConflict)
			} else if err != nil {
				failure(w, err)
			}
			return
		}
		if err != nil {
			failure(w, err)
			return
		}
	}
	w.Header().Set("ETag", versionTag(policy.Version))
	writeJSON(w, http.StatusOK, policy)
}
