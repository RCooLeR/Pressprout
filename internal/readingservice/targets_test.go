package readingservice

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestReadingTargetQueryNativeContract(t *testing.T) {
	id := uuid.NewString()
	for _, tc := range []struct {
		raw   string
		limit int
	}{
		{"locale=en", 50}, {"locale=en&limit=101", 100}, {"locale=en&limit=01", 1}, {"locale=en&limit=%2B1", 1}, {"locale=en&q=", 50}, {"locale=en&kind=posts-page&content_id=" + id, 50},
	} {
		query, err := ParseTargetQuery(tc.raw)
		if err != nil || query.Limit != tc.limit {
			t.Fatal("native Reading target grammar changed", tc.raw, err)
		}
	}
	for _, raw := range []string{"", "locale=EN", "locale=en&locale=uk", "locale=en&host_id=" + id, "locale=en&site_id=" + id, "locale=en&admin_email=", "locale=en&kind=", "locale=en&kind=page", "locale=en&q=x&q=y", "locale=en&after=bad", "locale=en&after=" + uuid.Nil.String(), "locale=en&limit=0", "locale=en&limit=-1", "locale=en&limit=bad", "locale=en&content_id=" + id + "&q=", "locale=en&content_id=" + id + "&after=" + id, "locale=en&limit=1&limit=2", "locale=en&unknown=x", "locale=%ZZ"} {
		if _, err := ParseTargetQuery(raw); !errors.Is(err, ErrTargetQuery) {
			t.Fatal("invalid picker query accepted", raw, err)
		}
	}
}
func TestReadingTargetResponseBound(t *testing.T) {
	worst := TargetPage{Items: make([]Target, 100)}
	for i := range worst.Items {
		worst.Items[i] = Target{ContentID: uuid.New(), Title: strings.Repeat("<", 1024), Path: "/" + strings.Repeat("<", 511)}
	}
	encoded, err := json.Marshal(worst)
	if err != nil || len(encoded) > TargetPageBodyLimit {
		t.Fatal("valid maximum-size native title/path page exceeds the response bound", err)
	}
	page := TargetPage{Items: []Target{{ContentID: uuid.New(), Title: strings.Repeat("x", TargetPageBodyLimit+1), Path: "/public"}}}
	if _, err := EncodeTargetsAndFence(t.Context(), Service{}, Result[TargetPage]{Data: page}); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("oversized target response passed the bound")
	}
}

func TestReadingTargetNativeProblemCategories(t *testing.T) {
	for raw, category := range map[string]string{"locale=EN": "locale", "locale=en&after=bad": "cursor", "locale=en&limit=0": "limit", "locale=%ZZ": "query", "locale=en&kind=bad": "query", "locale=en&after=": "query"} {
		_, err := ParseTargetQuery(raw)
		native, ok := errors.AsType[*TargetQueryError](err)
		if !ok || native.Category != category {
			t.Fatal("native target query category changed", raw, err)
		}
	}
}
