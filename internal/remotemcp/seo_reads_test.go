package remotemcp

import "testing"

func TestSEOReadInputGrammar(t *testing.T) {
	for _, op := range []string{"getSEOOverview", "getSiteSEOSettings"} {
		for _, raw := range []string{`{}`, ``} {
			if _, _, err := parseSEOReadInput(op, []byte(raw)); err != nil {
				t.Fatal(err)
			}
		}
		for _, raw := range []string{`null`, `{"locale":"en"}`, `{"admin_email":"x"}`, `{"site_id":"x"}`, `{"x":null}`, `{"x":1,"x":2}`} {
			if _, _, err := parseSEOReadInput(op, []byte(raw)); err == nil {
				t.Fatal("accepted private selector", op, raw)
			}
		}
	}
	for _, raw := range []string{`{}`, `{"content_id":null}`, `{"content_id":"019AB080-0000-7000-8000-000000000003"}`, `{"content_id":"019ab080-0000-7000-8000-000000000003","locale":"en"}`} {
		if _, _, err := parseSEOReadInput("getArticleSEOFocus", []byte(raw)); err == nil {
			t.Fatal("accepted invalid focus", raw)
		}
	}
	for _, raw := range []string{`{"limit":0}`, `{"locale":""}`, `{"after":null}`, `{"type":""}`, `{"content_id":"x"}`, `{"limit":1,"limit":2}`} {
		if _, _, err := parseSEOReadInput("listEditorialSEODrafts", []byte(raw)); err == nil {
			t.Fatal("accepted invalid page", raw)
		}
	}
	if _, _, err := parseSEOReadInput("listEditorialSEODrafts", []byte(`{"limit":1000,"locale":"en","type":"core/post"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := parseSEOReadInput("getArticleSEOFocus", []byte(`{"content_id":"019ab080-0000-7000-8000-000000000003"}`)); err != nil {
		t.Fatal(err)
	}
}
