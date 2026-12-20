package storage

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"
)

type receiptRows struct{ hydrationRows }

func (*receiptRows) Columns() []string { return []string{"receipt_json"} }

func TestConsentDashboardInterval(t *testing.T) {
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.FixedZone("site", 3*3600))
	until := from.AddDate(0, 0, 28)
	site := uuid.New()
	store := &Store{engine: PostgreSQL}
	store.db = sql.OpenDB(&hydrationConnector{query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
		if strings.Contains(query, "LIMIT") || !strings.Contains(query, "received_at>=$2 AND received_at<$3") ||
			len(args) != 3 || args[0].Value != site.String() || args[1].Value != from.UTC() || args[2].Value != until.UTC() {
			return nil, errors.New("dashboard did not request the entire site interval")
		}
		rows := &receiptRows{}
		for range 1000 {
			rows.values = append(rows.values, []driver.Value{`{"submission":{"choices":{"preferences":false,"analytics":true,"marketing":false}}}`})
		}
		rows.values = append(rows.values, []driver.Value{`{"submission":{"choices":{"preferences":false,"analytics":false,"marketing":true}}}`})
		return rows, nil
	}})
	defer store.db.Close()
	got, err := store.ConsentReceiptsBetween(t.Context(), site, from, until)
	if err != nil || got != (ConsentAcceptanceSummary{Total: 1001, Analytics: 1000, Marketing: 1}) {
		t.Fatalf("dashboard counts: %+v, %v", got, err)
	}
	if _, err := store.ConsentReceiptsBetween(t.Context(), site, until, from); !errors.Is(err, ErrInvalid) {
		t.Errorf("accepted reversed interval: %v", err)
	}
}

func TestConsentReceiptChoicesReadsSubmission(t *testing.T) {
	stored, err := json.Marshal(consent.Receipt{
		ID:         "receipt",
		Submission: consent.Submission{EventID: "event", Choices: consent.Choices{Analytics: true, Marketing: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		raw  string
		want consent.Choices
		ok   bool
	}{
		{name: "stored receipt", raw: string(stored), want: consent.Choices{Analytics: true, Marketing: true}, ok: true},
		{name: "choices outside the submission", raw: `{"choices":{"preferences":true,"analytics":true,"marketing":true}}`},
		{name: "incomplete choices", raw: `{"submission":{"choices":{"analytics":true}}}`},
		{name: "not JSON", raw: `{`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := consentReceiptChoices(tc.raw)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("consentReceiptChoices() = %+v, %v; want %+v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
