package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/reviewservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) sessionReviewOperation(w http.ResponseWriter, r *http.Request, p access.Principal, op string) {
	if op == "listEditorialReviews" {
		authority, ok := a.draftAuthority(w, r, p)
		if ok {
			a.authorityReviewQueue(w, r, storage.OperationAuthority(authority))
		}
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityReviewOperation(w, r, storage.OperationAuthority(authority), id, op)
}
func (a *API) authorityReviewOperation(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, id uuid.UUID, op string) {
	if op == "listEditorialReviews" {
		a.authorityReviewQueue(w, r, authority)
		return
	}
	if op == "listEditorialReviewComments" || op == "appendEditorialReviewComment" {
		a.authorityReviewComments(w, r, authority, id, op)
		return
	}

	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	prepared, err := a.store.PrepareReviewOperation(r.Context(), authority, op, id)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	var data any
	var result storage.ReviewOperationResult
	status := http.StatusOK
	var tag int64
	if op == "listArticleEditorialReviews" || op == "listEligibleEditorialReviewers" {
		after, limit, parseErr := reviewservice.ParsePage(r.URL.RawQuery)
		if native, ok := errors.AsType[*reviewservice.PageError](parseErr); ok {
			problem(w, 400, native.Category, native.Detail)
			return
		}
		result, err = a.store.ReadReviewOperation(r.Context(), authority, op, id, after, limit+1)
		if err == nil {
			if op == "listArticleEditorialReviews" {
				data = reviewservice.Paginate(result.Reviews, limit, func(v storage.EditorialReview) uuid.UUID { return v.ID })
			} else {
				data = reviewservice.Paginate(result.Reviewers, limit, func(v storage.EditorialReviewer) uuid.UUID { return v.ID })
			}
		}
	} else {
		var revision, expected int64
		var reviewer uuid.UUID
		var decision, note string
		if op == "requestEditorialReview" {
			if err = a.store.FenceReviewRelease(r.Context(), prepared); err != nil {
				editorialAuthorityFailure(w, err)
				return
			}
			if !condition(w, r, prepared.Status.Version) {
				return
			}
			var in reviewservice.Request
			if !decode(w, r, &in, reviewservice.InputLimit) {
				return
			}
			revision, expected, reviewer, note = in.Revision, prepared.Status.Version, in.ReviewerID, in.Note
			status = http.StatusCreated
		} else {
			var ok bool
			revision, ok = revisionNumber(r.PathValue("revision"))
			if !ok {
				failure(w, storage.ErrNotFound)
				return
			}
			expected, ok = reviewCondition(w, r)
			if !ok {
				return
			}
			var in reviewservice.Decision
			if !decode(w, r, &in, reviewservice.InputLimit) {
				return
			}
			decision, note = in.Decision, in.Note
		}
		result, err = reviewservice.Command(r.Context(), a.store, authority, prepared, op, id, revision, expected, reviewer, decision, note)
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			reviewUnknown(w)
			return
		}
		if native, ok := errors.AsType[*reviewservice.CommandError](err); ok {
			if native.ReviewStale {
				w.Header().Set("ETag", versionTag(native.Version))
				problem(w, 412, "stale", "This review has changed. Reload it before deciding again.")
			} else {
				condition(w, r, native.Version)
			}
			return
		}
		if err == nil {
			data = result.Review
			tag = result.Review.Version
		}
	}
	if err != nil {
		if fence := a.store.FenceReviewRelease(r.Context(), prepared); fence != nil {
			editorialAuthorityFailure(w, fence)
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := reviewservice.EncodeAndFence(r.Context(), a.store, result.Access, data)
	if err != nil {
		if result.Access.Release.Committed() {
			reviewUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if tag > 0 {
		w.Header().Set("ETag", versionTag(tag))
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Access.Release)
}
func reviewUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, 503, "outcome-unknown", "The review may have changed. Read its current state before trying again.")
}
