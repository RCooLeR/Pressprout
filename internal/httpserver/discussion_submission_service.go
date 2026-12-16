package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

const discussionResultMediaType = "application/vnd.pressprout.discussion+json"

// Both hosted and independent visitor presentations use one outcome mapping;
// admission, normalization, receipt replay and moderation stay in storage.
type discussionSubmissionOutcome struct {
	Status              int
	ProblemKey, Problem string
	Accepted, Restart   bool
	RetryAfter          int
}

func classifyDiscussionSubmission(err error) discussionSubmissionOutcome {
	switch {
	case err == nil:
		return discussionSubmissionOutcome{Status: http.StatusOK, Accepted: true}
	case errors.Is(err, storage.ErrNotFound):
		return discussionSubmissionOutcome{Status: http.StatusNotFound, Problem: "This discussion is unavailable."}
	case errors.Is(err, storage.ErrDiscussionDuplicate):
		return discussionSubmissionOutcome{Status: http.StatusConflict, ProblemKey: "discussion.duplicate", Problem: "We already received this comment. You do not need to submit it again."}
	case errors.Is(err, storage.ErrDiscussionParentUnavailable):
		return discussionSubmissionOutcome{Status: http.StatusUnprocessableEntity, ProblemKey: "discussion.parent-unavailable", Problem: "The comment you replied to is unavailable. To submit a separate comment, clear the reply target and use a new request ID."}
	case errors.Is(err, storage.ErrConflict):
		return discussionSubmissionOutcome{Status: http.StatusConflict, ProblemKey: "discussion.conflict", Problem: "This request conflicts with a previous submission. Start a new response.", Restart: true}
	case errors.Is(err, storage.ErrInvalid):
		return discussionSubmissionOutcome{Status: http.StatusUnprocessableEntity, ProblemKey: "discussion.invalid", Problem: "Check the author name, comment and reply target."}
	case errors.Is(err, storage.ErrDiscussionRateLimited):
		seconds := 600
		if limited, ok := errors.AsType[*storage.DiscussionRateLimitError](err); ok {
			seconds = limited.RetryAfter
		}
		return discussionSubmissionOutcome{Status: http.StatusTooManyRequests, ProblemKey: "discussion.rate-limit", Problem: "Too many comments. Try again after the indicated delay.", RetryAfter: seconds}
	default:
		return discussionSubmissionOutcome{Status: http.StatusServiceUnavailable, ProblemKey: "discussion.retry", Problem: "The result is uncertain. Retry with the original request ID and unchanged values."}
	}
}

func wantsDiscussionResult(r *http.Request) bool {
	values := r.Header.Values("Accept")
	return len(values) == 1 && values[0] == discussionResultMediaType
}

func writeDiscussionResult(w http.ResponseWriter, requestID uuid.UUID, result discussionSubmissionOutcome) {
	response := struct {
		Accepted  bool   `json:"accepted,omitempty"`
		RequestID string `json:"request_id,omitempty"`
		Problem   string `json:"problem,omitempty"`
		Restart   *bool  `json:"restart,omitempty"`
	}{Accepted: result.Accepted, Problem: result.Problem}
	if result.Status == http.StatusConflict {
		response.Restart = &result.Restart
	}
	if result.Accepted {
		response.RequestID = requestID.String()
	}
	w.Header().Set("Content-Type", discussionResultMediaType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(result.Status)
	_ = json.NewEncoder(w).Encode(response)
}
