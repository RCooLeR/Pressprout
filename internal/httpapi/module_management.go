package httpapi

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/modules"
	"pressprout/internal/storage"
	"pressprout/pkg/extension"
)

func (a *API) registerModuleManagement() {
	a.mux.HandleFunc("POST /api/v1/modules/management/{id}", a.auth(a.moduleManagement))
	a.mux.HandleFunc("GET /api/v1/modules/aggregates/{aggregate}/{record}", a.auth(a.moduleAggregate))
}

func (a *API) managementAuthority(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.ModuleManagementAuthority, bool) {
	token, ok := a.moduleOperator(w, r, p)
	if !ok {
		return storage.ModuleManagementAuthority{}, false
	}
	authority, err := modules.ManagementSessionAuthority(a.siteID, p.UserID, token)
	if err != nil {
		moduleManagementFailure(w, err)
		return authority, false
	}
	return authority, true
}

func (a *API) moduleManagement(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.managementAuthority(w, r, p)
	if !ok {
		return
	}
	var request struct {
		RecordID        uuid.UUID       `json:"record_id"`
		RequestID       uuid.UUID       `json:"request_id"`
		ExpectedVersion *int64          `json:"expected_version"`
		Payload         json.RawMessage `json:"payload"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extension.MaxAggregateBytes+4096))
	if err != nil || jsonv2.Unmarshal(raw, &request, jsonv2.RejectUnknownMembers(true)) != nil || request.ExpectedVersion == nil {
		problem(w, http.StatusBadRequest, "input", "Supply one bounded unambiguous management request.")
		return
	}
	in := storage.ModuleManagementRequest{Command: r.PathValue("id"), RecordID: request.RecordID, RequestID: request.RequestID, ExpectedVersion: *request.ExpectedVersion, Payload: request.Payload}
	ctx := r.Context()
	if a.traces != nil && a.traceEvery > 0 && (a.traceEvery == 1 || a.moduleActionRequests.Add(1)%a.traceEvery == 0) {
		ctx = a.traces.BeginModuleAction(ctx, a.siteID)
	}
	receipt, err := a.modules.RunManagement(ctx, authority, in)
	if a.traces != nil && a.traceEvery > 0 {
		a.traces.FinishModuleAction(ctx, err)
	}
	if err != nil {
		moduleManagementFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, receipt)
}

func (a *API) moduleAggregate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.managementAuthority(w, r, p)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("record"))
	if err != nil || id == uuid.Nil || id.String() != r.PathValue("record") || r.URL.RawQuery != "" {
		problem(w, http.StatusBadRequest, "input", "Supply one canonical record UUID.")
		return
	}
	record, err := a.modules.ReadAggregate(r.Context(), authority, r.PathValue("aggregate"), id)
	if err != nil {
		moduleManagementFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, record)
}

func moduleManagementFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrModuleManagementForbidden):
		problem(w, http.StatusForbidden, "forbidden", "An active unrestricted operator is required.")
	case errors.Is(err, storage.ErrAggregatePurged):
		problem(w, http.StatusGone, "gone", "This aggregate identity was purged.")
	case errors.Is(err, extension.ErrManagementFailed):
		problem(w, http.StatusUnprocessableEntity, "module-computation", "The module could not compute this management change.")
	default:
		moduleActionFailure(w, err)
	}
}
