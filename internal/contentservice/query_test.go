package contentservice

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestNativeContentLibraryQueryAndScope(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		publish     bool
		status      int
	}{
		{"outside locale", "page=1&locale=uk", false, 200},
		{"all filters", "page=2&per_page=5&status=drafts&locale=uk&orderby=title&order=asc&month=2026-11", false, 200},
		{"mixed cursor", "page=1&after=" + uuid.NewString(), false, 400},
		{"mixed state", "page=1&state=trash", true, 400},
		{"zero page", "page=0", false, 400}, {"page size", "page=1&per_page=101", false, 400}, {"repeated page", "page=1&page=2", false, 400},
		{"unknown status", "page=1&status=future", false, 422}, {"trash rights", "page=1&status=trash", false, 403},
		{"trash search", "page=1&status=trash&q=notice", true, 422}, {"invalid search", "page=1&q=%25", false, 422},
		{"invalid author", "page=1&author=marta", false, 422}, {"invalid category", "page=1&category=" + uuid.Nil.String(), false, 422},
		{"invalid month", "page=1&month=2026-13", false, 422}, {"unknown sort", "page=1&orderby=views", false, 422}, {"unknown direction", "page=1&order=up", false, 422},
		{"bad type", "page=1&type_key=resource%00", false, 422},
		{"type id", "page=1&locale=uk&type_id=" + uuid.NewString(), false, 200},
		{"bad type id", "page=1&type_id=not-a-uuid", false, 422},
		{"nil type id", "page=1&type_id=" + uuid.Nil.String(), false, 422},
		{"repeated type id", "page=1&type_id=" + uuid.NewString() + "&type_id=" + uuid.NewString(), false, 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, err := ParseList(tc.query, tc.publish)
			status := 200
			if err != nil {
				if native, ok := errors.AsType[*QueryError](err); ok {
					status = native.Status
				} else if errors.Is(err, storage.ErrInvalid) {
					status = 422
				} else {
					t.Fatal(err)
				}
			}
			if status != tc.status {
				t.Fatal("native query status changed", status, tc.status)
			}
			if status == 200 {
				scope := storage.ContentCollection{Scope: storage.EditorialScope{SiteID: uuid.New(), Reach: storage.LocaleReach("en")}}
				if _, visible := applyScope(scope, q.FiltersQuery); visible {
					t.Fatal("locale filter widened owner scope")
				}
			}
		})
	}
}
func TestLibraryFilterPaging(t *testing.T) {
	q, err := ParseFilters("locale=uk&after=opaque")
	if err != nil || q.FilterAfter != "opaque" || q.Locale != "uk" {
		t.Fatal(q, err)
	}
	if _, err := ParseFilters("after=x&after=y"); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("repeated cursor", err)
	}
	for _, raw := range []string{"page=1000001&per_page=1", "page=50001&per_page=20"} {
		q, err := ParseList(raw, true)
		if err != nil || q.Library.Offset != storage.MaxLibraryOffset {
			t.Fatal(raw, q, err)
		}
	}
	if _, err := ParseList("page=50002&per_page=20", true); err == nil {
		t.Fatal("accepted an offset past the last page")
	}
}

func TestNativeContentKeysetModesAndProblems(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		publish  bool
		category string
	}{
		{"after=bad", true, "cursor"}, {"limit=0", true, "limit"}, {"state=trash", false, "forbidden"}, {"state=redirect-destinations", false, "forbidden"}, {"state=trash&q=", true, "invalid"}, {"q=%25", true, "search-query"}, {"q=%ZZ", true, "query"},
	} {
		_, err := ParseList(tc.raw, tc.publish)
		native, ok := errors.AsType[*QueryError](err)
		if !ok || native.Category != tc.category {
			t.Fatal("native keyset problem changed", tc.raw, err)
		}
	}
	typeID := uuid.New()
	q, err := ParseList("limit=1000&q=&type_id="+typeID.String()+"&type_key=post&locale=EN", true)
	if err != nil || q.Numbered || q.Limit != 100 || q.Locale != "en" || q.TypeKey != "post" || q.TypeID != typeID {
		t.Fatal("native keyset normalization/clamp changed", q, err)
	}
	fq, err := ParseFilters("type_id=" + typeID.String() + "&locale=uk")
	if err != nil || fq.TypeID != typeID || fq.Locale != "uk" {
		t.Fatal("filter type_id changed", fq, err)
	}
	for _, tc := range []struct {
		raw      string
		category string
	}{{"type_key=a&type_key=b", ""}, {"type_id=bad", ""}, {"type_id=" + uuid.Nil.String(), ""}, {"locale=%", "query"}} {
		_, err := ParseFilters(tc.raw)
		if tc.category != "" {
			native, ok := errors.AsType[*QueryError](err)
			if !ok || native.Category != tc.category {
				t.Fatal(err)
			}
		} else if !errors.Is(err, storage.ErrInvalid) {
			t.Fatal(err)
		}
	}
}

