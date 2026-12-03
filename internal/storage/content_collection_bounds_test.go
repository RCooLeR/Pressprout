package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestContentCollectionChildBudgetRejectsBeforeAppend(t *testing.T) {
	budget := contentCollectionBudget{remaining: 256}
	values := []LibraryTranslation{}
	small := LibraryTranslation{ContentID: uuid.New(), Locale: "en", Title: "Visible", State: "draft"}
	if err := appendCollectionValue(&budget, &values, small); err != nil {
		t.Fatal(err)
	}
	before := budget.remaining
	oversized := small
	oversized.Title = strings.Repeat("<", 1024)
	if err := appendCollectionValue(&budget, &values, oversized); !errors.Is(err, ErrContentCollectionTooLarge) {
		t.Fatal("oversized child was retained", err)
	}
	if len(values) != 1 || values[0] != small || budget.remaining != before {
		t.Fatal("failed hydration silently appended or changed prior metadata")
	}
}
