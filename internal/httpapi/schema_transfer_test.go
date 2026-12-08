package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSchemaTransferRejectsInvalidRequests(t *testing.T) {
	site, typeID := uuid.New(), uuid.New()
	api := &API{siteID: site, store: &storage.Store{}}
	operator := access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin}
	editor := operator
	editor.Role = access.Editor
	definition := `{"type_id":"` + typeID.String() + `","namespace":"site","key":"post","label":"Post","fields":[]}`
	badKind := strings.Replace(definition, `"fields":[]`, `"fields":[{"id":"`+uuid.NewString()+`","kind":"unsupported","key":"field"}]`, 1)
	for _, test := range []struct {
		name    string
		handler authenticated
		role    access.Principal
		body    string
		want    int
	}{
		{"editor create", api.createType, editor, definition, 403},
		{"editor export", api.exportSchema, editor, "", 403},
		{"editor import", api.importSchema, editor, "", 403},
		{"mismatched site", api.createType, operator, strings.Replace(definition, `"fields":[]`, `"site_id":"`+uuid.NewString()+`","fields":[]`, 1), 422},
		{"unsupported field kind", api.createType, operator, badKind, 422},
		{"unsupported transfer version", api.importSchema, operator, `{"format":"pressprout.schema","version":2,"source_schema_version":1,"definition":` + definition + `}`, 422},
		{"unsupported imported field kind", api.importSchema, operator, `{"format":"pressprout.schema","version":1,"source_schema_version":1,"definition":` + badKind + `}`, 422},
		{"unsupported transfer member", api.importSchema, operator, `{"format":"pressprout.schema","version":1,"source_schema_version":1,"definition":` + definition + `,"script":"x"}`, 400},
		{"oversized import envelope", api.importSchema, operator, strings.Repeat(" ", storage.MaxSchemaTransferBytes+1), 413},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/types", strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			test.handler(w, req, test.role)
			if w.Code != test.want || w.Header().Get("Content-Type") != "application/problem+json" {
				t.Fatalf("expected problem response %d, got %d and %s", test.want, w.Code, w.Body.String())
			}
		})
	}
}

func TestSchemaTransferConflictProblem(t *testing.T) {
	w := httptest.NewRecorder()
	id := uuid.New()
	writeSchemaConflict(w, storage.SchemaImportPlan{TypeID: uuid.New(), CurrentVersion: 4,
		Conflicts: []storage.SchemaConflict{{Code: "field_removed", FieldID: &id}}})
	var result schemaTransferReceipt
	if err := json.NewDecoder(w.Body).Decode(&result); err != nil || w.Code != 409 || result.Action != "conflict" ||
		result.ProblemStatus != 409 || result.CurrentVersion != 4 || len(result.Conflicts) != 1 ||
		result.Conflicts[0].FieldID == nil || *result.Conflicts[0].FieldID != id {
		t.Fatalf("expected versioned conflict problem, got %+v (%v)", result, err)
	}
}

func TestSchemaTransferExportIsAcceptedByImportDecoder(t *testing.T) {
	source, destination, target := uuid.New(), uuid.New(), uuid.New()
	field := storage.FieldDefinition{ID: uuid.New(), Key: "title", Kind: "text", Label: "History & records"}
	status := storage.TypeSchemaStatus{Version: 12, Definition: storage.TypeDefinition{
		SiteID: source, TypeID: uuid.New(), Namespace: "site", Key: "post", Label: "Post", Fields: []storage.FieldDefinition{field},
	}}
	export := httptest.NewRecorder()
	writeJSON(export, http.StatusOK, storage.NewSchemaEnvelope(status))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/types/import", export.Body)
	request.Header.Set("Content-Type", export.Header().Get("Content-Type"))
	var input schemaTransferRequest
	if !decode(httptest.NewRecorder(), request, &input, storage.MaxSchemaTransferBytes) {
		t.Fatal("the import decoder rejected the compact export")
	}
	def, err := input.Destination(destination, target)
	if err != nil || input.SourceSchemaVersion != status.Version || def.SiteID != destination || def.TypeID != target ||
		len(def.Fields) != 1 || def.Fields[0] != field {
		t.Fatalf("schema transfer did not preserve the definition and remap its scope: %v", err)
	}
}
