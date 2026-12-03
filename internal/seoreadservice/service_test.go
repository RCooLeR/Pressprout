package seoreadservice

import "testing"

func TestDraftQueryNativeGrammar(t *testing.T) {
	for _, raw := range []string{"limit=0", "limit=1&limit=2", "locale=", "x=y", "after=bad", "%"} {
		if _, _, _, err := ParseDraftQuery(raw); err == nil {
			t.Fatal("invalid native query accepted", raw)
		}
	}
	for _, raw := range []string{"", "limit=1000", "locale=en&type=core%2Fpost"} {
		_, _, limit, err := ParseDraftQuery(raw)
		if err != nil || limit > 100 {
			t.Fatal("valid native query rejected", raw, err)
		}
	}
}
