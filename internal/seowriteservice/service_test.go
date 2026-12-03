package seowriteservice

import "testing"

func TestSEOWriteInputPreservesNativeGrammar(t *testing.T) {
	for op, raws := range map[string][]string{
		"saveEditorialSEO":   {`{}`, `null`, `{"title":null}`, `{"title":"x","title":"y"}`, `{"admin_email":"x"}`, `{"noindex":1}`},
		"setArticleSEOFocus": {`{}`, `null`, `{"phrases":null}`, `{"phrases":[null]}`, `{"phrases":[],"related":null}`, `{"phrases":[],"related":[null]}`, `{"phrases":[],"actor_id":"x"}`},
		"setSiteSEOSettings": {`null`, `{"admin_email":"x"}`, `{"description":"x","description":"y"}`, `{"site_id":"x"}`},
	} {
		for _, raw := range raws {
			if _, err := Parse(op, []byte(raw)); err == nil {
				t.Fatal("invalid native input accepted", op, raw)
			}
		}
	}
	for op, raw := range map[string]string{"saveEditorialSEO": `{"title":"","noindex":false}`, "setSiteSEOSettings": `{}`, "setArticleSEOFocus": `{"phrases":[]}`} {
		if _, err := Parse(op, []byte(raw)); err != nil {
			t.Fatal("valid native input rejected", op, err)
		}
	}
	absent, err := Parse("setArticleSEOFocus", []byte(`{"phrases":[]}`))
	if err != nil || absent.ReplaceRelated {
		t.Fatal("omission no longer preserves related targets")
	}
	clear, err := Parse("setArticleSEOFocus", []byte(`{"phrases":[],"related":[]}`))
	if err != nil || !clear.ReplaceRelated {
		t.Fatal("explicit empty no longer clears related targets")
	}
}
