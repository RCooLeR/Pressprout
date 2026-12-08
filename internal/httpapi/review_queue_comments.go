package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/reviewservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authorityReviewQueue(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	prepared, err := a.store.PrepareReviewQueue(r.Context(), authority)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	query, err := reviewservice.ParseQuery(r.URL.RawQuery, true)
	if native, ok := errors.AsType[*reviewservice.PageError](err); ok {
		problem(w, 400, native.Category, native.Detail)
		return
	}
	limit := query.Limit
	query.Limit++
	result, err := a.store.ReadReviewQueue(r.Context(), authority, query)
	if err != nil {
		if fence := a.store.FenceReviewQueueRelease(r.Context(), prepared); fence != nil {
			editorialAuthorityFailure(w, fence)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	data := reviewservice.Paginate(result.Items, limit, func(v storage.EditorialReview) uuid.UUID { return v.ID })
	body, err := reviewservice.EncodeQueueAndFence(r.Context(), a.store, result, data)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Access.Release)
}
func (a *API) authorityReviewComments(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, id uuid.UUID, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	// Resolve source authority before target-dependent revision errors or body reads.
	target, err := a.store.PrepareReviewOperation(r.Context(), authority, op, id)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	revision, ok := revisionNumber(r.PathValue("revision"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	prepared, err := a.store.PrepareReviewComment(r.Context(), authority, op, id, revision)
	if err != nil {
		if fence := a.store.FenceReviewRelease(r.Context(), target); fence != nil {
			editorialAuthorityFailure(w, fence)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	var result storage.ReviewCommentResult
	var data any
	status := http.StatusOK
	if op == "appendEditorialReviewComment" {
		var input reviewservice.CommentInput
		if !decode(w, r, &input, reviewservice.InputLimit) {
			return
		}
		result, err = reviewservice.AppendComment(r.Context(), a.store, authority, prepared, id, revision, input)
		status = http.StatusCreated
		data = result.Comment
	} else {
		after, limit, parseErr := reviewservice.ParsePage(r.URL.RawQuery)
		if native, ok := errors.AsType[*reviewservice.PageError](parseErr); ok {
			problem(w, 400, native.Category, native.Detail)
			return
		}
		result, err = a.store.ReadReviewCommentsOperation(r.Context(), authority, id, revision, after, limit+1)
		data = reviewservice.Paginate(result.Items, limit, func(v storage.EditorialReviewComment) uuid.UUID { return v.ID })
	}
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		reviewCommentUnknown(w)
		return
	}
	if err != nil {
		if fence := a.store.FenceReviewCommentRelease(r.Context(), prepared); fence != nil {
			editorialAuthorityFailure(w, fence)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	a.releaseReviewComments(w, r, result, data, status)
}
func (a *API) releaseReviewComments(w http.ResponseWriter, r *http.Request, result storage.ReviewCommentResult, data any, status int) {
	body, err := reviewservice.EncodeCommentAndFence(r.Context(), a.store, result, data)
	if err != nil {
		if result.Access.Target.Release.Committed() {
			reviewCommentUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Access.Target.Release)
}
func reviewCommentUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, 503, "outcome-unknown", "The comment may have been saved. Retry only with the same request ID, target review and body.")
}
