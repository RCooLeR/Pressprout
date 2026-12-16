package httpapi

import (
	"net/http"
	"net/url"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func (a *API) articleDiagnostic(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.CanUseDebugBar() {
		problem(w, http.StatusForbidden, "forbidden", "Public article traces require the debug_bar or settings capability.")
		return
	}
	if a.traces == nil || a.activeTraceEvery() == 0 || a.publicHandler == nil {
		problem(w, http.StatusServiceUnavailable, "diagnostics_disabled", "Request diagnostics are disabled on this instance.")
		return
	}
	if r.URL.RawQuery != "" || r.ContentLength != 0 {
		problem(w, http.StatusBadRequest, "invalid", "A public article trace takes only the content ID in the route.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	status, err := a.store.ContentStatus(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	if status.Trashed || status.PublishedRevision == nil || status.Visibility == nil || *status.Visibility != "public" || status.Path == nil {
		failure(w, storage.ErrNotFound)
		return
	}
	// Build a new in-process request from configured authority and the public
	// pointer. Its headers, user info and query never come from the operator.
	target := url.URL{Scheme: a.publicOrigin.Scheme, Host: a.publicOrigin.Host, Path: *status.Path}
	ctx, probe := diagnostics.ProbeArticle(r.Context(), id)
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, target.String(), nil)
	if err != nil {
		failure(w, err)
		return
	}
	response := &discardDiagnosticResponse{header: make(http.Header), status: http.StatusOK}
	a.publicHandler.ServeHTTP(response, request)
	switch {
	case response.status >= 500:
		problem(w, http.StatusServiceUnavailable, "trace_unavailable", "The public article could not be rendered.")
	case response.status != http.StatusOK || probe.Trace.ID == uuid.Nil || probe.Trace.Outcome != "canonical":
		failure(w, storage.ErrNotFound)
	default:
		writeJSON(w, http.StatusOK, probe.Trace)
	}
}

// An explicit trace returns only diagnostics. Discard internal response bytes
// and headers regardless of how the public handler writes its HEAD response.
type discardDiagnosticResponse struct {
	header http.Header
	status int
}

func (d *discardDiagnosticResponse) Header() http.Header         { return d.header }
func (d *discardDiagnosticResponse) WriteHeader(status int)      { d.status = status }
func (d *discardDiagnosticResponse) Write(p []byte) (int, error) { return len(p), nil }
