package httpapi

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const formExportPage = 100

var formExportColumns = []string{"form_key", "submission_id", "created_at", "locale", "content_id"}

// exportFormSubmissionsCSV exports every submission the filter matches and the account may review:
// one row for each submission and one column for each submitted field.
func (a *API) exportFormSubmissionsCSV(w http.ResponseWriter, r *http.Request, p access.Principal) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	filter, filterErr := formservice.ParseFilter(query)
	if err != nil || filterErr != nil || len(r.URL.RawQuery) > 512 {
		problem(w, http.StatusBadRequest, "query", "Invalid export filter.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	if !a.formSubmissionExport.CompareAndSwap(false, true) {
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusServiceUnavailable, "export-busy", "An export of form submissions is already in progress. Try again shortly.")
		return
	}
	defer a.formSubmissionExport.Store(false)
	writeCSVExport(w, r, "pressprout-form-submissions", func(rows *csv.Writer) error {
		err := a.writeFormSubmissions(r.Context(), storage.OperationAuthority(authority), filter, rows)
		if errors.Is(err, storage.ErrEditorialCredentials) {
			return access.ErrCredentials
		}
		return err
	})
}

type formExportRow struct {
	Receipt []string       `json:"receipt"`
	Fields  map[int]string `json:"fields"`
}

// The columns are known only after the last submission, so rows wait in a private file. Each page
// is a short transaction that checks the account again; the last check refuses the file when the
// account changed since the first page.
func (a *API) writeFormSubmissions(ctx context.Context, authority storage.OperationAuthority, query formservice.Filter, out *csv.Writer) error {
	filter, err := query.Resolve(ctx, a.store, authority.SiteID)
	if err != nil {
		return err
	}
	spool, err := os.CreateTemp("", "pressprout-form-submissions-*.jsonl")
	if err != nil {
		return err
	}
	if err := os.Remove(spool.Name()); err != nil {
		defer os.Remove(spool.Name())
	}
	defer spool.Close()

	var release storage.FormReviewRelease
	var columns formExportFields
	boundedSpool := &boundedCSVWriter{w: spool, limit: maxCSVExportBytes}
	rows := json.NewEncoder(boundedSpool)
	for after := (*storage.FormReceiptCursor)(nil); ; {
		page, current, err := a.store.ReadOperationFormSubmissions(ctx, authority, filter, after, formExportPage)
		if err != nil {
			return err
		}
		if after == nil {
			release = current
		}
		for _, receipt := range page {
			if err := rows.Encode(columns.row(receipt)); err != nil {
				return err
			}
		}
		if len(page) < formExportPage {
			break
		}
		last := page[len(page)-1]
		after = &storage.FormReceiptCursor{FormKey: last.FormKey, ID: last.ID}
	}

	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := out.Write(columns.header()); err != nil {
		return err
	}
	for saved := json.NewDecoder(spool); ; {
		var row formExportRow
		if err := saved.Decode(&row); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		cells := make([]string, len(formExportColumns)+len(columns.fields))
		copy(cells, row.Receipt)
		for i, text := range row.Fields {
			cells[len(formExportColumns)+i] = text
		}
		if err := out.Write(cells); err != nil {
			return err
		}
	}
	return a.store.FenceFormReviewRelease(ctx, release)
}

// formExportFields collects the submitted fields in the order they first appear.
type formExportFields struct {
	index  map[uuid.UUID]int
	fields []formExportField
}

type formExportField struct {
	label   string
	version int64
}

func (c *formExportFields) row(receipt storage.FormReceiptDetail) formExportRow {
	row := formExportRow{Fields: map[int]string{}, Receipt: []string{receipt.FormKey, receipt.ID.String(),
		receipt.CreatedAt.UTC().Format(time.RFC3339Nano), receipt.Locale, optionalText(receipt.ContentID, uuid.UUID.String)}}
	labels := formservice.Labels(receipt)
	for _, value := range receipt.Values {
		i, known := c.index[value.FieldID]
		if !known {
			if c.index == nil {
				c.index = map[uuid.UUID]int{}
			}
			i = len(c.fields)
			c.index[value.FieldID] = i
			c.fields = append(c.fields, formExportField{})
		}
		// A renamed field keeps one column under its newest submitted label.
		if receipt.SchemaVersion > c.fields[i].version {
			c.fields[i] = formExportField{label: labels[value.FieldID], version: receipt.SchemaVersion}
		}
		text := formValueText(value)
		if before, repeated := row.Fields[i]; repeated {
			text = before + "\n" + text
		}
		row.Fields[i] = text
	}
	return row
}

// header numbers repeated labels, so every column has its own name.
func (c *formExportFields) header() []string {
	header := make([]string, 0, len(formExportColumns)+len(c.fields))
	used := map[string]bool{}
	for _, name := range formExportColumns {
		header, used[name] = append(header, name), true
	}
	for _, field := range c.fields {
		name := field.label
		for n := 2; used[name]; n++ {
			name = fmt.Sprintf("%s (%d)", field.label, n)
		}
		header, used[name] = append(header, csvText(name)), true
	}
	return header
}

// formValueText keeps numbers and dates as they are; text a visitor wrote must not start a formula.
func formValueText(value storage.FieldValue) string {
	switch v := formservice.Value(value).(type) {
	case string:
		return v
	case *string:
		if v == nil {
			return ""
		}
		if value.Kind == "text" {
			return csvText(*v)
		}
		return *v
	case *bool:
		return optionalText(v, strconv.FormatBool)
	case json.RawMessage:
		return csvText(string(v))
	}
	return ""
}
