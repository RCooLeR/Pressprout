package httpapi

import (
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
	a.sessionReviewOperation(w, r, p, "listArticleEditorialReviews")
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
	a.sessionReviewOperation(w, r, p, "requestEditorialReview")
}

func (a *API) decideReview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionReviewOperation(w, r, p, "decideEditorialReview")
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
	a.sessionReviewOperation(w, r, p, "listEligibleEditorialReviewers")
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
