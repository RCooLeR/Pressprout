package remotemcp

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/contentservice"
)

func TestContentCollectionToolArguments(t *testing.T) {
	for _, raw := range []string{`{}`, `{"page":1,"per_page":5,"status":"drafts","locale":"en","orderby":"title","order":"asc"}`, `{"q":"","limit":1000}`, `{"type_id":"0193a5f0-0000-7000-8000-00000000000a"}`} {
		query, _, err := parseContentCollectionInput("listArticles", []byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := contentservice.ParseList(query, true); err != nil {
			t.Fatal(err)
		}
	}
	if query, _, err := parseContentCollectionInput("listArticleFilters", []byte(`{"type_id":"0193a5f0-0000-7000-8000-00000000000a"}`)); err != nil {
		t.Fatal(err)
	} else if _, err := contentservice.ParseFilters(query); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `{"site_id":"other"}`, `{"role":"admin"}`, `{"host_id":"other"}`, `{"locale":null}`, `{"page":null}`, `{"page":1,"page":2}`, `{"limit":"5"}`, `{"admin_email":""}`, strings.Repeat(" ", 64<<10) + `{}`} {
		if _, _, err := parseContentCollectionInput("listArticles", []byte(raw)); err == nil {
			t.Fatal("unknown/null/duplicate/caller-authority arguments accepted")
		}
	}
	if _, _, err := parseContentCollectionInput("listArticleFilters", []byte(`{"page":1}`)); err == nil {
		t.Fatal("filter tool accepted list pagination")
	}
	query, _, err := parseContentCollectionInput("listArticles", []byte(`{"page":1,"after":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := contentservice.ParseList(query, true); err == nil {
		t.Fatal("mixed native list modes accepted")
	}
	// Tool schema documents allowed enum values and page requirement.
	fields, _ := contentCollectionFields("listArticles")
	for _, tc := range []struct {
		name string
		enum []string
	}{
		{"status", []string{"mine", "published", "drafts", "scheduled", "private", "trash"}},
		{"state", []string{"active", "trash", "redirect-destinations"}},
		{"orderby", []string{"date", "title", "author"}},
		{"order", []string{"asc", "desc"}},
	} {
		prop, ok := fields[tc.name].(map[string]any)
		if !ok {
			t.Fatalf("missing field %s", tc.name)
		}
		got, ok := prop["enum"].([]string)
		if !ok || len(got) != len(tc.enum) {
			t.Fatalf("field %s enum = %#v, want %#v", tc.name, prop["enum"], tc.enum)
		}
	}
	query, _, err = parseContentCollectionInput("listArticles", []byte(`{"status":"draft"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := contentservice.ParseList(query, true); err == nil || !strings.Contains(err.Error(), "status needs page. Send page=1.") {
		t.Fatalf("status without page = %v", err)
	}
}
