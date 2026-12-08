package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/measurementservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) registerMeasurement() {
	a.mux.HandleFunc("GET /api/v1/measurement/settings", a.auth(a.measurementSettings))
	a.mux.HandleFunc("PUT /api/v1/measurement/settings", a.auth(a.measurementSettings))
}
func (a *API) measurementSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	op := "getMeasurementSettings"
	if r.Method == http.MethodPut {
		op = "setMeasurementSettings"
	}
	a.authorityMeasurement(w, r, storage.OperationAuthority(authority), op)
}
func measurementUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	w.Header().Del("Content-Length")
	problem(w, http.StatusServiceUnavailable, "outcome-unknown", "Measurement settings may have been saved. Read them before retrying.")
}
func (a *API) authorityMeasurement(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	service := measurementservice.Service{Store: a.store, CurrentTheme: a.currentTheme}
	var result measurementservice.Result
	var err error
	if op == "getMeasurementSettings" {
		result, err = service.Read(r.Context(), authority)
	} else if op == "setMeasurementSettings" {
		if _, err = a.store.PrepareSiteOperation(r.Context(), authority, op); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		expected, ok := requiredVersion(w, r, 0, "measurement settings")
		if !ok {
			return
		}
		var input measurementservice.Input
		if !decode(w, r, &input, measurementservice.BodyLimit) {
			return
		}
		var conflict bool
		result, conflict, err = service.Write(r.Context(), authority, expected, input)
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			measurementUnknown(w)
			return
		}
		if errors.Is(err, storage.ErrInvalid) {
			problem(w, 422, "measurement", "Choose whether to enable measurement and provide a valid GA4 ID.")
			return
		}
		if err == nil && conflict {
			if err = a.store.FenceOperationRelease(r.Context(), result.Release); err != nil {
				editorialAuthorityFailure(w, err)
				return
			}
			w.Header().Set("ETag", versionTag(result.Data.Version))
			problem(w, http.StatusConflict, "stale", "Measurement settings changed. Reload before saving.")
			return
		}
	} else {
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
		return
	}
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := measurementservice.EncodeAndFence(r.Context(), service, result, false)
	if err != nil {
		if result.Release.Committed() {
			measurementUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	w.Header().Set("ETag", versionTag(result.Data.Version))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
