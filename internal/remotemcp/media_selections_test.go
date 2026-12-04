package remotemcp

import (
	"github.com/google/uuid"
	"testing"
)

func TestMediaSelectionArguments(t *testing.T) {
	id := uuid.NewString()
	for _, raw := range []string{`{"version_ids":[]}`, `{"version_ids":["bad"]}`, `{"version_ids":null}`, `{"version_ids":["` + id + `"],"admin_email":"x"}`, `{"version_ids":["` + id + `"],"version_ids":["` + id + `"]}`} {
		if _, err := parseMediaSelection("mediaSelectionSummaries", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err := parseMediaSelection("mediaSelectionSummaries", []byte(`{"version_ids":["`+id+`"]}`)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"limit":0}`, `{"limit":101}`, `{"before":"bad"}`, `{"kind":"wrong"}`, `{"admin_email":"x"}`} {
		if _, err := parseMediaSelection("listMediaSelections", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
