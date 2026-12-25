package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The outbox receipt is durable on every publication. Sampling controls only
// the optional request timing held on the serving instance.
func (a *API) beginPublicationTrace(r *http.Request) (context.Context, *diagnostics.Capture) {
	ctx := r.Context()
	every := a.activeTraceEvery()
	if a.traces == nil || every == 0 || (every > 1 && a.publicationRequests.Add(1)%every != 0) {
		return ctx, nil
	}
	return a.traces.Begin(ctx, a.siteID, r.Method, r.URL.EscapedPath())
}

func (a *API) sendPublication(w http.ResponseWriter, data article, capture *diagnostics.Capture, eventID uuid.UUID, outcome string, revision int64) {
	data.PublicationEventID = eventID
	if traceID := capture.Publication(eventID, outcome, revision, data.Generation); traceID != uuid.Nil {
		// Publish the complete sample before handing its ID to the caller.
		a.traces.Finish(capture)
		w.Header().Set("Pressprout-Trace-ID", traceID.String())
	}
	sendArticle(w, http.StatusOK, data)
}

func (a *API) publicationEvent(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Worker diagnostics require a site-wide operator grant.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		problem(w, http.StatusBadRequest, "invalid", "A publication event UUID is required.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["after"]) > 1 {
		problem(w, http.StatusBadRequest, "cursor", "Invalid delivery cursor.")
		return
	}
	status, err := a.store.PublicationEventStatus(r.Context(), a.siteID, id, query.Get("after"))
	if errors.Is(err, storage.ErrInvalid) {
		problem(w, http.StatusBadRequest, "cursor", "Invalid delivery cursor.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
