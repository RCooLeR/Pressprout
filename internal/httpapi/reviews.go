package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/reviewservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const reviewRequestBytes = 6*storage.MaxEditorialReviewNoteBytes + 1024

func (a *API) reviewQueue(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale) {
		failure(w, storage.ErrReviewForbidden)
		return
	}
	a.sessionReviewOperation(w, r, p, "listEditorialReviews")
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

func (a *API) assignReview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionReviewOperation(w, r, p, "reassignEditorialReview")
}

func (a *API) decideReview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionReviewOperation(w, r, p, "decideEditorialReview")
}

func (a *API) reviewComments(w http.ResponseWriter, r *http.Request, p access.Principal) {
	op := "listEditorialReviewComments"
	if r.Method == http.MethodPost {
		op = "appendEditorialReviewComment"
	}
	a.sessionReviewOperation(w, r, p, op)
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
	query, err := reviewservice.ParseQuery(r.URL.RawQuery, queue)
	if native, ok := errors.AsType[*reviewservice.PageError](err); ok {
		problem(w, 400, native.Category, native.Detail)
		return query, false
	}
	return query, err == nil
}

func reviewCondition(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return requiredVersion(w, r, 1, "review")
}
