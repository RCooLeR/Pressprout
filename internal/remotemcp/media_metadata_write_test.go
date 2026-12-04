package remotemcp

import "testing"

func TestMediaMetadataWriteInput(t *testing.T) {
	version := "11111111-1111-1111-1111-111111111111"
	for _, raw := range []string{`null`, `{}`, `{"version_id":"` + version + `","if_match":"W/\"0\"","description":"x"}`, `{"version_id":"` + version + `","if_match":"\"0\"","description":null}`, `{"version_id":"` + version + `","if_match":"\"0\"","description":"x","creator":"x"}`, `{"version_id":"` + version + `","if_match":"\"0\"","description":"x","description":"y"}`} {
		if _, _, _, err := parseMediaMetadataWrite([]byte(raw), "setImageDescription"); err == nil {
			t.Fatal("accepted invalid description input")
		}
	}
	raw := `{"version_id":"` + version + `","if_match":"\"0\"","description":""}`
	if _, _, _, err := parseMediaMetadataWrite([]byte(raw), "setImageDescription"); err != nil {
		t.Fatal(err)
	}
	raw = `{"version_id":"` + version + `","if_match":"\"0\"","territory":"UA","credit":"Credit","valid_from":null,"expires_at":null}`
	if _, _, _, err := parseMediaMetadataWrite([]byte(raw), "saveMediaRights"); err != nil {
		t.Fatal(err)
	}
}
