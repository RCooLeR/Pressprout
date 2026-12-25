package remotemcp

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/contentservice"
)

func TestContentCollectionToolArguments(t *testing.T) {
	for _, raw := range []string{`{}`, `{"page":1,"per_page":5,"status":"drafts","locale":"en","orderby":"title","order":"asc"}`, `{"q":"","limit":1000}`, `{"type_id":"0193a5f0-0000-7000-8000-00000000000a"}`} {
		query, err := parseContentCollectionInput("listArticles", []byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := contentservice.ParseList(query, true); err != nil {
			t.Fatal(err)
		}
	}
	if query, err := parseContentCollectionInput("listArticleFilters", []byte(`{"type_id":"0193a5f0-0000-7000-8000-00000000000a"}`)); err != nil {
		t.Fatal(err)
	} else if _, err := contentservice.ParseFilters(query); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `{"site_id":"other"}`, `{"role":"admin"}`, `{"host_id":"other"}`, `{"locale":null}`, `{"page":null}`, `{"page":1,"page":2}`, `{"limit":"5"}`, `{"admin_email":""}`, strings.Repeat(" ", 64<<10) + `{}`} {
		if _, err := parseContentCollectionInput("listArticles", []byte(raw)); err == nil {
			t.Fatal("unknown/null/duplicate/caller-authority arguments accepted")
		}
	}
	if _, err := parseContentCollectionInput("listArticleFilters", []byte(`{"page":1}`)); err == nil {
		t.Fatal("filter tool accepted list pagination")
	}
	query, err := parseContentCollectionInput("listArticles", []byte(`{"page":1,"after":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := contentservice.ParseList(query, true); err == nil {
		t.Fatal("mixed native list modes accepted")
	}
}
