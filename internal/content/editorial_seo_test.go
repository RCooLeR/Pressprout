package content

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestEditorialSEOPatchKeepsOpaqueBlockBytes(t *testing.T) {
	const blocks = `"blocks":[ {"type":"module.sample","attrs":{"number":90071992547409931,"origin":"\u003cwp\u003e","text":"\u0000"}} ]`
	const prefix = "  {\n " + blocks + `, "version" : 1,  "format":"pressprout.blocks", "seo"  :  `
	const suffix = " , \"list_blocks\":[] }\r\n"
	body := json.RawMessage(prefix + `{"title":"Old","description":"Retain","noindex":true,"noimageindex":true,"max_snippet":0,"notranslate":false}` + suffix)
	original := bytes.Clone(body)
	updated, changed, err := ApplyEditorialSEOPatch(body, EditorialSEOPatch{
		Title: new("Заголовок"), SocialTitle: new("Shared"), NoIndex: new(false),
	})
	if err != nil || !changed || !bytes.Equal(body, original) {
		t.Fatalf("update failed or modified input: changed %v, err %v", changed, err)
	}
	if !bytes.HasPrefix(updated, []byte(prefix)) || !bytes.HasSuffix(updated, []byte(suffix)) ||
		!bytes.Contains(updated, []byte(`"notranslate":false`)) || bytes.Contains(updated, []byte(`"noindex"`)) {
		t.Fatal("changed unrelated source or failed to clear the directive")
	}
	got := ReadSEO(updated)
	if got.Title != "Заголовок" || got.SocialTitle != "Shared" || got.Description != "Retain" ||
		!got.NoImageIndex || got.MaxSnippet == nil || *got.MaxSnippet != 0 {
		t.Fatalf("unexpected SEO: %+v", got)
	}
	again, changed, err := ApplyEditorialSEOPatch(updated, EditorialSEOPatch{Title: new("Заголовок"), NoIndex: new(false)})
	if changed || err != nil || !bytes.Equal(again, updated) {
		t.Fatal("identical patch changed the document")
	}
}

func TestEditorialSEOAbsentAndInherited(t *testing.T) {
	body := json.RawMessage(`{ "version":1, "format":"pressprout.blocks", "blocks":[] }`)
	inherited, changed, err := ApplyEditorialSEOPatch(body, EditorialSEOPatch{Description: new(""), NoFollow: new(false)})
	if changed || err != nil || !bytes.Equal(inherited, body) {
		t.Fatal("clearing an inherited override changed a body without SEO")
	}
	withSEO, changed, err := ApplyEditorialSEOPatch(body, EditorialSEOPatch{TwitterDescription: new("Read"), NoFollow: new(true)})
	if !changed || err != nil || !json.Valid(withSEO) || !bytes.Contains(withSEO, body[:len(body)-1]) ||
		ReadSEO(withSEO).TwitterDescription != "Read" || !ReadSEO(withSEO).NoFollow {
		t.Fatalf("could not insert metadata: %v", err)
	}
	escaped := json.RawMessage(`{"seo":{"description":"caf\u00e9"},"version":1,"format":"pressprout.blocks","blocks":[]}`)
	same, changed, err := ApplyEditorialSEOPatch(escaped, EditorialSEOPatch{Description: new("café")})
	if err != nil || changed || !bytes.Equal(same, escaped) {
		t.Fatal("equivalent JSON string spelling created a new revision")
	}
}

func TestEditorialSEORejectsAmbiguity(t *testing.T) {
	for _, raw := range []string{
		"null", "{}", `{"title":null,"description":"x"}`, `{"noindex":"false"}`, `{"Title":"case"}`,
		`{"title":"first","title":"last"}`, `{"unknown":"x"}`, `{"max_snippet":4}`, `{"title":"\ud800"}`,
	} {
		var p EditorialSEOPatch
		if err := json.Unmarshal([]byte(raw), &p); err == nil {
			t.Errorf("accepted invalid patch %s", raw)
		}
	}
	const native = `{"format":"pressprout.blocks","version":1,"blocks":[]`
	for _, raw := range []string{"[]", `{"format":"pressprout.blocks","version":2}`,
		native + `,"seo":null}`, native + `,"seo":{"unknown":3}}`, native + `,"SEO":{},"seo":{}}`,
		native + `,"seo":{},"seo":{}}`, native + `,"seo":{"title":"a","title":"b"}}`, native + `}[]`,
	} {
		if _, _, err := ApplyEditorialSEOPatch([]byte(raw), EditorialSEOPatch{Title: new("change")}); err == nil {
			t.Errorf("accepted ambiguous or unsupported envelope: %s", raw)
		}
	}
	if _, changed, err := ApplyEditorialSEOPatch([]byte(native+"}"), EditorialSEOPatch{Title: new(strings.Repeat("ї", 256)), Description: new(strings.Repeat("漢", 512))}); err != nil || !changed {
		t.Fatalf("rejected 256/512-character patch: changed=%t err=%v", changed, err)
	}
	for _, p := range []EditorialSEOPatch{{}, {Title: new(strings.Repeat("ї", 257))}, {Description: new(strings.Repeat("漢", 513))}, {TwitterDescription: new("\x00")}, {Title: new("\xff")}} {
		if _, _, err := ApplyEditorialSEOPatch([]byte(native+"}"), p); err == nil {
			t.Error("accepted invalid direct storage patch")
		}
	}
}
