package remotemcp

import "testing"

func TestTranslationDiscoveryArguments(t *testing.T) {
	for _, raw := range []string{`{"content_id":"10000000-0000-4000-8000-000000000001"}`, `{"content_id":"10000000-0000-4000-8000-000000000001","limit":3}`} {
		if _, err := parseTranslationInput([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{`{}`, `{"content_id":null}`, `{"content_id":"bad"}`, `{"content_id":"10000000-0000-4000-8000-000000000001","after":null}`, `{"content_id":"10000000-0000-4000-8000-000000000001","site_id":"x"}`, `{"content_id":"x","content_id":"x"}`} {
		if _, err := parseTranslationInput([]byte(raw)); err == nil {
			t.Fatal("invalid arguments accepted", raw)
		}
	}
}
