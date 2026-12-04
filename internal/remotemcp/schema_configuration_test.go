package remotemcp

import "testing"

func TestSchemaConfigurationArguments(t *testing.T) {
	for _, tc := range []struct {
		op, raw string
		valid   bool
	}{
		{"getTypeSettings", `{"type_id":"11111111-2222-4333-8444-55555555555a"}`, true},
		{"getFieldGroup", `{"location":"options","key":"contact"}`, true},
		{"getFieldGroup", `{"location":"users","key":"profile"}`, true},
		{"getFieldGroup", `{"location":"tag","key":"details"}`, true},
		{"getFieldGroup", `{"location":"category","key":"details"}`, true},
		{"getTypeSettings", `{"type_id":"11111111-2222-4333-8444-55555555555A"}`, false},
		{"getTypeSettings", `{"type_id":null}`, false},
		{"getTypeSettings", `{"type_id":"11111111-2222-4333-8444-55555555555a","admin_email":null}`, false},
		{"getFieldGroup", `{"location":"options","location":"users","key":"contact"}`, false},
		{"getFieldGroup", `{"location":"network","key":"contact"}`, false},
		{"getFieldGroup", `{"location":"users","key":"../profile"}`, false},
		{"getFieldGroup", `{"location":"users","key":null}`, false},
		{"getFieldGroup", `{"location":"users","key":"profile","locale":"en"}`, false},
		{"getFieldGroup", "null", false}, {"getTypeSettings", "{}", false}, {"getFieldGroup", "[]", false}, {"unknown", "{}", false},
	} {
		_, err := parseSchemaConfiguration(tc.op, []byte(tc.raw))
		if (err == nil) != tc.valid {
			t.Errorf("%s %s valid=%v: %v", tc.op, tc.raw, tc.valid, err)
		}
	}
}