// Malformed and repeated parameters are refused before any storage read.
func TestNativeContentListRejectsMalformedQueries(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		category string
	}{{"q=%&locale=uk", "query"}, {"q=some;words&locale=uk", "query"}, {"q=field&q=notes", ""}, {"type_key=resource&type_key=article", ""},
		{"type_key=", ""}, {"type_key=resource%00", ""}, {"type_id=", ""}, {"type_id=bad", ""}, {"type_id=" + uuid.Nil.String(), ""}, {"type_id=" + uuid.NewString() + "&type_id=" + uuid.NewString(), ""}} {
		_, err := ParseList(tc.raw, false)
		if tc.category == "" {
			if !errors.Is(err, storage.ErrInvalid) {
				t.Fatal(tc.raw, err)
			}
			continue
		}
		if native, ok := errors.AsType[*QueryError](err); !ok || native.Category != tc.category {
			t.Fatal(tc.raw, err)
		}
	}
	for _, raw := range []string{"q=+++&locale=uk", "type_key=resource&locale=uk"} {
		if _, err := ParseList(raw, false); err != nil {
			t.Fatal(raw, err)
		}
	}
}

func TestNumberedOnlyFiltersRequirePageAndNameAllowedValues(t *testing.T) {
	uid := uuid.NewString()
	for _, tc := range []struct {
		name, param string
	}{
		{"status", "status=drafts"},
		{"author", "author=" + uid},
		{"category", "category=" + uid},
		{"month", "month=2026-11"},
		{"orderby", "orderby=title"},
		{"order", "order=asc"},
		{"per_page", "per_page=10"},
	} {
		t.Run("missing_page_"+tc.name, func(t *testing.T) {
			_, err := ParseList(tc.param, true)
			native, ok := errors.AsType[*QueryError](err)
			if !ok || native.Status != 400 || native.Detail != tc.name+" needs page. Send page=1." {
				t.Fatalf("ParseList(%q) = %v, want 400 %q", tc.param, err, tc.name+" needs page. Send page=1.")
			}
			if _, err := ParseList("page=1&"+tc.param, true); err != nil {
				t.Fatalf("ParseList(page=1&%s) failed: %v", tc.param, err)
			}
		})
	}
	// Unknown query names stay ignored over HTTP.
	if _, err := ParseList("custom_client_param=1", true); err != nil {
		t.Fatalf("unknown query parameter refused: %v", err)
	}
	// Invalid enum values name their allowed choices.
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"page=1&status=draft", []string{"mine", "published", "drafts", "scheduled", "private", "trash"}},
		{"page=1&orderby=views", []string{"date", "title", "author"}},
		{"page=1&order=up", []string{"asc", "desc"}},
		{"state=deleted", []string{"active", "trash", "redirect-destinations"}},
	} {
		_, err := ParseList(tc.query, true)
		native, ok := errors.AsType[*QueryError](err)
		if !ok || native.Status != 422 {
			t.Fatalf("ParseList(%q) = %v, want 422 QueryError", tc.query, err)
		}
		for _, allowed := range tc.want {
			if !strings.Contains(native.Detail, allowed) {
				t.Errorf("ParseList(%q) detail %q missing allowed value %q", tc.query, native.Detail, allowed)
			}
		}
	}
}
