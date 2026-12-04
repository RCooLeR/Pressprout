package remotemcp

import (
	"github.com/google/uuid"
	"testing"
)

func TestMediaMetadataArguments(t *testing.T) {
	id := uuid.NewString()
	for _, test := range []struct {
		op, raw string
		valid   bool
	}{
		{"listMediaMonths", `{}`, true},
		{"listMediaMonths", `null`, false},
		{"listMediaMonths", `{"site_id":"` + id + `"}`, false},
		{"getImageDescription", `{"version_id":"` + id + `"}`, true},
		{"getImageDescription", `{"version_id":"` + id + `","territory":"GLOBAL"}`, false},
		{"getImageDescription", `{"version_id":null}`, false},
		{"getImageDescription", `{}`, false},
		{"getImageDescription", `{"version_id":"` + id + `","version_id":"` + id + `"}`, false},
		{"getMediaRights", `{"version_id":"` + id + `","territory":"UA"}`, true},
		{"getMediaRights", `{"version_id":"` + id + `","territory":"ua"}`, false},
		{"getMediaRights", `{"version_id":"` + id + `","territory":""}`, false},
		{"getMediaRights", `{"version_id":"` + id + `","limit":1}`, false},
		{"listMediaRightsHistory", `{"version_id":"` + id + `","before":2,"limit":1}`, true},
		{"listMediaRightsHistory", `{"version_id":"` + id + `","before":0}`, false},
		{"listMediaRightsHistory", `{"version_id":"` + id + `","before":1.5}`, false},
		{"listMediaRightsHistory", `{"version_id":"` + id + `","limit":101}`, false},
		{"listMediaRightsHistory", `{"version_id":"` + id + `","limit":null}`, false},
		{"listMediaRightsHistory", `{"version_id":"` + id + `","admin_email":"a@example.test"}`, false},
	} {
		_, err := parseMediaMetadata(test.op, []byte(test.raw))
		if (err == nil) != test.valid {
			t.Fatalf("%s %s: %v", test.op, test.raw, err)
		}
	}
}
