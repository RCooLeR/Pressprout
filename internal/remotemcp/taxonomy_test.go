package remotemcp

import "testing"

func TestTaxonomyInput(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `{"locale":null}`, `{"locale":"en","admin_email":"x"}`, `{"locale":"en","locale":"uk"}`, `{"locale":"en","limit":0}`, `{"locale":"en","counts":"1"}`} {
		if _, err := parseTaxonomyInput([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := parseTaxonomyInput([]byte(`{"locale":"en","counts":true,"limit":10}`)); err != nil {
		t.Fatal(err)
	}
}
