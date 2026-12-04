package remotemcp

import "testing"

func TestTaxonomyWriteInput(t *testing.T) {
	for _, raw := range []string{`{}`, `{"kind":"tag","locale":"en","label":"x","slug":"x","admin_email":"x"}`, `{"term_id":"11111111-1111-1111-1111-111111111111","expected_state":{"label":"x","slug":"x"}}`, `{"term_id":"11111111-1111-1111-1111-111111111111","expected_state":{"label":"x","slug":"x","description":"","parent_id":null}}`} {
		if _, err := parseTaxonomyWrite([]byte(raw), "updateTaxonomyTerm"); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	raw := `{"term_id":"11111111-1111-1111-1111-111111111111","kind":"tag","locale":"en","label":"x","slug":"x","expected_state":{"label":"x","slug":"x","description":"","parent_id":"00000000-0000-0000-0000-000000000000"}}`
	if _, err := parseTaxonomyWrite([]byte(raw), "updateTaxonomyTerm"); err != nil {
		t.Fatal(err)
	}
}
