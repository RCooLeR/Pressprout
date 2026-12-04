package remotemcp

import (
	"github.com/google/uuid"
	"strings"
	"testing"
)

func TestTaxonomyInspectionArguments(t *testing.T) {
	id := uuid.NewString()
	for _, op := range []string{"taxonomyTermUsage", "listTaxonomyTranslations", "listTaxonomyAliases"} {
		fields, required := taxonomyInspectionFields(op)
		if len(required) < 1 || fields["term_id"] == nil {
			t.Fatal("term identity absent")
		}
		locale := ""
		if op != "listTaxonomyTranslations" {
			locale = `,"locale":"EN"`
		}
		valid := `{"term_id":"` + id + `"` + locale + `}`
		got, _, err := parseTaxonomyInspection([]byte(valid), op)
		if err != nil || got.String() != id {
			t.Fatal("valid query", op, err)
		}
		for _, bad := range []string{"null", "[]", "{}", strings.Replace(valid, id, strings.ToUpper(id), 1), strings.Replace(valid, id, uuid.Nil.String(), 1), strings.Replace(valid, `}`, `,"term_id":"`+id+`"}`, 1), strings.Replace(valid, `}`, `,"admin_email":"x"}`, 1), strings.Replace(valid, `}`, `,"limit":null}`, 1), strings.Replace(valid, `}`, `,"limit":101}`, 1), strings.Replace(valid, `}`, `,"after":""}`, 1), strings.Replace(valid, `}`, `,"limit":1.5}`, 1)} {
			if _, _, err := parseTaxonomyInspection([]byte(bad), op); err == nil {
				t.Fatal("accepted invalid arguments", op, bad)
			}
		}
		if op == "listTaxonomyTranslations" {
			for _, cursor := range []string{"EN", "en-us", "bad_locale"} {
				bad := strings.Replace(valid, `}`, `,"after":"`+cursor+`"}`, 1)
				if _, _, err := parseTaxonomyInspection([]byte(bad), op); err == nil {
					t.Fatal("noncanonical cursor")
				}
			}
		}
	}
}
