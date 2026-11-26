package httpapi

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

const formSubmissionsPath = "/api/v1/form-submissions"

var receiptFormKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type formReceiptView struct {
	FormKey      string     `json:"form_key"`
	SubmissionID uuid.UUID  `json:"submission_id"`
	Locale       string     `json:"locale"`
	CreatedAt    time.Time  `json:"created_at"`
	ContentID    *uuid.UUID `json:"content_id,omitempty"`
}

type formReceiptField struct {
	Label string `json:"label"`
	Value any    `json:"value"`
}

func formReceiptSummary(receipt storage.ReviewFormReceipt) formReceiptView {
	return formReceiptView{FormKey: receipt.FormKey, SubmissionID: receipt.ID, Locale: receipt.Locale,
		CreatedAt: receipt.CreatedAt, ContentID: receipt.ContentID}
}

func (a *API) registerFormSubmissions() {
	a.mux.HandleFunc("GET "+formSubmissionsPath, a.formReview(a.listFormSubmissions))
	a.mux.HandleFunc("GET "+formSubmissionsPath+"/{key}/{id}", a.formReview(a.getFormSubmission))
	a.mux.HandleFunc("POST "+formSubmissionsPath+"/{key}/{id}/draft", a.formReview(a.promoteFormSubmission))
}

func canReviewForms(p access.Principal) bool {
	return p.Allows(access.ReviewForms, p.Locale, uuid.Nil)
}

func (a *API) formReview(next authenticated) http.HandlerFunc {
	handler := a.auth(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		if !canReviewForms(p) {
			formReviewFailure(w, storage.ErrForbidden)
			return
		}
		next(w, r, p)
	})
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		handler(w, r)
	}
}

func formReviewFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrForbidden) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot perform this action on form submissions.")
		return
	}
	failure(w, err)
}

func parseFormReceiptTarget(key, value string) (uuid.UUID, bool) {
	id, err := uuid.Parse(value)
	return id, receiptFormKey.MatchString(key) && err == nil && id != uuid.Nil && id.String() == value
}

func formReceiptPage(w http.ResponseWriter, r *http.Request) (*storage.FormReceiptCursor, int, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["after"]) > 1 || len(query["limit"]) > 1 {
		problem(w, http.StatusBadRequest, "query", "Invalid pagination query.")
		return nil, 0, false
	}
	limit := 50
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 {
			problem(w, http.StatusBadRequest, "limit", "Invalid page size.")
			return nil, 0, false
		}
	}
	var after *storage.FormReceiptCursor
	if query.Has("after") {
		cursor := query.Get("after")
		if len(cursor) > base64.RawURLEncoding.EncodedLen(100) {
			problem(w, http.StatusBadRequest, "cursor", "Invalid page cursor.")
			return nil, 0, false
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
		key, value, _ := strings.Cut(string(raw), ":")
		id, valid := parseFormReceiptTarget(key, value)
		if err != nil || !valid || base64.RawURLEncoding.EncodeToString(raw) != cursor {
			problem(w, http.StatusBadRequest, "cursor", "Invalid page cursor.")
			return nil, 0, false
		}
		after = &storage.FormReceiptCursor{FormKey: key, ID: id}
	}
	return after, min(100, limit), true
}

func (a *API) listFormSubmissions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	after, limit, ok := formReceiptPage(w, r)
	if !ok {
		return
	}
	rows, err := a.store.ListFormReceipts(r.Context(), a.siteID, p.UserID, after, limit+1)
	if err != nil {
		formReviewFailure(w, err)
		return
	}
	var page struct {
		Items      []formReceiptView `json:"items"`
		NextCursor string            `json:"next_cursor,omitempty"`
	}
	page.Items = make([]formReceiptView, 0, min(limit, len(rows)))
	for _, row := range rows[:min(limit, len(rows))] {
		page.Items = append(page.Items, formReceiptSummary(row))
	}
	if len(rows) > limit {
		last := rows[limit-1]
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(last.FormKey + ":" + last.ID.String()))
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) getFormSubmission(w http.ResponseWriter, r *http.Request, p access.Principal) {
	key := r.PathValue("key")
	id, ok := parseFormReceiptTarget(key, r.PathValue("id"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	receipt, err := a.store.ReviewFormSubmission(r.Context(), a.siteID, p.UserID, key, id)
	if err != nil {
		formReviewFailure(w, err)
		return
	}
	receipt.Values, err = a.store.VisibleEditorialValues(r.Context(), a.siteID, receipt.TypeID, string(p.Role), receipt.Values)
	if err != nil {
		formReviewFailure(w, err)
		return
	}
	labels := make(map[uuid.UUID]string, len(receipt.Fields))
	for _, field := range receipt.Fields {
		label := field.Label
		if label == "" {
			label = field.Key
		}
		labels[field.ID] = label
	}
	fields := make([]formReceiptField, 0, len(receipt.Values))
	for _, entry := range receipt.Values {
		label := labels[entry.FieldID]
		if label == "" {
			label = entry.FieldID.String()
		}
		fields = append(fields, formReceiptField{Label: label, Value: formReceiptValue(entry)})
	}
	writeJSON(w, http.StatusOK, struct {
		formReceiptView
		Fields []formReceiptField `json:"fields"`
	}{formReceiptSummary(receipt.ReviewFormReceipt), fields})
}

func formReceiptValue(value storage.FieldValue) any {
	if value.State == "null" {
		return nil
	}
	switch value.Kind {
	case "text":
		return value.Text
	case "integer":
		if value.Integer != nil {
			return strconv.FormatInt(*value.Integer, 10)
		}
		return nil
	case "decimal":
		return value.Decimal
	case "date":
		return value.Date
	case "boolean":
		return value.Boolean
	case "json":
		return value.JSON
	default:
		return nil
	}
}

func (a *API) promoteFormSubmission(w http.ResponseWriter, r *http.Request, p access.Principal) {
	key := r.PathValue("key")
	id, ok := parseFormReceiptTarget(key, r.PathValue("id"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	var in storage.PromoteFormSubmissionInput
	if !decode(w, r, &in, 4096) {
		return
	}
	contentID, created, err := a.store.PromoteFormSubmission(r.Context(), a.siteID, p.UserID, key, id, in)
	if err != nil {
		formReviewFailure(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]uuid.UUID{"content_id": contentID})
}
