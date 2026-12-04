package docbundle

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const paragraphBody = `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"00000000-0000-4000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"Save a draft before publication."}}]}`

const richBody = `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"00000000-0000-4000-8000-000000000002","type":"core.heading","version":2,"attrs":{"level":2,"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Publication","marks":[{"type":"bold"}]}]}]}}},{"id":"00000000-0000-4000-8000-000000000003","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Read the instructions","marks":[{"type":"link","attrs":{"href":"https://example.org/help","target":"_blank"}}]}]}]}}}]}`

const listBody = `{"format":"pressprout.blocks","version":1,"list_blocks":["00000000-0000-4000-8000-000000000004"],"blocks":[{"id":"00000000-0000-4000-8000-000000000004","type":"core.list","version":1,"attrs":{"ordered":true,"start":2147483647,"items":[{"id":"00000000-0000-4000-8000-000000000005","content":[{"type":"text","text":"Save."}],"list":{"ordered":false,"items":[{"id":"00000000-0000-4000-8000-000000000006","content":[{"type":"text","text":"Then preview."}]}]}}]}}]}`

func draftBundle() Bundle {
	facts := strings.Repeat("a", 64)
	return Bundle{
		Format: Format, Version: Version, SoftwareRelease: "v0.1.0", DocsRevision: 1,
		SourceCommit: strings.Repeat("b", 40), RequiredLocales: []string{"en", "uk"},
		Topics:   []Topic{{ID: "get-started.first-article", FactsSHA256: facts}},
		Editions: []Edition{{TopicID: "get-started.first-article", Locale: "en", Title: "First article", Body: json.RawMessage(paragraphBody), FactsSHA256: facts, Status: DraftStatus}},
	}
}

func readyBundle() Bundle {
	bundle := draftBundle()
	bundle.RequiredLocales = SupportedLocales()
	bundle.Editions = []Edition{}
	for _, locale := range bundle.RequiredLocales {
		edition := draftBundle().Editions[0]
		edition.Locale, edition.Status = locale, Approved
		bundle.Editions = append(bundle.Editions, edition)
	}
	return bundle
}

func TestDraftAndReleaseCompleteness(t *testing.T) {
	bundle := draftBundle()
	if err := Validate(bundle, Draft); err != nil {
		t.Fatal(err)
	}
	if err := Validate(bundle, ReleaseReady); err == nil {
		t.Fatal("an unapproved draft claimed release readiness")
	}
	bundle.Editions[0].Status = Approved
	if err := Validate(bundle, ReleaseReady); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing declared Ukrainian edition: %v", err)
	}
	bundle.RequiredLocales = []string{"en"}
	if err := Validate(bundle, ReleaseReady); err != nil {
		t.Fatalf("complete English release: %v", err)
	}
	bundle.SoftwareRelease = "next"
	bundle.Editions = []Edition{}
	if err := Validate(bundle, Draft); err != nil {
		t.Fatalf("empty edition inventory must remain usable for authoring: %v", err)
	}
	bundle = readyBundle()
	if len(bundle.RequiredLocales) != 30 {
		t.Fatalf("update the full inventory fixture when the host languages change: %d", len(bundle.RequiredLocales))
	}
	if err := Validate(bundle, ReleaseReady); err != nil {
		t.Fatal(err)
	}
	for _, status := range []Status{DraftStatus, TechnicallyChecked, LanguageReviewed} {
		bundle.Editions[0].Status = status
		if err := Validate(bundle, ReleaseReady); err == nil {
			t.Fatalf("release-ready accepted %s", status)
		}
	}
	bundle = readyBundle()
	bundle.Editions = bundle.Editions[1:]
	if err := Validate(bundle, ReleaseReady); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing required edition: %v", err)
	}
}

func TestIndependentLocaleDocuments(t *testing.T) {
	bundle := draftBundle()
	uk := bundle.Editions[0]
	uk.Locale, uk.Title, uk.Body = "uk", "Перший допис", json.RawMessage(richBody)
	bundle.Editions = append(bundle.Editions, uk)
	if err := Validate(bundle, Draft); err != nil {
		t.Fatalf("independent paragraph/heading/block identities were rejected: %v", err)
	}
	uk.FactsSHA256 = strings.Repeat("c", 64)
	bundle.Editions[1] = uk
	if err := Validate(bundle, Draft); err == nil || !strings.Contains(err.Error(), "facts_sha256") {
		t.Fatalf("stale native-language facts were accepted: %v", err)
	}
}

