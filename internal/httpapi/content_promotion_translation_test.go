package httpapi

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
)

func TestContentPromotionTranslationOpenAPIContract(t *testing.T) {
	var spec struct {
		Components struct{ Schemas map[string]json.RawMessage }
	}
	if err := json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	var source struct {
		AdditionalProperties bool
		Required             []string
		Properties           map[string]struct {
			Type, Format string
			Minimum      int
		}
	}
	if err := json.Unmarshal(spec.Components.Schemas["ContentPromotionTranslationSource"], &source); err != nil {
		t.Fatal(err)
	}
	if source.AdditionalProperties || len(source.Required) != 3 || !slices.Contains(source.Required, "content_id") || !slices.Contains(source.Required, "revision") || !slices.Contains(source.Required, "version") || source.Properties["content_id"].Type != "string" || source.Properties["content_id"].Format != "uuid" || source.Properties["revision"].Type != "integer" || source.Properties["revision"].Minimum != 1 || source.Properties["version"].Minimum != 1 {
		t.Fatal("typed destination anchor contract changed")
	}
	var input struct {
		Properties struct {
			Targets struct {
				Items struct {
					Properties map[string]map[string]json.RawMessage
				}
			}
		}
	}
	if err := json.Unmarshal(spec.Components.Schemas["ContentPromotionInput"], &input); err != nil {
		t.Fatal(err)
	}
	var reference string
	if err := json.Unmarshal(input.Properties.Targets.Items.Properties["translation_source"]["$ref"], &reference); err != nil {
		t.Fatal(err)
	}
	if reference != "#/components/schemas/ContentPromotionTranslationSource" {
		t.Fatal("existing generic target has no typed optional source")
	}
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"previewContentPromotion", "applyContentPromotion"} {
		operation, ok := catalog.ByID(id)
		if !ok || operation.Metadata.Credential != operationcatalog.CookieSession || operation.Metadata.MachineHTTP != operationcatalog.Unsupported || operation.Metadata.AdminMCP != operationcatalog.Unsupported {
			t.Fatal("language grouping broadened transport authority")
		}
	}
}
