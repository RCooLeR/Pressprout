package remotemcp

import (
	"strings"
	"testing"
)

func TestSearchSettingsToolArguments(t *testing.T) {
	for _, raw := range []string{`{}`, `{"if_match":"\"0\"","mode":"runtime"}`, `{"if_match":"\"1\"","mode":"keyword","profile_id":""}`, `{"if_match":"\"1\"","mode":"hybrid","profile_id":"` + strings.Repeat("a", 64) + `"}`} {
		op := "setSearchSettings"
		if raw == "{}" {
			op = "getSearchSettings"
		}
		if _, err := parseSearchSettingsInput(op, []byte(raw)); err != nil {
			t.Fatal("valid native Search fields refused", err)
		}
	}
	for _, raw := range []string{`null`, `{}`, `{"mode":"keyword"}`, `{"if_match":"\"0\"","mode":"hybrid"}`, `{"if_match":"\"0\"","mode":"keyword","profile_id":"other"}`, `{"if_match":"\"0\"","mode":"hybrid","profile_id":"bad"}`, `{"if_match":"\"0\"","mode":"keyword","mode":"runtime"}`, `{"if_match":"\"0\"","mode":"keyword","admin_email":null}`, `{"if_match":"\"0\"","mode":"keyword","host_id":"other"}`, `{"if_match":"\"0\"","mode":"keyword","origin":"http://private"}`, `{"if_match":"\"0\"","mode":"keyword","token":"secret"}`, strings.Repeat(" ", 1024) + `{}`} {
		if _, err := parseSearchSettingsInput("setSearchSettings", []byte(raw)); err == nil {
			t.Fatal("invalid Search tool arguments accepted")
		}
	}
	for _, raw := range []string{`null`, `{"mode":"keyword"}`, `{"admin_email":null}`} {
		if _, err := parseSearchSettingsInput("getSearchSettings", []byte(raw)); err == nil {
			t.Fatal("Search read accepted arguments")
		}
	}
	fields, required := searchSettingsInputFields("setSearchSettings")
	if len(fields) != 3 || len(required) != 2 {
		t.Fatal("Search tools gained configuration selectors")
	}
}
