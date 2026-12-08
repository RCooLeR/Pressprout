package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
)

// The same mutation accepts either a Desk session with Origin or a key without
// Origin. A required parameter would make a generated key client unusable.
func TestPersonalKeyOpenAPIOriginContract(t *testing.T) {
	type parameter struct {
		Ref         string `json:"$ref"`
		Name        string `json:"name"`
		In          string `json:"in"`
		Required    bool   `json:"required"`
		Description string `json:"description"`
	}
	var spec struct {
		Paths      map[string]map[string]json.RawMessage
		Components struct{ Parameters map[string]parameter }
	}
	if err := json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	origin := spec.Components.Parameters["origin"]
	if origin.In != "header" || origin.Name != "Origin" || !origin.Required {
		t.Fatal("cookie-only Origin must remain required")
	}
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range catalog.Operations() {
		path := spec.Paths[op.Path]
		var common []parameter
		if raw := path["parameters"]; raw != nil {
			if err := json.Unmarshal(raw, &common); err != nil {
				t.Fatal(err)
			}
		}
		var operation struct{ Parameters []parameter }
		if err := json.Unmarshal(path[strings.ToLower(op.Method)], &operation); err != nil {
			t.Fatal(err)
		}
		key := op.Metadata.MachineHTTP == operationcatalog.PersonalKey
		mutation := op.Method != http.MethodGet && op.Method != http.MethodHead
		count := 0
		for _, p := range append(common, operation.Parameters...) {
			ref := p.Ref
			if ref != "" {
				p = spec.Components.Parameters[strings.TrimPrefix(ref, "#/components/parameters/")]
			}
			if p.In != "header" || !strings.EqualFold(p.Name, "Origin") {
				continue
			}
			count++
			if key {
				if p.Required || ref != "#/components/parameters/sessionOrigin" || p.Description == "" {
					t.Errorf("%s must allow credentials without Origin and describe session requirements", op.ID)
				}
			} else if !p.Required {
				t.Errorf("%s weakened a required Origin header", op.ID)
			}
		}
		if key && mutation && (count != 1 || !slices.Contains(op.Metadata.Preconditions, "admin_origin")) {
			t.Errorf("%s needs one conditional Origin header and the session precondition", op.ID)
		}
	}
}
