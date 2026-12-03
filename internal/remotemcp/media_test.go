package remotemcp

import (
	"github.com/google/uuid"
	"testing"
)

func TestMediaInputContract(t *testing.T) {
	file := uuid.NewString()
	for _, raw := range []string{`{}`, `{"limit":1,"before":"` + file + `","view":"files","type":"image","month":"2026-12","unattached":"true","prefix":"map"}`} {
		if _, err := parseMediaInput("listMedia", []byte(raw)); err != nil {
			t.Fatalf("valid list rejected: %s", raw)
		}
	}
	if _, err := parseMediaInput("listMediaVersions", []byte(`{"file_id":"`+file+`"}`)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ op, raw string }{
		{"listMedia", `{"file_id":"` + file + `"}`}, {"listMedia", `{"limit":null}`},
		{"listMedia", `{"limit":1,"limit":2}`}, {"listMedia", `{"limit":101}`},
		{"listMedia", `{"site_id":"` + file + `"}`}, {"listMedia", `{"type":"bad"}`},
		{"listMediaVersions", `{}`}, {"listMediaVersions", `{"file_id":"invalid"}`},
		{"listMediaVersions", `{"file_id":"` + file + `","view":"files"}`},
	} {
		if _, err := parseMediaInput(tc.op, []byte(tc.raw)); err == nil {
			t.Fatalf("invalid input accepted: %s", tc.raw)
		}
	}
}
