package httpserver

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const discussionMaxBodyBytes = 3*(storage.DiscussionAuthorMaxBytes+storage.DiscussionBodyMaxBytes) + 256

type discussionSubmitter interface {
	SubmitDiscussion(context.Context, storage.DiscussionSubmission) error
}

func discussionForm(contentID, parentID uuid.UUID) (*rendering.DiscussionForm, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}
	return discussionFormForRequest(contentID, parentID, id), nil
}

func discussionFormForRequest(contentID, parentID, requestID uuid.UUID) *rendering.DiscussionForm {
	form := &rendering.DiscussionForm{Action: discussionPath(contentID), RequestID: requestID.String(),
		AuthorNameLimit: storage.DiscussionAuthorMaxBytes, BodyLimit: storage.DiscussionBodyMaxBytes}
	if parentID != uuid.Nil {
		form.ParentID = parentID.String()
	}
	return form
}

func (h *discussionHandler) submitDiscussion(w http.ResponseWriter, r *http.Request, contentID uuid.UUID) {
	if h.submitter == nil || r.URL.RawQuery != "" || r.URL.ForceQuery {
		publicError(w, r, http.StatusNotFound)
		return
	}
	if status := h.commandOrigins.Check(w, r, h.origin.String(), discussionResultMediaType); status != 0 {
		publicError(w, r, status)
		return
	}
	contentAPIVary(w.Header(), "Accept")
	sub, status := parseDiscussionSubmission(w, r)
	if status != 0 {
		publicError(w, r, status)
		return
	}
	sub.SiteID, sub.HostID, sub.ContentID = h.site, h.host, contentID
	sub.ClientIP = ClientIP(r)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result := classifyDiscussionSubmission(h.submitter.SubmitDiscussion(ctx, sub))
	if result.Status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", strconv.Itoa(result.RetryAfter))
	}
	if wantsDiscussionResult(r) {
		// Text validation can fail before storage checks the target. Native error
		// rendering checks the public thread; retain that eligibility boundary
		// without rereading or replacing a successful or uncertain commit result.
		if result.Status == http.StatusUnprocessableEntity {
			if _, err := h.reader.ReadPublicDiscussion(ctx, h.site, h.host, contentID, nil, 1); err != nil {
				if errors.Is(err, storage.ErrNotFound) {
					result = classifyDiscussionSubmission(storage.ErrNotFound)
				} else {
					result = discussionSubmissionOutcome{Status: http.StatusServiceUnavailable, Problem: "The discussion is temporarily unavailable. Retry with the original request ID and unchanged values."}
				}
			}
		}
		writeDiscussionResult(w, sub.RequestID, result)
		return
	}
	if result.Accepted {
		policy := readAddressPolicyOrFallback(ctx, h.reader, h.site, h.host)
		w.Header().Set("Location", policyGardenPrefix(policy)+discussionPath(contentID)+"?submitted=1")
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	if result.Status == http.StatusNotFound {
		publicError(w, r, result.Status)
		return
	}
	if result.Status == http.StatusConflict {
		h.readDiscussion(w, r, contentID, result.Status, result.ProblemKey, nil)
		return
	}
	retry := discussionFormForRequest(contentID, sub.ParentID, sub.RequestID)
	if result.ProblemKey == "discussion.parent-unavailable" {
		var err error
		retry, err = discussionForm(contentID, uuid.Nil)
		if err != nil {
			publicError(w, r, http.StatusServiceUnavailable)
			return
		}
		retry.NewComment = true
	}
	retry.AuthorName, retry.Body = sub.AuthorName, sub.Body
	// Keep the original request identity and values after an uncertain result.
	h.readDiscussion(w, r, contentID, result.Status, result.ProblemKey, retry)
}

func parseDiscussionSubmission(w http.ResponseWriter, r *http.Request) (storage.DiscussionSubmission, int) {
	var sub storage.DiscussionSubmission
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return sub, http.StatusUnsupportedMediaType
	}
	if r.ContentLength > discussionMaxBodyBytes {
		return sub, http.StatusRequestEntityTooLarge
	}
	body := http.MaxBytesReader(w, r.Body, discussionMaxBodyBytes)
	defer body.Close()
	raw, err := io.ReadAll(body)
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		return sub, http.StatusRequestEntityTooLarge
	}
	if err != nil {
		return sub, http.StatusBadRequest
	}
	fields, err := url.ParseQuery(string(raw))
	if err != nil || len(fields) != 4 || len(fields["request_id"]) != 1 || len(fields["parent_id"]) != 1 ||
		len(fields["author_name"]) != 1 || len(fields["body"]) != 1 {
		return sub, http.StatusBadRequest
	}
	request := fields.Get("request_id")
	sub.RequestID, err = uuid.Parse(request)
	if err != nil || sub.RequestID == uuid.Nil || sub.RequestID.String() != request {
		return sub, http.StatusBadRequest
	}
	if parent := fields.Get("parent_id"); parent != "" {
		sub.ParentID, err = uuid.Parse(parent)
		if err != nil || sub.ParentID == uuid.Nil || sub.ParentID.String() != parent {
			return sub, http.StatusBadRequest
		}
	}
	sub.AuthorName, sub.Body = fields.Get("author_name"), fields.Get("body")
	if !utf8.ValidString(sub.AuthorName) || !utf8.ValidString(sub.Body) {
		return sub, http.StatusBadRequest
	}
	return sub, 0
}
