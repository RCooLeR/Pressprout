package remotemcp

import "testing"

func TestSchemaDiscoveryArguments(t *testing.T) {
	for _, tc := range []struct{ op, raw string }{{"listTypes", `{}`}, {"listTypes", `{"limit":1}`}, {"typeSchema", `{"type_id":"10000000-0000-4000-8000-000000000001"}`}} {
		if _, err := parseSchemaInput(tc.op, []byte(tc.raw)); err != nil {
			t.Fatal(tc, err)
		}
	}
	for _, tc := range []struct{ op, raw string }{{"listTypes", `{"limit":null}`}, {"listTypes", `{"type_id":"x"}`}, {"typeSchema", `{"type_id":null}`}, {"typeSchema", `{"type_id":"x","limit":1}`}, {"typeSchema", `{"type_id":"x","site_id":"x"}`}, {"typeSchema", `{"type_id":"x","type_id":"x"}`}} {
		if _, err := parseSchemaInput(tc.op, []byte(tc.raw)); err == nil {
			t.Fatal("invalid arguments accepted", tc)
		}
	}
}
