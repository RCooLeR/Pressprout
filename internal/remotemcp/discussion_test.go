package remotemcp

import (
	"testing"
)

func TestDiscussionToolArguments(t *testing.T) {
	for _, tc := range []struct{ op, raw string }{
		{"listDiscussion", `{"content_id":"x","limit":101}`},
		{"listDiscussion", `{"content_id":"x","site_id":"x"}`},
		{"listDiscussion", `{"content_id":"x","after":""}`},
		{"moderateDiscussion", `{"content_id":"x","comment_id":"y","if_match":"1","status":"approved","save":true}`},
		{"setDiscussionPolicy", `{"content_id":"x","if_match":"1","comments_open":null}`},
		{"getDiscussionSettings", `{"content_id":"x"}`},
	} {
		if _, err := parseDiscussionInput(tc.op, []byte(tc.raw)); err == nil {
			t.Fatalf("accepted invalid %s arguments", tc.op)
		}
	}
	if _, err := parseDiscussionInput("moderateDiscussion", []byte(`{"content_id":"x","comment_id":"y","if_match":"1","status":"post_trashed"}`)); err == nil {
		t.Fatal("internal transition accepted")
	}
	if _, err := parseDiscussionInput("listDiscussion", []byte(`{"content_id":"x","limit":100,"status":"post_trashed"}`)); err != nil {
		t.Fatal("native status filter rejected")
	}
}
