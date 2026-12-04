package remotemcp

import "testing"

func TestConsentInputRejectsUnknownAndNull(t *testing.T) {
	for _, raw := range []string{`null`, `{"admin_email":"x"}`, `{"enabled":null}`, `{"enabled":true,"enabled":false}`, `{"if_match":"\"0\"","enabled":true,"notices":{"en":{"unknown":"x"}},"choice_ttl_days":1,"receipt_retention_days":1,"services":[]}`} {
		if _, err := parseConsentInput("setConsentSettings", []byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	valid := `{"if_match":"\"0\"","enabled":true,"notices":{},"choice_ttl_days":1,"receipt_retention_days":1,"services":[],"regional":null}`
	if _, err := parseConsentInput("setConsentSettings", []byte(valid)); err != nil {
		t.Fatal("native nullable regional setting rejected", err)
	}
	if _, err := parseConsentInput("getConsentSettings", []byte(`{"admin_email":"x"}`)); err == nil {
		t.Fatal("read accepted unknown input")
	}
}
