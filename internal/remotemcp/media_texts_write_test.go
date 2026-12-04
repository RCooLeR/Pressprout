package remotemcp

import "testing"

func TestMediaTextsInput(t *testing.T) {
	valid := `{"version_id":"11111111-1111-1111-1111-111111111111","locale":"uk","if_match":"\"0\"","alt":"Київ","caption":""}`
	if _, _, _, err := parseMediaTexts([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{}`, `{"version_id":"11111111-1111-1111-1111-111111111111","locale":"en","if_match":"\"0\"","alt":null,"caption":""}`, `{"version_id":"11111111-1111-1111-1111-111111111111","locale":"en","if_match":"W/\"0\"","alt":"","caption":""}`, `{"version_id":"11111111-1111-1111-1111-111111111111","locale":"en","if_match":"\"0\"","alt":"","caption":"","admin_email":"x"}`} {
		if _, _, _, err := parseMediaTexts([]byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
