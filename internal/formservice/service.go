// Package formservice shares private submission review across admin transports.
package formservice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

const BodyLimit = 4 << 20

var formKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type Receipt struct {
	FormKey      string     `json:"form_key"`
	SubmissionID uuid.UUID  `json:"submission_id"`
	Locale       string     `json:"locale"`
	CreatedAt    time.Time  `json:"created_at"`
	ContentID    *uuid.UUID `json:"content_id,omitempty"`
}
type Field struct {
	Label string `json:"label"`
	Value any    `json:"value"`
}
type Page struct {
	Items      []Receipt `json:"items"`
	NextCursor string    `json:"next_cursor,omitempty"`
}
type Detail struct {
	Receipt
	Fields []Field `json:"fields"`
}
type Result struct {
	Data    any
	Release storage.FormReviewRelease
}

func ParseTarget(key, value string) (uuid.UUID, bool) {
	id, err := uuid.Parse(value)
	return id, formKey.MatchString(key) && err == nil && id != uuid.Nil && id.String() == value
}

// Filter narrows submissions to one form and to site dates: Start is included, End is not.
type Filter struct {
	FormKey, Start, End string
}

// PageQuery is one page of the submissions a filter matches.
type PageQuery struct {
	Filter
	After *storage.FormReceiptCursor
	Limit int
}

var filterNames = []string{"form_key", "start", "end"}

// ParseFilter accepts only the filter's own parameters.
func ParseFilter(query url.Values) (Filter, error) {
	return parseFilter(query, filterNames)
}

func parseFilter(query url.Values, allowed []string) (Filter, error) {
	for key, values := range query {
		if !slices.Contains(allowed, key) || len(values) != 1 || values[0] == "" {
			return Filter{}, storage.ErrInvalid
		}
	}
	filter := Filter{FormKey: query.Get("form_key"), Start: query.Get("start"), End: query.Get("end")}
	if filter.FormKey != "" && !formKey.MatchString(filter.FormKey) {
		return Filter{}, storage.ErrInvalid
	}
	for _, date := range []string{filter.Start, filter.End} {
		if date == "" {
			continue
		}
		if day, err := time.Parse(time.DateOnly, date); err != nil || day.Year() < 1 {
			return Filter{}, storage.ErrInvalid
		}
	}
	// Dates of this form sort as text.
	if filter.Start != "" && filter.End != "" && filter.Start >= filter.End {
		return Filter{}, storage.ErrInvalid
	}
	return filter, nil
}

// Resolve reads the dates in the site time zone.
func (f Filter) Resolve(ctx context.Context, store *storage.Store, site uuid.UUID) (storage.FormReceiptFilter, error) {
	return store.FormReceiptPeriod(ctx, site, f.FormKey, f.Start, f.End)
}

func ParsePage(query url.Values) (PageQuery, error) {
	filter, err := parseFilter(query, append([]string{"after", "limit"}, filterNames...))
	if err != nil {
		return PageQuery{}, err
	}
	limit := 50
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 {
			return PageQuery{}, storage.ErrInvalid
		}
	}
	var after *storage.FormReceiptCursor
	if query.Has("after") {
		cursor := query.Get("after")
		if len(cursor) > base64.RawURLEncoding.EncodedLen(100) {
			return PageQuery{}, storage.ErrInvalid
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
		key, value, _ := strings.Cut(string(raw), ":")
		id, valid := ParseTarget(key, value)
		if err != nil || !valid || base64.RawURLEncoding.EncodeToString(raw) != cursor {
			return PageQuery{}, storage.ErrInvalid
		}
		after = &storage.FormReceiptCursor{FormKey: key, ID: id}
	}
	return PageQuery{Filter: filter, After: after, Limit: min(100, limit)}, nil
}

func Summary(receipt storage.ReviewFormReceipt) Receipt {
	return Receipt{FormKey: receipt.FormKey, SubmissionID: receipt.ID, Locale: receipt.Locale, CreatedAt: receipt.CreatedAt, ContentID: receipt.ContentID}
}

// Value retains the Desk representation, including exact integer strings.
func Value(value storage.FieldValue) any {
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
	case "decimal":
		return value.Decimal
	case "date":
		return value.Date
	case "boolean":
		return value.Boolean
	case "json":
		return value.JSON
	}
	return nil
}

func List(ctx context.Context, store *storage.Store, a storage.OperationAuthority, query PageQuery) (Result, error) {
	limit := query.Limit
	if limit < 1 || limit > 100 {
		return Result{}, storage.ErrInvalid
	}
	filter, err := query.Resolve(ctx, store, a.SiteID)
	if err != nil {
		return Result{}, err
	}
	rows, release, err := store.ReadOperationFormReceipts(ctx, a, filter, query.After, limit+1)
	if err != nil {
		return Result{}, err
	}
	page := Page{Items: make([]Receipt, 0, min(limit, len(rows)))}
	for _, row := range rows[:min(limit, len(rows))] {
		page.Items = append(page.Items, Summary(row))
	}
	if len(rows) > limit {
		last := rows[limit-1]
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(last.FormKey + ":" + last.ID.String()))
	}
	return Result{Data: page, Release: release}, nil
}

// Labels names each submitted field as its form did when it was submitted.
func Labels(receipt storage.FormReceiptDetail) map[uuid.UUID]string {
	labels := make(map[uuid.UUID]string, len(receipt.Fields))
	for _, field := range receipt.Fields {
		label := field.Label
		if label == "" {
			label = field.Key
		}
		labels[field.ID] = label
	}
	for _, entry := range receipt.Values {
		if labels[entry.FieldID] == "" {
			labels[entry.FieldID] = entry.FieldID.String()
		}
	}
	return labels
}

func Read(ctx context.Context, store *storage.Store, a storage.OperationAuthority, key string, id uuid.UUID) (Result, error) {
	receipt, release, err := store.ReadOperationFormSubmission(ctx, a, key, id)
	if err != nil {
		return Result{}, err
	}
	labels := Labels(receipt)
	fields := make([]Field, 0, len(receipt.Values))
	for _, entry := range receipt.Values {
		fields = append(fields, Field{Label: labels[entry.FieldID], Value: Value(entry)})
	}
	return Result{Data: Detail{Receipt: Summary(receipt.ReviewFormReceipt), Fields: fields}, Release: release}, nil
}

func EncodeAndFence(ctx context.Context, store *storage.Store, result Result) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if fence := store.FenceFormReviewRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > BodyLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
