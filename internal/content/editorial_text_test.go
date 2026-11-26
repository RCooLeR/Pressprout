package content

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

func TestSelectDraftText(t *testing.T) {
	const id = "2e28d7f7-a53a-47c4-91dd-74070df9db85"
	const other = "30813dec-85b9-406e-b055-c7ebdf92f55f"
	const paragraph = `{"id":"` + id + `","type":"core.paragraph","version":1,"attrs":{"text":"Перша грядка"}}`
	const heading = `{"id":"` + other + `","type":"core.heading","version":1,"attrs":{"text":"Unselected heading","level":2}}`
	const doc = `{"format":"pressprout.blocks","version":1,"seo":{"description":"Search text"},"blocks":[` + paragraph + `,` + heading + `]}`
	for _, tc := range []struct {
		name   string
		body   string
		fields []string
		want   map[string]string
	}{
		{"explicit localized selection", doc, []string{"block:" + id, "seo_description", "seo_title"}, map[string]string{"block:" + id: "Перша грядка", "seo_description": "Search text", "seo_title": ""}},
		{"title on legacy body", `[{"text":"Never sent"}]`, []string{"title"}, map[string]string{"title": "Saved title"}},
		{"no SEO on legacy body", `[]`, []string{"seo_title"}, nil},
		{"ambiguous selected identity", `{"format":"pressprout.blocks","version":1,"blocks":[` + paragraph + `,` + paragraph + `]}`, []string{"block:" + id}, nil},
		{"duplicate field", doc, []string{"title", "title"}, nil},
		{"missing block", doc, []string{"block:ffffffff-ffff-ffff-ffff-ffffffffffff"}, nil},
		{"unknown field", doc, []string{"seo_noindex"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SelectDraftText("Saved title", json.RawMessage(tc.body), tc.fields)
			if ok != (tc.want != nil) || (ok && !maps.Equal(got, tc.want)) {
				t.Fatalf("selected fields = %v, ok = %v", got, ok)
			}
		})
	}
}

