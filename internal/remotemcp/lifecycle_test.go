package remotemcp

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestLifecycleToolArguments(t *testing.T) {
	id := uuid.NewString()
	valid := `{"content_id":"` + id + `","if_match":"\"7\""}`
	_, version, err := parseLifecycleInput([]byte(valid))
	if err != nil || version != 7 {
		t.Fatal("valid lifecycle input rejected")
	}
	for _, raw := range []string{`null`, `{}`, `{"content_id":"` + id + `"}`, `{"content_id":null,"if_match":"x"}`, `{"content_id":"` + id + `","if_match":null}`, `{"content_id":"` + id + `","if_match":"\"0\""}`, `{"content_id":"` + id + `","if_match":"W/\"7\""}`, `{"content_id":"` + id + `","if_match":"\"07\""}`, `{"content_id":"` + id + `","if_match":"\"7\"","state":"active"}`, `{"content_id":"` + id + `","if_match":"\"7\"","actor_id":"` + id + `"}`, `{"content_id":"` + id + `","if_match":"\"7\"","admin_email":null}`, `{"content_id":"` + id + `","if_match":"\"7\"","admin_email":""}`, `{"content_id":"` + id + `","if_match":"\"7\"","purge":true}`, `{"content_id":"` + id + `","if_match":"\"7\"","if_match":"\"7\""}`, strings.Repeat(" ", 64<<10) + valid} {
		if _, _, err := parseLifecycleInput([]byte(raw)); err == nil {
			t.Fatal("invalid lifecycle input accepted")
		}
	}
}
