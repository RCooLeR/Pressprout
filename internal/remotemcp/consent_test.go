package remotemcp

import (
	"strings"
	"testing"
)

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
	vendors := `{"if_match":"\"0\"","enabled":true,"notices":{},"choice_ttl_days":1,"receipt_retention_days":1,` +
		`"services":[{"id":"tag-manager","name":"Tags","description":"Tags","provider":"Google","category":"analytics","kind":"gtm","tag_id":"GTM-ABC123","policy_url":"https://example.com","storage":[]}],` +
		`"vendors":{"mode":"advanced","google":{"ga4_delivery":"gtm","wait_for_update_ms":500}}}`
	input, err := parseConsentInput("setConsentSettings", []byte(vendors))
	if err != nil || input.Vendors == nil || input.Vendors.Google.GA4Delivery != "gtm" || input.Services[0].TagID != "GTM-ABC123" {
		t.Fatalf("vendor settings: %+v %v", input.Vendors, err)
	}
	if _, err := parseConsentInput("setConsentSettings", []byte(strings.Replace(valid, `"regional":null`, `"vendors":null`, 1))); err != nil {
		t.Fatal("nullable vendor settings rejected", err)
	}
	fields, _ := consentInputFields("setConsentSettings")
	if _, ok := fields["vendors"]; !ok {
		t.Fatal("vendor settings missing from the tool schema")
	}
	if _, err := parseConsentInput("getConsentSettings", []byte(`{"admin_email":"x"}`)); err == nil {
		t.Fatal("read accepted unknown input")
	}
}
