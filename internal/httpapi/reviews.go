package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

const reviewRequestBytes = 6*storage.MaxEditorialReviewNoteBytes + 1024

func (a *API) reviewQueue(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		failure(w, storage.ErrReviewForbidden)
		return
	}
	query, ok := reviewQuery(w, r, true)
	if !ok {
		return
	}
	query.SiteID, query.ActorID = a.siteID, p.UserID
	a.reviewPage(w, r, query)
}

func (a *API) articleReviews(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	query, ok := reviewQuery(w, r, false)
	if !ok {
		return
	}
	query.SiteID, query.ActorID, query.ContentID = a.siteID, p.UserID, item.ContentID
	a.reviewPage(w, r, query)
}

func (a *API) reviewPage(w http.ResponseWriter, r *http.Request, query storage.EditorialReviewQuery) {
	limit := query.Limit
	query.Limit++
	items, err := a.store.EditorialReviews(r.Context(), query)
	if err != nil {
		failure(w, err)
		return
	}
	writeUUIDPage(w, items, limit, func(review storage.EditorialReview) uuid.UUID { return review.ID })
}

func (a *API) requestReview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Allows(access.Edit, item.Locale, item.ContentID) {
		failure(w, storage.ErrReviewForbidden)
		return
	}
	if !condition(w, r, item.Version) {
		return
	}
	var in struct {
		Revision   int64     `json:"revision"`
		ReviewerID uuid.UUID `json:"reviewer_id"`
		Note       string    `json:"note"`
	}
	if !decode(w, r, &in, reviewRequestBytes) {
		return
	}
	review, err := a.store.SubmitEditorialReview(r.Context(), storage.EditorialReviewRequest{
		SiteID: a.siteID, ContentID: item.ContentID, ActorID: p.UserID, ReviewerID: in.ReviewerID,
		Revision: in.Revision, ExpectedVersion: item.Version, Note: in.Note,
	})
	if err != nil {
		a.transitionError(w, r, item, err)
		return
	}
	w.Header().Set("ETag", versionTag(review.Version))
	writeJSON(w, http.StatusCreated, review)
}

func (a *API) decideReview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Allows(access.Publish, item.Locale, item.ContentID) {
		failure(w, storage.ErrReviewForbidden)
		return
	}
	revision, ok := revisionNumber(r.PathValue("revision"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	expected, ok := reviewCondition(w, r)
	if !ok {
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if !decode(w, r, &in, reviewRequestBytes) {
		return
	}
	review, err := a.store.DecideEditorialReview(r.Context(), storage.EditorialReviewDecision{
		SiteID: a.siteID, ContentID: item.ContentID, ActorID: p.UserID, Revision: revision,
		ExpectedVersion: expected, Decision: in.Decision, Note: in.Note,
	})
	if errors.Is(err, storage.ErrReviewStale) {
		if review.Version > 0 {
			w.Header().Set("ETag", versionTag(review.Version))
		}
		problem(w, 412, "stale", "This review has changed. Reload it before deciding again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(review.Version))
	writeJSON(w, http.StatusOK, review)
}

func (a *API) reviewComments(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	revision, ok := revisionNumber(r.PathValue("revision"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			Body      string    `json:"body"`
			RequestID uuid.UUID `json:"request_id"`
		}
		if !decode(w, r, &in, reviewRequestBytes) {
			return
		}
		comment, err := a.store.AppendEditorialReviewComment(r.Context(), storage.EditorialReviewCommentInput{
			SiteID: a.siteID, ContentID: item.ContentID, ActorID: p.UserID, Revision: revision,
			Body: in.Body, RequestID: in.RequestID,
		})
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, comment)
		return
	}
	query, ok := reviewQuery(w, r, false)
	if !ok {
		return
	}
	items, err := a.store.EditorialReviewComments(r.Context(), storage.EditorialReviewCommentQuery{
		SiteID: a.siteID, ContentID: item.ContentID, ActorID: p.UserID, Revision: revision,
		After: query.After, Limit: query.Limit + 1,
	})
	if err != nil {
		failure(w, err)
		return
	}
	writeUUIDPage(w, items, query.Limit, func(comment storage.EditorialReviewComment) uuid.UUID { return comment.ID })
}

func (a *API) reviewers(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Allows(access.Edit, item.Locale, item.ContentID) {
		failure(w, storage.ErrReviewForbidden)
		return
	}
	query, ok := reviewQuery(w, r, false)
	if !ok {
		return
	}
	items, err := a.store.EditorialReviewers(r.Context(), a.siteID, p.UserID, item.ContentID, query.After, query.Limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	writeUUIDPage(w, items, query.Limit, func(reviewer storage.EditorialReviewer) uuid.UUID { return reviewer.ID })
}

type uuidPage[T any] struct {
	Items []T       `json:"items"`
	Next  uuid.UUID `json:"next,omitzero"`
}

func paginateUUID[T any](items []T, limit int, id func(T) uuid.UUID) uuidPage[T] {
	page := uuidPage[T]{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.Next = id(page.Items[limit-1])
	}
	if page.Items == nil {
		page.Items = []T{}
	}
	return page
}

func writeUUIDPage[T any](w http.ResponseWriter, items []T, limit int, id func(T) uuid.UUID) {
	writeJSON(w, http.StatusOK, paginateUUID(items, limit, id))
}

func reviewQuery(w http.ResponseWriter, r *http.Request, queue bool) (storage.EditorialReviewQuery, bool) {
	var result storage.EditorialReviewQuery
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, 400, "query", "Invalid query encoding.")
		return result, false
	}
	for name, values := range query {
		if len(values) != 1 || values[0] == "" || (name != "after" && name != "limit" &&
			(!queue || (name != "locale" && name != "pending" && name != "assigned_to_me"))) {
			problem(w, 400, "query", "Invalid review filter.")
			return result, false
		}
	}
	after, limit, ok := pageParams(w, query)
	if !ok {
		return result, false
	}
	result.After, result.Limit = after, limit
	if value := query.Get("locale"); value != "" {
		result.Locale, err = storage.CanonicalLocale(value)
		if err != nil {
			problem(w, 400, "locale", "Invalid review locale.")
			return result, false
		}
	}
	for param, flag := range map[string]*bool{"pending": &result.PendingOnly, "assigned_to_me": &result.AssignedToMe} {
		switch query.Get(param) {
		case "", "false":
		case "true":
			*flag = true
		default:
			problem(w, 400, "query", "Review flags must be true or false.")
			return result, false
		}
	}
	return result, true
}

func reviewCondition(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return requiredVersion(w, r, 1, "review")
}
