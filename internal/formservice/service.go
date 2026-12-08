// Package formservice shares private submission review across admin transports.
package formservice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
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

func ParsePage(query url.Values) (*storage.FormReceiptCursor, int, error) {
	for key, values := range query {
		if (key != "after" && key != "limit") || len(values) != 1 || values[0] == "" {
			return nil, 0, storage.ErrInvalid
		}
	}
	limit := 50
	var err error
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 {
			return nil, 0, storage.ErrInvalid
		}
	}
	var after *storage.FormReceiptCursor
	if query.Has("after") {
		cursor := query.Get("after")
		if len(cursor) > base64.RawURLEncoding.EncodedLen(100) {
			return nil, 0, storage.ErrInvalid
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
		key, value, _ := strings.Cut(string(raw), ":")
		id, valid := ParseTarget(key, value)
		if err != nil || !valid || base64.RawURLEncoding.EncodeToString(raw) != cursor {
			return nil, 0, storage.ErrInvalid
		}
		after = &storage.FormReceiptCursor{FormKey: key, ID: id}
	}
	return after, min(100, limit), nil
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

func List(ctx context.Context, store *storage.Store, a storage.OperationAuthority, after *storage.FormReceiptCursor, limit int) (Result, error) {
	if limit < 1 || limit > 100 {
		return Result{}, storage.ErrInvalid
	}
	rows, release, err := store.ReadOperationFormReceipts(ctx, a, after, limit+1)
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

func Read(ctx context.Context, store *storage.Store, a storage.OperationAuthority, key string, id uuid.UUID) (Result, error) {
	receipt, release, err := store.ReadOperationFormSubmission(ctx, a, key, id)
	if err != nil {
		return Result{}, err
	}
	labels := make(map[uuid.UUID]string, len(receipt.Fields))
	for _, field := range receipt.Fields {
		label := field.Label
		if label == "" {
			label = field.Key
		}
		labels[field.ID] = label
	}
	fields := make([]Field, 0, len(receipt.Values))
	for _, entry := range receipt.Values {
		label := labels[entry.FieldID]
		if label == "" {
			label = entry.FieldID.String()
		}
		fields = append(fields, Field{Label: label, Value: Value(entry)})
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
