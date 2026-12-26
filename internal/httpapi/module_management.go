package httpapi

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

func (a *API) registerModuleManagement() {
	a.mux.HandleFunc("GET /api/v1/content/{id}/module-block-targets/{block}", a.auth(a.moduleBlockTargets))
	a.mux.HandleFunc("GET /api/v1/modules/admin", a.auth(a.moduleAdmin))
	a.mux.HandleFunc("POST /api/v1/modules/management/{id}", a.auth(a.moduleManagement))
	a.mux.HandleFunc("GET /api/v1/modules/aggregates/{aggregate}/{record}", a.auth(a.moduleAggregate))
	a.mux.HandleFunc("GET /api/v1/modules/aggregates/{aggregate}", a.auth(a.moduleAggregateList))
}

func (a *API) managementAuthority(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.ModuleManagementAuthority, bool) {
	return a.managementAuthorityFor(w, r, p, "", false)
}

func (a *API) managementAuthorityFor(w http.ResponseWriter, r *http.Request, p access.Principal, operation string, command bool) (storage.ModuleManagementAuthority, bool) {
	if a.modules == nil {
		problem(w, http.StatusNotFound, "not-found", "The module action was not found.")
		return storage.ModuleManagementAuthority{}, false
	}
	allowed := p.Access.Site(access.Settings)
	if !allowed {
		if operation == "" {
			allowed = a.modules.HasAnyAdminAccess(p.Access)
		} else {
			reqCap := a.modules.RequiredCapability(operation, command)
			allowed = reqCap != storage.CapSettings && p.Access.Anywhere(reqCap)
		}
	}
	if !allowed {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot run operator module actions.")
		return storage.ModuleManagementAuthority{}, false
	}
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return storage.ModuleManagementAuthority{}, false
	}
	authority, err := modules.ManagementSessionAuthority(a.siteID, p.UserID, cookie.Value)
	if err != nil {
		moduleManagementFailure(w, err)
		return authority, false
	}
	values := r.Header.Values("X-Pressprout-Module-Context")
	if len(values) > 0 {
		parts := strings.Split(values[0], "/")
		if len(values) != 1 || len(parts) != 3 || len(r.Header.Values("X-Pressprout-Module-Package")) != 1 {
			problem(w, http.StatusBadRequest, "input", "Supply one complete module context precondition.")
			return authority, false
		}
		site, siteErr := uuid.Parse(parts[0])
		actor, actorErr := uuid.Parse(parts[1])
		generation, genErr := strconv.ParseInt(parts[2], 10, 64)
		if siteErr != nil || actorErr != nil || genErr != nil || site == uuid.Nil || actor == uuid.Nil || site.String() != parts[0] || actor.String() != parts[1] || generation < 1 || strconv.FormatInt(generation, 10) != parts[2] {
			problem(w, http.StatusBadRequest, "input", "Supply one canonical module context precondition.")
			return authority, false
		}
		authority.ExpectedSiteID, authority.ExpectedActorID, authority.ExpectedGeneration = site, actor, generation
		if site != a.siteID || actor != p.UserID {
			problem(w, http.StatusPreconditionFailed, "module-context", "The authenticated desk context changed.")
			return authority, false
		}
	}
	return authority, true
}

func (a *API) moduleManagement(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.managementAuthorityFor(w, r, p, r.PathValue("id"), true)
	if !ok {
		return
	}
	if !a.checkAdminPackage(w, r, r.PathValue("id"), true) {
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
	every := a.activeTraceEvery()
	if a.traces != nil && every > 0 && (every == 1 || a.moduleActionRequests.Add(1)%every == 0) {
		ctx = a.traces.BeginModuleAction(ctx, a.siteID)
	}
	receipt, err := a.modules.RunManagement(ctx, authority, in)
	if a.traces != nil && every > 0 {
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
	authority, ok := a.managementAuthorityFor(w, r, p, r.PathValue("aggregate"), false)
	if !ok {
		return
	}
	if !a.checkAdminPackage(w, r, r.PathValue("aggregate"), false) {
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
	case errors.Is(err, extension.ErrPublicAggregateTooLarge):
		problem(w, http.StatusUnprocessableEntity, "public-view-too-large", "The public view exceeds the size limit. Reduce its content before publishing.")
	case errors.Is(err, extension.ErrManagementFailed):
		problem(w, http.StatusUnprocessableEntity, "module-computation", "The module could not compute this management change.")
	default:
		moduleActionFailure(w, err)
	}
}
