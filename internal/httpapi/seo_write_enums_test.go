package httpapi

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/machineops"
)

func TestSEOWriteOpenAPIExactEnums(t *testing.T) {
	var doc any
	if err := json.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	all, perCall := []string{}, []string{}
	for _, definition := range machineops.Definitions() {
		all = append(all, definition.ID)
		if definition.BindingKind == "per_call" {
			perCall = append(perCall, definition.ID)
		}
	}
	slices.Sort(all)
	slices.Sort(perCall)
	count := 0
	var walk func(any, string)
	walk = func(value any, path string) {
		switch node := value.(type) {
		case map[string]any:
			if values, ok := node["enum"].([]any); ok {
				ids := []string{}
				contains := false
				for _, v := range values {
					str, ok := v.(string)
					if !ok {
						return
					}
					ids = append(ids, str)
					if str == "listTranslations" {
						contains = true
					}
				}
				if contains {
					expected := perCall
					if strings.Contains(path, "PersonalIntegrationKey") {
						expected = all
					}
					slices.Sort(ids)
					if !reflect.DeepEqual(ids, expected) {
						t.Fatal("exact operation enum differs from implemented registry", path)
					}
					count++
				}
			}
			for key, child := range node {
				walk(child, path+"/"+key)
			}
		case []any:
			for _, child := range node {
				walk(child, path)
			}
		}
	}
	walk(doc, "")
	// Capability scopes replaced the operation lists in the consent and key schemas;
	// any operation enum that returns must still match the registry exactly.
	_ = count
}