func TestInventoryAndMetadataRejections(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Bundle)
	}{
		{"format", func(b *Bundle) { b.Format = "other" }},
		{"version", func(b *Bundle) { b.Version = 2 }},
		{"release prefix", func(b *Bundle) { b.SoftwareRelease = "0.1.0" }},
		{"release alias", func(b *Bundle) { b.SoftwareRelease = "latest" }},
		{"release prerelease", func(b *Bundle) { b.SoftwareRelease = "v0.1.0-beta" }},
		{"release leading zero", func(b *Bundle) { b.SoftwareRelease = "v01.0.0" }},
		{"revision", func(b *Bundle) { b.DocsRevision = 0 }},
		{"short source", func(b *Bundle) { b.SourceCommit = "abcdef1" }},
		{"uppercase source", func(b *Bundle) { b.SourceCommit = strings.Repeat("A", 40) }},
		{"empty locales", func(b *Bundle) { b.RequiredLocales = []string{} }},
		{"duplicate locale", func(b *Bundle) { b.RequiredLocales = []string{"en", "en"} }},
		{"noncanonical locale", func(b *Bundle) { b.RequiredLocales = []string{"EN"} }},
		{"unshipped locale", func(b *Bundle) { b.RequiredLocales = []string{"eo"} }},
		{"no topics", func(b *Bundle) { b.Topics = nil }},
		{"duplicate topic", func(b *Bundle) { b.Topics = append(b.Topics, b.Topics[0]) }},
		{"topic path", func(b *Bundle) { b.Topics[0].ID = "../article" }},
		{"topic digest", func(b *Bundle) { b.Topics[0].FactsSHA256 = "not-a-digest" }},
		{"undeclared topic", func(b *Bundle) { b.Editions[0].TopicID = "other.article" }},
		{"undeclared locale", func(b *Bundle) { b.Editions[0].Locale = "fr" }},
		{"duplicate edition", func(b *Bundle) { b.Editions = append(b.Editions, b.Editions[0]) }},
		{"null editions", func(b *Bundle) { b.Editions = nil }},
		{"empty title", func(b *Bundle) { b.Editions[0].Title = "" }},
		{"multiline title", func(b *Bundle) { b.Editions[0].Title = "A\nB" }},
		{"title whitespace", func(b *Bundle) { b.Editions[0].Title = " title " }},
		{"title bound", func(b *Bundle) { b.Editions[0].Title = strings.Repeat("x", 1025) }},
		{"unknown status", func(b *Bundle) { b.Editions[0].Status = "published" }},
		{"body bound", func(b *Bundle) { b.Editions[0].Body = bytes.Repeat([]byte(" "), MaxBodyBytes+1) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			bundle := draftBundle()
			test.edit(&bundle)
			if err := Validate(bundle, Draft); err == nil {
				t.Fatal("accepted invalid metadata")
			}
		})
	}
	if err := Validate(draftBundle(), Mode(99)); err == nil {
		t.Fatal("accepted an unknown mode")
	}
}

