package remotemcp

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/reviewservice"
)

func TestEditorialReviewToolArguments(t *testing.T) {
	id := uuid.NewString()
	for _, tc := range []struct{ op, raw string }{
		{"listArticleEditorialReviews", `{"content_id":"` + id + `"}`},
		{"listEligibleEditorialReviewers", `{"content_id":"` + id + `","limit":101}`},
		{"requestEditorialReview", `{"content_id":"` + id + `","revision":1,"if_match":"\"1\""}`},
		{"decideEditorialReview", `{"content_id":"` + id + `","revision":1,"if_match":"\"1\"","decision":"approved"}`},
	} {
		if _, err := parseReviewInput(tc.op, []byte(tc.raw)); err != nil {
			t.Fatal("valid review input rejected", tc.op, err)
		}
	}
	for _, raw := range []string{`null`, `{}`, `{"content_id":null}`, `{"content_id":"` + id + `","revision":null,"if_match":"x"}`, `{"content_id":"` + id + `","revision":1,"if_match":"x","reviewer_id":null}`, `{"content_id":"` + id + `","revision":1,"if_match":"x","reviewer_id":""}`, `{"content_id":"` + id + `","revision":1,"if_match":"x","actor_id":"` + id + `"}`, `{"content_id":"` + id + `","revision":1,"if_match":"x","admin_email":null}`, `{"content_id":"` + id + `","content_id":"` + id + `"}`, strings.Repeat(" ", 64<<10) + `{}`} {
		if _, err := parseReviewInput("requestEditorialReview", []byte(raw)); err == nil {
			t.Fatal("invalid review input accepted")
		}
	}
	if _, err := parseReviewInput("listArticleEditorialReviews", []byte(`{"content_id":"`+id+`","revision":1}`)); err == nil {
		t.Fatal("read accepted write members")
	}
	raw := `{"content_id":"` + id + `","revision":1,"if_match":"x","note":"` + strings.Repeat("x", reviewservice.InputLimit) + `"}`
	if _, err := parseReviewInput("requestEditorialReview", []byte(raw)); err == nil {
		t.Fatal("native body bound widened")
	}
}
