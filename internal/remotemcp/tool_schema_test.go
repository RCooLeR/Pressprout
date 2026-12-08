package remotemcp

import (
	"encoding/json"
	"fmt"
	"testing"
)

// strictSchemaProblems lists what a strict JSON Schema reader, such as the
// Anthropic API behind Claude clients, rejects in a tool's input schema:
// a required member that is not an array of strings, or properties that are
// not an object.
func strictSchemaProblems(schema any, path string) []string {
	var problems []string
	switch node := schema.(type) {
	case map[string]any:
		if required, ok := node["required"]; ok {
			list, isList := required.([]any)
			if !isList {
				problems = append(problems, fmt.Sprintf("%s/required is %v, not an array", path, required))
			}
			for _, name := range list {
				if _, isText := name.(string); !isText {
					problems = append(problems, fmt.Sprintf("%s/required holds %v", path, name))
				}
			}
		}
		if properties, ok := node["properties"]; ok {
			if _, isObject := properties.(map[string]any); !isObject {
				problems = append(problems, path+"/properties is not an object")
			}
		}
		for key, value := range node {
			problems = append(problems, strictSchemaProblems(value, path+"/"+key)...)
		}
	case []any:
		for i, value := range node {
			problems = append(problems, strictSchemaProblems(value, fmt.Sprintf("%s/%d", path, i))...)
		}
	}
	return problems
}

func TestConsentInputSchemaIsStrict(t *testing.T) {
	fields, required := consentInputFields("setConsentSettings")
	raw, err := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "properties": fields, "required": required})
	if err != nil {
		t.Fatal(err)
	}
	var schema any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if problems := strictSchemaProblems(schema, "schema"); len(problems) > 0 {
		t.Fatalf("setConsentSettings input schema: %v", problems)
	}
}
