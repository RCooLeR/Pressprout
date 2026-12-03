package remotemcp

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestReadingTargetToolArguments(t *testing.T) {
	id := uuid.NewString()
	for _, raw := range []string{`{"locale":"en"}`, `{"locale":"en","q":""}`, `{"locale":"en","limit":1000}`, `{"locale":"en","content_id":"` + id + `","kind":"posts-page"}`} {
		if _, err := parseReadingTargetsInput([]byte(raw)); err != nil {
			t.Fatal("valid native target arguments refused", err)
		}
	}
	for _, raw := range []string{`null`, `{}`, `{"locale":"en","q":null}`, `{"locale":"en","limit":null}`, `{"locale":"en","limit":0}`, `{"locale":"en","after":""}`, `{"locale":"en","kind":"page"}`, `{"locale":"en","content_id":"` + id + `","q":""}`, `{"locale":"en","host_id":"` + id + `"}`, `{"locale":"en","site_id":"` + id + `"}`, `{"locale":"en","admin_email":null}`, `{"locale":"en","locale":"uk"}`, strings.Repeat(" ", 64<<10) + `{"locale":"en"}`} {
		if _, err := parseReadingTargetsInput([]byte(raw)); err == nil {
			t.Fatal("invalid target arguments accepted")
		}
	}
	fields, required := readingInputFields("listReadingTargets")
	if len(fields) != 6 || len(required) != 1 || required[0] != "locale" {
		t.Fatal("target tool schema changed native selector vocabulary")
	}
}