func TestSelectDraftImageText(t *testing.T) {
	const id = "2e28d7f7-a53a-47c4-91dd-74070df9db85"
	const key = "block:" + id
	const image = `{"id":"` + id + `","type":"core.image","version":1,"attrs":{"version_id":"30813dec-85b9-406e-b055-c7ebdf92f55f","alt":"Shelf","caption":"Opening day"}}`
	doc := func(blocks string) json.RawMessage {
		return json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[` + blocks + `]}`)
	}
	decorative := strings.Replace(image, `"alt":"Shelf"`, `"alt":"","decorative":true`, 1)
	const reusedID = "9ae289ac-23df-4aa1-90c9-6974334292de"
	secondOccurrence := strings.NewReplacer(id, reusedID, "Shelf", "Stacks", "Opening day", "Reading room").Replace(image)
	for _, tc := range []struct {
		name, blocks string
		fields       []string
		want         map[string]string
	}{
		{"alt alone", image, []string{key + ":alt"}, map[string]string{key + ":alt": "Shelf"}},
		{"two fields on one occurrence", image, []string{key + ":caption", key + ":alt"}, map[string]string{key + ":alt": "Shelf", key + ":caption": "Opening day"}},
		{"reused media has independent text", image + "," + secondOccurrence, []string{key + ":alt", "block:" + reusedID + ":caption"}, map[string]string{key + ":alt": "Shelf", "block:" + reusedID + ":caption": "Reading room"}},
		{"visible decorative caption", decorative, []string{key + ":caption"}, map[string]string{key + ":caption": "Opening day"}},
		{"decorative alt", decorative, []string{key + ":alt"}, nil},
		{"whole image", image, []string{key}, nil},
		{"asset identity", image, []string{key + ":version_id"}, nil},
		{"ambiguous occurrence", image + "," + image, []string{key + ":alt"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SelectDraftText("Private title", doc(tc.blocks), tc.fields)
			if ok != (tc.want != nil) || !maps.Equal(got, tc.want) {
				t.Fatalf("selected image text: %v, ok=%v", got, ok)
			}
		})
	}
}

func TestSelectDraftSocialOverrides(t *testing.T) {
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"seo":{"title":"Private fallback","description":"Private description","social_title":"Explicit social","twitter_description":"Explicit twitter","noindex":true,"max_snippet":7},"blocks":[]}`)
	selected, ok := SelectDraftText("Private title", body, []string{"social_title", "social_description", "twitter_title", "twitter_description"})
	want := map[string]string{"social_title": "Explicit social", "social_description": "", "twitter_title": "", "twitter_description": "Explicit twitter"}
	if !ok || !maps.Equal(selected, want) {
		t.Fatalf("selected social overrides = %v, ok=%v", selected, ok)
	}
	for _, historical := range []string{`[]`, `{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"social_title":42}}`} {
		if _, ok := SelectDraftText("Private title", json.RawMessage(historical), []string{"social_title"}); ok {
			t.Fatal("accepted invalid social source")
		}
	}
	if selected, ok := SelectDraftText("Private title", json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`), []string{"twitter_title"}); !ok || selected["twitter_title"] != "" {
		t.Fatal("missing override inherited unrelated content")
	}
}

func TestEditorialRichFieldKeys(t *testing.T) {
	const base = "block:2e28d7f7-a53a-47c4-91dd-74070df9db85"
	for _, suffix := range []string{"", ":alt", ":caption", ":rich:0:0", ":rich:9999:9999"} {
		if _, ok := ParseEditorialBlockField(base + suffix); !ok {
			t.Fatalf("canonical key rejected: %s", suffix)
		}
	}
	for _, suffix := range []string{":rich:00:0", ":rich:0:01", ":rich:-1:0", ":rich:+1:0", ":rich:10000:0", ":rich:0:10000", ":rich:١:0", ":rich:０:0", ":rich:0:0:alt", ":rich:0", ":rich::0", ":RICH:0:0", ":href"} {
		if _, ok := ParseEditorialBlockField(base + suffix); ok {
			t.Fatalf("noncanonical key accepted: %s", suffix)
		}
	}
	for _, field := range []string{strings.ToUpper(base) + ":rich:0:0", "block:00000000-0000-0000-0000-000000000000:rich:0:0", "block:{2e28d7f7-a53a-47c4-91dd-74070df9db85}:rich:0:0"} {
		if _, ok := ParseEditorialBlockField(field); ok {
			t.Fatal("noncanonical block identity accepted")
		}
	}
	key, ok := ParseEditorialBlockField(base + ":rich:12:34")
	if !ok || key.Attribute != "rich" || key.Paragraph != 12 || key.Run != 34 {
		t.Fatal("rich ordinal parsing mismatch")
	}
}

func TestSelectDraftRichText(t *testing.T) {
	const id = "2e28d7f7-a53a-47c4-91dd-74070df9db85"
	const base = "block:" + id
	const raw = `{"id":"` + id + `","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Private before"},{"type":"hardBreak"},{"type":"text","text":" \u00a0Вибраний текст\u2003 ","marks":[{"type":"bold"},{"type":"italic"},{"type":"strike"},{"type":"code"},{"type":"link","attrs":{"href":"https://private.example/secret"}}]},{"type":"text","text":"Private after"}]},{"type":"paragraph","content":[{"type":"text","text":"Second selected"}]},{"type":"paragraph","content":[{"type":"text","text":" \t "}]},{"type":"paragraph","content":[{"type":"text","text":"Stored\nline"}]}]}}}`
	doc := func(blocks string) json.RawMessage {
		return json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[` + blocks + `]}`)
	}
	selected, ok := SelectDraftText("Private title", doc(raw), []string{base + ":rich:0:2", base + ":rich:1:0"})
	want := map[string]string{base + ":rich:0:2": " \u00a0Вибраний текст\u2003 ", base + ":rich:1:0": "Second selected"}
	if !ok || !maps.Equal(selected, want) {
		t.Fatalf("selected rich leaves: %v %v", selected, ok)
	}
	for _, field := range []string{base, base + ":alt", base + ":rich:0:1", base + ":rich:0:4", base + ":rich:4:0", base + ":rich:2:0", base + ":rich:3:0"} {
		if _, ok := SelectDraftText("Private title", doc(raw), []string{field}); ok {
			t.Fatalf("invalid rich target accepted: %s", field)
		}
	}
	for name, body := range map[string]json.RawMessage{
		"duplicate field":         doc(raw),
		"duplicate identity":      doc(raw + "," + raw),
		"duplicate text member":   doc(strings.Replace(raw, `"text":"Second selected"`, `"text":"Second selected","text":"Ambiguous"`, 1)),
		"duplicate mark":          doc(strings.Replace(raw, `{"type":"bold"}`, `{"type":"bold"},{"type":"bold"}`, 1)),
		"unsupported mark":        doc(strings.Replace(raw, `{"type":"bold"}`, `{"type":"underline"}`, 1)),
		"unsafe link":             doc(strings.Replace(raw, "https://private.example/secret", "javascript:alert(1)", 1)),
		"historical legacy array": json.RawMessage("[" + raw + "]"),
		"unknown rich version":    doc(strings.Replace(raw, `"version":1`, `"version":2`, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			fields := []string{base + ":rich:0:2"}
			if name == "duplicate field" {
				fields = append(fields, fields[0])
			}
			if _, ok := SelectDraftText("Private title", body, fields); ok {
				t.Fatal("invalid rich source accepted")
			}
		})
	}
	opaque := `{"id":"30813dec-85b9-406e-b055-c7ebdf92f55f","type":"plugin.private","version":99,"attrs":{"private":"Unselected private data"}}`
	if selected, ok := SelectDraftText("Private title", doc(raw+","+opaque), []string{base + ":rich:1:0"}); !ok || selected[base+":rich:1:0"] != "Second selected" {
		t.Fatal("unselected historical data changed disclosure")
	}
	// A single shared native node budget applies across selected root blocks.
	large := func(id string) string {
		return `{"id":"` + id + `","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[` + strings.TrimSuffix(strings.Repeat(`{"type":"text","text":"x"},`, 5000), ",") + `]}]}}}`
	}
	other := "30813dec-85b9-406e-b055-c7ebdf92f55f"
	if _, ok := SelectDraftText("", doc(large(id)+","+large(other)), []string{base + ":rich:0:0", "block:" + other + ":rich:0:0"}); ok {
		t.Fatal("selected rich nodes exceeded shared native budget")
	}
}

func TestEditorialRichLeafBoundaries(t *testing.T) {
	for _, text := range []string{" \tСад\u00a0 ", strings.Repeat("🙂", 2048), "👨‍👩‍👧‍👦 garden"} {
		if !ValidEditorialRichTextLeaf(text) {
			t.Fatal("valid Unicode rich leaf rejected")
		}
	}
	for _, text := range []string{"", " \t\u2003", "line\nline", "line\rline", "line\u2028line", "line\u2029line", "bad\x00", string([]byte{0xff}), strings.Repeat("🙂", 2049)} {
		if ValidEditorialRichTextLeaf(text) {
			t.Fatal("invalid rich leaf accepted")
		}
	}
}
