package remotemcp

import (
	"strings"
	"testing"
)

func TestRedirectReadArguments(t *testing.T) {
	for _, op := range []string{"listSiteRedirects", "listPrefixRedirects"} {
		for _, raw := range []string{"{}", `{"limit":100}`} {
			if _, err := parseRedirectRead(op, []byte(raw)); err != nil {
				t.Fatal(op, raw, err)
			}
		}
		for _, raw := range []string{"null", "[]", `{"limit":1,"limit":2}`, `{"limit":null}`, `{"limit":1.5}`, `{"limit":0}`, `{"limit":101}`, `{"after":""}`, `{"after":"https://example.org"}`, `{"host_id":"elsewhere"}`, `{"admin_email":"x"}`} {
			if _, err := parseRedirectRead(op, []byte(raw)); err == nil {
				t.Fatal("accepted invalid", op, raw)
			}
		}
	}
	if _, err := parseRedirectRead("listPrefixRedirects", []byte(`{"q":"x"}`)); err == nil {
		t.Fatal("prefix search accepted")
	}
	if _, err := parseRedirectRead("listSiteRedirects", []byte(`{"q":"`+strings.Repeat("é", 129)+`"}`)); err == nil {
		t.Fatal("search byte bound")
	}
}