func TestStrictJSONAndNativeContent(t *testing.T) {
	bundle := draftBundle()
	valid, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{
		"empty":            {},
		"trailing":         append(bytes.Clone(valid), []byte(" {}")...),
		"null":             []byte("null"),
		"unknown member":   bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":1,"digest":"invented"`), 1),
		"duplicate member": bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1),
		"unknown topic":    bytes.Replace(valid, []byte(`"topics":[{`), []byte(`"topics":[{"file":"ignored",`), 1),
		"case alias":       bytes.Replace(valid, []byte(`"docs_revision"`), []byte(`"Docs_Revision"`), 1),
		"size bound":       make([]byte, MaxBundleBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(raw); err == nil {
				t.Fatal("accepted ambiguous or unsupported JSON")
			}
		})
	}
	invalidBodies := map[string]string{
		"opaque module":        strings.Replace(paragraphBody, "core.paragraph", "example.widget", 1),
		"live image":           strings.Replace(paragraphBody, "core.paragraph", "core.image", 1),
		"unknown attrs":        strings.Replace(paragraphBody, `"text":`, `"unrecognized":true,"text":`, 1),
		"case attrs":           strings.Replace(paragraphBody, `"text":`, `"Text":`, 1),
		"duplicate attrs":      strings.Replace(paragraphBody, `"text":`, `"text":"ambiguous","text":`, 1),
		"unknown body":         strings.Replace(paragraphBody, `"blocks":`, `"seo":{},"blocks":`, 1),
		"unsupported version":  strings.Replace(paragraphBody, `"type":"core.paragraph","version":1`, `"type":"core.paragraph","version":2`, 1),
		"invalid identity":     strings.Replace(paragraphBody, "00000000-0000-4000-8000-000000000001", "not-an-occurrence", 1),
		"unsafe link":          strings.Replace(richBody, "https://example.org/help", "javascript:alert(1)", 1),
		"unknown rich node":    strings.Replace(richBody, `"type":"text","text":"Publication"`, `"type":"text","extra":true,"text":"Publication"`, 1),
		"unknown link attrs":   strings.Replace(richBody, `"href":`, `"title":"ignored","href":`, 1),
		"unselected list":      strings.Replace(listBody, `"list_blocks":["00000000-0000-4000-8000-000000000004"],`, "", 1),
		"unknown list item":    strings.Replace(listBody, `"content":[{"type":"text","text":"Save."}]`, `"extra":1,"content":[{"type":"text","text":"Save."}]`, 1),
		"colliding identities": strings.ReplaceAll(listBody, "00000000-0000-4000-8000-000000000005", "00000000-0000-4000-8000-000000000004"),
		"no blocks":            `{"format":"pressprout.blocks","version":1,"blocks":[]}`,
	}
	for name, body := range invalidBodies {
		t.Run(name, func(t *testing.T) {
			bundle := draftBundle()
			bundle.Editions[0].Body = json.RawMessage(body)
			raw, err := json.Marshal(bundle)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Decode(raw); err == nil {
				t.Fatal("accepted unsupported or silently omitted native content")
			}
		})
	}
	for _, body := range []string{paragraphBody, richBody, listBody} {
		bundle.Editions[0].Body = json.RawMessage(body)
		if err := Validate(bundle, Draft); err != nil {
			t.Fatalf("supported native body rejected: %v", err)
		}
	}
}

func TestCanonicalIdentityAndNonMutation(t *testing.T) {
	bundle := draftBundle()
	bundle.Editions[0].Body = json.RawMessage(listBody)
	second := Topic{ID: "other.topic", FactsSHA256: strings.Repeat("d", 64)}
	bundle.Topics = append(bundle.Topics, second)
	edition := bundle.Editions[0]
	edition.Locale = "uk"
	bundle.Editions = append(bundle.Editions, edition)
	before, _ := json.Marshal(bundle)
	raw, err := CanonicalJSON(bundle, Draft)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(bundle)
	if !bytes.Equal(before, after) {
		t.Fatal("canonical encoding mutated its caller")
	}
	permuted, err := Decode(before)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(permuted.Topics)
	slices.Reverse(permuted.RequiredLocales)
	slices.Reverse(permuted.Editions)
	permuted.Editions[0].Body = json.RawMessage(strings.Replace(listBody, `"format":"pressprout.blocks","version":1`, `"version":1, "format":"pressprout.blocks"`, 1))
	other, err := CanonicalJSON(permuted, Draft)
	if err != nil || !bytes.Equal(raw, other) {
		t.Fatalf("unordered inventories or JSON object order changed identity: %v", err)
	}
	digest, err := Fingerprint(bundle, Draft)
	if err != nil || len(digest) != 64 {
		t.Fatalf("fingerprint: %q %v", digest, err)
	}
	roundTrip, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Fingerprint(roundTrip, Draft)
	if err != nil || digest != again {
		t.Fatalf("canonical round trip changed identity: %v", err)
	}
	roundTrip.DocsRevision++
	changed, err := Fingerprint(roundTrip, Draft)
	if err != nil || digest == changed {
		t.Fatalf("documentation correction did not change identity: %v", err)
	}
	locales := SupportedLocales()
	locales[0] = "changed"
	if reflect.DeepEqual(locales, SupportedLocales()) {
		t.Fatal("supported locale inventory leaked mutable authority")
	}
}
