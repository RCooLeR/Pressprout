package remotemcp

import (
	"strings"
	"testing"
)

func TestRevisionRestorationArguments(t *testing.T) {
	valid := `{"content_id":"10000000-0000-4000-8000-000000000001","revision":1,"expected_version":2}`
	if _, err := parseRevisionRestoration([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `[]`, `{}`, strings.Replace(valid, `"revision":1`, `"revision":null`, 1), strings.Replace(valid, `"revision":1`, `"revision":0`, 1), strings.Replace(valid, `"revision":1`, `"revision":1,"revision":2`, 1), strings.Replace(valid, `"revision":1`, `"revision":1,"title":"override"`, 1), strings.Replace(valid, `"revision":1`, `"revision":1,"admin_email":null`, 1), strings.Repeat(" ", 64<<10) + valid} {
		if _, err := parseRevisionRestoration([]byte(raw)); err == nil {
			t.Fatal("invalid restoration arguments accepted", raw[:min(128, len(raw))])
		}
	}
	fields, required := revisionRestorationFields()
	if len(fields) != 3 || len(required) != 3 {
		t.Fatal("restoration admitted mutable payload input")
	}
}
