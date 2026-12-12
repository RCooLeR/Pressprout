package storage

import (
	"encoding/json"
	"testing"

	"github.com/RCooLeR/consent"
)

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
