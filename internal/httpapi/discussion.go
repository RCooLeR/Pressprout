package httpapi

import (
	"context"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/discussionservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"net/http"
	"time"
)

// Keep native query helper names for existing callers and contract checks.
func discussionQuery(raw string) (storage.DiscussionQuery, error) {
	return discussionservice.ParseQuery(raw)
}
func discussionCursor(cursor storage.DiscussionCursor) string {
	return discussionservice.Cursor(cursor)
}
func (a *API) discussionService() discussionservice.Service {
	return discussionservice.Service{Store: a.store}
}
func (a *API) sessionDiscussion(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityDiscussion(w, r, storage.OperationAuthority(authority), op)
	}
}
func (a *API) discussion(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionDiscussion(w, r, p, "listDiscussion")
}
func (a *API) pendingDiscussion(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	q, err := discussionQuery(r.URL.RawQuery)
	if err != nil || q.Status != "" {
		failure(w, storage.ErrInvalid)
		return
	}
	page, release, err := a.store.PendingDiscussion(r.Context(), storage.OperationAuthority(authority), q)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	type entry struct {
		discussionservice.Item
		ContentID uuid.UUID `json:"content_id"`
		Title     string    `json:"title,omitempty"`
	}
	type response struct {
		Items []entry `json:"items"`
		Next  string  `json:"next,omitempty"`
	}
	out := response{Items: make([]entry, 0, len(page.Comments))}
	for _, c := range page.Comments {
		out.Items = append(out.Items, entry{discussionservice.View(c), c.ContentID, c.ArticleTitle})
	}
	if page.Next != nil {
		out.Next = discussionCursor(*page.Next)
	}
	releaseDiscussion(a, w, r, discussionservice.Result[response]{Data: out, Release: release}, nil, nil)
}

func (a *API) moderateDiscussion(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionDiscussion(w, r, p, "moderateDiscussion")
}
func (a *API) discussionPolicy(w http.ResponseWriter, r *http.Request, p access.Principal) {
	op := "getDiscussionPolicy"
	if r.Method == http.MethodPut {
		op = "setDiscussionPolicy"
	}
	a.sessionDiscussion(w, r, p, op)
}
func releaseDiscussion[T any](a *API, w http.ResponseWriter, r *http.Request, result discussionservice.Result[T], err error, version *int64) {
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := discussionservice.EncodeAndFence(r.Context(), a.discussionService(), result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if version != nil {
		w.Header().Set("ETag", versionTag(*version))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
func releaseDiscussionMutation[T any](a *API, w http.ResponseWriter, r *http.Request, result discussionservice.Mutation[T], err error, settings bool) {
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := discussionservice.EncodeAndFence(r.Context(), a.discussionService(), result.Result)
	if err != nil {
		if result.Release.Committed() {
			problem(w, 503, "outcome-unknown", "The discussion change may have been saved. Reload before retrying.")
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	w.Header().Set("ETag", versionTag(result.Version))
	if result.Conflict {
		status := 412
		if settings {
			status = 409
		}
		problem(w, status, "stale", "Discussion has changed. Reload before saving again.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
func (a *API) authorityDiscussion(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	service := a.discussionService()
	ctx := r.Context()
	id := uuid.Nil
	if op != "getDiscussionSettings" && op != "setDiscussionSettings" {
		var err error
		id, err = uuid.Parse(r.PathValue("id"))
		if err != nil || id == uuid.Nil {
			failure(w, storage.ErrNotFound)
			return
		}
	}
	if _, err := service.Prepare(ctx, authority, op, id); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	switch op {
	case "listDiscussion":
		q, err := discussionservice.ParseQuery(r.URL.RawQuery)
		if err != nil {
			failure(w, err)
			return
		}
		result, err := service.List(ctx, authority, id, q)
		releaseDiscussion(a, w, r, result, err, nil)
	case "getDiscussionPolicy", "setDiscussionPolicy":
		result, err := service.Policy(ctx, authority, op, id)
		if err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		if op == "getDiscussionPolicy" {
			releaseDiscussion(a, w, r, result, nil, &result.Data.Version)
			return
		}
		if err = a.store.FenceOperationRelease(ctx, result.Release); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		if !condition(w, r, result.Data.Version) {
			return
		}
		var input struct {
			CommentsOpen *bool `json:"comments_open"`
		}
		if !decode(w, r, &input, 512) {
			return
		}
		if input.CommentsOpen == nil {
			failure(w, storage.ErrInvalid)
			return
		}
		changed, err := service.WritePolicy(ctx, authority, id, result.Data.Version, *input.CommentsOpen)
		releaseDiscussionMutation(a, w, r, changed, err, false)
	case "moderateDiscussion":
		comment, err := uuid.Parse(r.PathValue("comment"))
		if err != nil || comment == uuid.Nil {
			failure(w, storage.ErrNotFound)
			return
		}
		result, err := service.Comment(ctx, authority, id, comment)
		if err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		if err = a.store.FenceOperationRelease(ctx, result.Release); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		if !condition(w, r, result.Data.Version) {
			return
		}
		var input struct {
			Status storage.DiscussionStatus `json:"status"`
		}
		if !decode(w, r, &input, 512) {
			return
		}
		if !discussionservice.ModerationStatus(input.Status) {
			failure(w, storage.ErrInvalid)
			return
		}
		changed, err := service.Moderate(ctx, authority, id, comment, result.Data.Version, input.Status)
		releaseDiscussionMutation(a, w, r, changed, err, false)
	case "getDiscussionSettings":
		result, err := service.Settings(ctx, authority, op)
		releaseDiscussion(a, w, r, result, err, &result.Data.Version)
	case "setDiscussionSettings":
		expected, ok := requiredVersion(w, r, 0, "discussion settings")
		if !ok {
			return
		}
		var input struct {
			ClientLimit int `json:"client_limit"`
			SiteLimit   int `json:"site_limit"`
		}
		if !decode(w, r, &input, 1<<10) {
			return
		}
		if input.ClientLimit < 1 || input.ClientLimit > 255 {
			problem(w, 422, "client-limit", "Choose 1 to 255 comments per visitor group.")
			return
		}
		if input.SiteLimit < input.ClientLimit || input.SiteLimit > 100000 {
			problem(w, 422, "site-limit", "Choose a site limit from the visitor limit up to 100000.")
			return
		}
		changed, err := service.WriteSettings(ctx, authority, expected, input.ClientLimit, input.SiteLimit)
		releaseDiscussionMutation(a, w, r, changed, err, true)
	default:
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
	}
}
