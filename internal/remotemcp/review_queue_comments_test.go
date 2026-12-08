package remotemcp

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/reviewservice"
)

func TestReviewQueueCommentToolArguments(t *testing.T) {
	id := uuid.NewString()
	rid := uuid.NewString()
	for _, tc := range []struct{ op, raw string }{
		{"listEditorialReviews", `{}`}, {"listEditorialReviews", `{"pending":false,"assigned_to_me":true,"locale":"uk-ua","limit":200}`},
		{"listEditorialReviewComments", `{"content_id":"` + id + `","revision":2}`},
		{"appendEditorialReviewComment", `{"content_id":"` + id + `","revision":2,"request_id":"` + rid + `","body":"note"}`},
	} {
		if _, err := parseReviewQueueCommentInput(tc.op, []byte(tc.raw)); err != nil {
			t.Fatal("valid input rejected", tc.op, err)
		}
	}
	for _, tc := range []struct{ op, raw string }{
		{"listEditorialReviews", `null`}, {"listEditorialReviews", `{"pending":null}`}, {"listEditorialReviews", `{"pending":"true"}`}, {"listEditorialReviews", `{"content_id":"` + id + `"}`}, {"listEditorialReviews", `{"host":"caller"}`}, {"listEditorialReviews", `{"limit":1,"limit":2}`},
		{"listEditorialReviewComments", `{"content_id":"` + id + `","revision":null}`},
		{"appendEditorialReviewComment", `{"content_id":"` + id + `","revision":1,"body":"note"}`},
		{"appendEditorialReviewComment", `{"content_id":"` + id + `","revision":1,"request_id":null,"body":"note"}`},
		{"appendEditorialReviewComment", `{"content_id":"` + id + `","revision":1,"request_id":"` + rid + `","body":null}`},
		{"appendEditorialReviewComment", `{"content_id":"` + id + `","revision":1,"request_id":"` + rid + `","body":"note","if_match":"x"}`},
		{"appendEditorialReviewComment", `{"content_id":"` + id + `","revision":1,"request_id":"` + rid + `","body":"note","admin_email":"x"}`},
		{"appendEditorialReviewComment", `{"content_id":"` + id + `","revision":1,"request_id":"` + rid + `","body":"` + strings.Repeat("x", reviewservice.InputLimit) + `"}`},
		{"listEditorialReviews", strings.Repeat(" ", 64<<10) + `{}`},
	} {
		if _, err := parseReviewQueueCommentInput(tc.op, []byte(tc.raw)); err == nil {
			t.Fatal("invalid input accepted", tc.op)
		}
	}
}
