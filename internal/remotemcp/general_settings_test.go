package remotemcp

import (
	"strings"
	"testing"
)

func TestGeneralSettingsToolArguments(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"if_match":"\"0\"","time_zone":"UTC","date_format":"Y","time_format":"H","week_start":null}`, `{"if_match":"\"0\"","time_zone":"UTC","time_zone":"Europe/Kyiv","date_format":"Y","time_format":"H","week_start":1}`, `{"site_id":"other"}`, `{"admin_email":null}`, `{"admin_email":""}`, `{"admin_email":"owner@example.com"}`, `{"unknown":true}`, strings.Repeat(" ", 8<<10) + `{}`} {
		if _, err := parseGeneralSettingsInput("setGeneralSettings", []byte(raw)); err == nil {
			t.Fatal("invalid delegated General arguments accepted")
		}
	}
	valid := `{"if_match":"\"0\"","time_zone":"UTC","date_format":"Y-m-d","time_format":"H:i","week_start":0}`
	if _, err := parseGeneralSettingsInput("setGeneralSettings", []byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{`,"admin_email":null`, `,"admin_email":""`, `,"admin_email":"owner@example.com"`} {
		if _, err := parseGeneralSettingsInput("setGeneralSettings", []byte(strings.TrimSuffix(valid, "}")+suffix+"}")); err == nil {
			t.Fatal("delegated input accepted administration email")
		}
	}
	if _, err := parseGeneralSettingsInput("getGeneralSettings", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := parseGeneralSettingsInput("getGeneralSettings", []byte(`{"admin_email":null}`)); err == nil {
		t.Fatal("read accepted administration email")
	}
	fields, _ := generalSettingsInputFields("setGeneralSettings")
	if _, ok := fields["admin_email"]; ok {
		t.Fatal("tool schema offers administration email")
	}
}
