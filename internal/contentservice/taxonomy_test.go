package contentservice

import "testing"

func TestParseTaxonomyQuery(t *testing.T) {
	for _, raw := range []string{"", "locale=EN", "locale=en&locale=uk", "locale=en&admin_email=x", "locale=en&counts=0", "locale=en&kind=unknown", "locale=en&limit=0", "locale=en&after=bad", "locale=%ff"} {
		if _, err := ParseTaxonomyQuery(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	q, err := ParseTaxonomyQuery("locale=en&kind=category&counts=1&limit=999")
	if err != nil || q.Locale != "en" || q.Kind != "category" || !q.Counts || q.Limit != 100 {
		t.Fatalf("unexpected query: %+v %v", q, err)
	}
}
