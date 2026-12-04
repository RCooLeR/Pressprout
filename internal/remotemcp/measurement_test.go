package remotemcp

import "testing"

func TestMeasurementInputContracts(t *testing.T) {
	for _, raw := range []string{`{}`, `{"if_match":"\"0\"","enabled":false,"measurement_id":""}`, `{"if_match":"\"1\"","enabled":true,"measurement_id":"G-TEST123"}`} {
		op := "setMeasurementSettings"
		if raw == "{}" {
			op = "getMeasurementSettings"
		}
		if _, err := parseMeasurementInput(op, []byte(raw)); err != nil {
			t.Fatalf("valid %s: %v", raw, err)
		}
	}
	for _, raw := range []string{`null`, `[]`, `{"enabled":true}`, `{"if_match":"\"0\"","enabled":null,"measurement_id":""}`, `{"if_match":"\"0\"","enabled":true,"measurement_id":""}`, `{"if_match":"\"0\"","enabled":false,"measurement_id":null}`, `{"if_match":"\"0\"","enabled":false,"measurement_id":"","admin_email":"x"}`, `{"if_match":"\"0\"","enabled":false,"enabled":true,"measurement_id":""}`} {
		if _, err := parseMeasurementInput("setMeasurementSettings", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err := parseMeasurementInput("getMeasurementSettings", []byte(`{"enabled":false}`)); err == nil {
		t.Fatal("read accepted write fields")
	}
}
