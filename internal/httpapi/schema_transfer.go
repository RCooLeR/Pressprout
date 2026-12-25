package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type schemaTransferRequest struct {
	storage.SchemaEnvelope
	TargetTypeID uuid.UUID `json:"target_type_id,omitempty"`
	Preview      bool      `json:"preview,omitempty"`
}

type schemaTransferReceipt struct {
	storage.SchemaImportPlan
	ProblemType   string `json:"type,omitempty"`
	ProblemTitle  string `json:"title,omitempty"`
	ProblemStatus int    `json:"status,omitempty"`
}

func requireSchemaOperator(w http.ResponseWriter, p access.Principal) bool {
	if p.Access.Site(access.Settings) {
		return true
	}
	problem(w, http.StatusForbidden, "forbidden", "Schema creation and transfer require an administrator.")
	return false
}

func (a *API) createType(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !requireSchemaOperator(w, p) {
		return
	}
	var def storage.TypeDefinition
	if !decode(w, r, &def, storage.MaxSchemaTransferBytes) {
		return
	}
	if def.SiteID != uuid.Nil && def.SiteID != a.siteID {
		failure(w, storage.ErrInvalid)
		return
	}
	def.SiteID = a.siteID
	if def.TypeID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			failure(w, err)
			return
		}
		def.TypeID = id
	}
	if err := a.store.CreateType(r.Context(), def); err != nil {
		if errors.Is(err, storage.ErrConflict) {
			problem(w, http.StatusConflict, "type-registration-conflict", "A content type already uses that ID or namespace and key.")
			return
		}
		failure(w, err)
		return
	}
	setCreatedSchemaHeaders(w, def.TypeID)
	writeJSON(w, http.StatusCreated, storage.TypeSchemaStatus{Version: 1, Definition: def})
}

func (a *API) exportSchema(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !requireSchemaOperator(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	current, err := a.store.TypeSchemaStatus(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	encoded, err := storage.NewSchemaEnvelope(current).Encode()
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(current.Version))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="pressprout-schema-`+id.String()+`.json"`)
	_, _ = w.Write(encoded)
}

func (a *API) importSchema(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !requireSchemaOperator(w, p) {
		return
	}
	var input schemaTransferRequest
	if !decode(w, r, &input, storage.MaxSchemaTransferBytes) {
		return
	}
	def, err := input.Destination(a.siteID, input.TargetTypeID)
	if errors.Is(err, storage.ErrSchemaFormat) {
		problem(w, http.StatusUnprocessableEntity, "schema-format", "Select a supported Pressprout schema export.")
		return
	}
	if err != nil {
		problem(w, http.StatusUnprocessableEntity, "schema-definition", err.Error())
		return
	}

	ctx := r.Context()
	plan, err := a.store.PlanSchemaImport(ctx, def)
	if err != nil {
		failure(w, err)
		return
	}
	if plan.CurrentVersion > 0 {
		w.Header().Set("ETag", versionTag(plan.CurrentVersion))
	}
	if input.Preview {
		plan.Schema = nil
		writeJSON(w, http.StatusOK, plan)
		return
	}

	supplied := len(r.Header.Values("If-Match")) != 0
	if plan.CurrentVersion > 0 && supplied && !condition(w, r, plan.CurrentVersion) {
		return
	}
	if plan.Action == "conflict" {
		writeSchemaConflict(w, plan)
		return
	}
	if plan.Action == "create" && supplied {
		problem(w, http.StatusPreconditionFailed, "stale", "The selected destination type no longer exists.")
		return
	}
	if plan.CurrentVersion > 0 && !supplied && !condition(w, r, plan.CurrentVersion) {
		return
	}

	// The shared write checks the actual destination again, including a
	// concurrent creation or a version change after an unchanged preview.
	result, err := a.store.ApplySchemaImport(ctx, def, plan.CurrentVersion)
	switch {
	case plan.Action == "create" && (errors.Is(err, storage.ErrSchemaVersionMismatch) || errors.Is(err, storage.ErrConflict)):
		// A create-only request that lost the registration race retains the
		// v1 registration conflict response and exposes no destination details.
		plan.Conflicts = []storage.SchemaConflict{{Code: "registration_conflict"}}
		writeSchemaConflict(w, plan)
	case errors.Is(err, storage.ErrSchemaVersionMismatch):
		if result.CurrentVersion > 0 {
			w.Header().Set("ETag", versionTag(result.CurrentVersion))
		}
		problem(w, http.StatusPreconditionFailed, "stale", "This version has changed. Reload it before saving again.")
	case errors.Is(err, storage.ErrConflict):
		if result.CurrentVersion > 0 {
			w.Header().Set("ETag", versionTag(result.CurrentVersion))
		}
		writeSchemaConflict(w, result)
	case err != nil:
		failure(w, err)
	default:
		if result.Action == "create" {
			setCreatedSchemaHeaders(w, def.TypeID)
			writeJSON(w, http.StatusCreated, result)
			return
		}
		w.Header().Set("ETag", versionTag(result.Schema.Version))
		writeJSON(w, http.StatusOK, result)
	}
}

func setCreatedSchemaHeaders(w http.ResponseWriter, typeID uuid.UUID) {
	w.Header().Set("Location", "/api/v1/types/"+typeID.String())
	w.Header().Set("ETag", versionTag(1))
}

func writeSchemaConflict(w http.ResponseWriter, plan storage.SchemaImportPlan) {
	plan.Action = "conflict"
	plan.Schema = nil
	receipt := schemaTransferReceipt{
		SchemaImportPlan: plan,
		ProblemType:      "urn:pressprout:problem:schema-conflict",
		ProblemTitle:     "The schema cannot be imported into the selected destination.",
		ProblemStatus:    http.StatusConflict,
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusConflict)
	json.NewEncoder(w).Encode(receipt)
}
