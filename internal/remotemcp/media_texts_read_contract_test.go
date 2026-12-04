package remotemcp

import (
	"strings"
	"testing"
)

func TestMediaTextsReadInputContract(t *testing.T) {
	valid := `{"version_id":"11111111-1111-1111-1111-111111111111","locale":"fr"}`
	if _, _, err := parseMediaTextsRead([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `{}`, `{"version_id":"11111111-1111-1111-1111-111111111111","locale":null}`, `{"version_id":"11111111-1111-1111-1111-111111111111","locale":"fr","locale":"en"}`, `{"version_id":"11111111-1111-1111-1111-111111111111","locale":"fr","if_match":"x"}`, `{"version_id":"00000000-0000-0000-0000-000000000000","locale":"fr"}`, strings.Repeat(" ", 4097)} {
		if _, _, err := parseMediaTextsRead([]byte(raw)); err == nil {
			t.Fatal("accepted invalid media text read")
		}
	}
}
