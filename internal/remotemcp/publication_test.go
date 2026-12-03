package remotemcp

import "testing"

func TestPublicationInputGrammar(t *testing.T) {
	valid := []struct{ op, body string }{
		{"publish", `{"content_id":"11111111-1111-4111-8111-111111111111","if_match":"\"1\"","revision":1,"path":"/story","visibility":"public"}`},
		{"unpublish", `{"content_id":"11111111-1111-4111-8111-111111111111","if_match":"\"2\""}`},
	}
	for _, tc := range valid {
		if _, err := parsePublicationInput(tc.op, []byte(tc.body)); err != nil {
			t.Errorf("%s: %v", tc.op, err)
		}
	}
	invalid := []struct{ op, body string }{
		{"unpublish", `{"content_id":"11111111-1111-4111-8111-111111111111","if_match":"x","visibility":"public"}`},
		{"publish", `{"content_id":"11111111-1111-4111-8111-111111111111","if_match":"x","revision":1,"path":"/a","visibility":null}`},
		{"publish", `{"content_id":"11111111-1111-4111-8111-111111111111","if_match":"x","revision":1,"path":"/a","path":"/b","visibility":"public"}`},
	}
	for _, tc := range invalid {
		if _, err := parsePublicationInput(tc.op, []byte(tc.body)); err == nil {
			t.Errorf("accepted %s", tc.body)
		}
	}
}
