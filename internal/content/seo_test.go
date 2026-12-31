package content

import (
	"encoding/json"
	"strings"
	"testing"
)

func BenchmarkReadSEOImportedRevision(b *testing.B) {
	const fragment = `<aside class="source-markup"><p>Editorial context and imported source text.</p></aside>`
	source := strings.Repeat(fragment, 480*1024/len(fragment))
	block, err := json.Marshal(source)
	if err != nil {
		b.Fatal(err)
	}
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"c0473094-89e8-441a-90df-62bf865adea7","type":"core.paragraph","version":1,"attrs":{"text":"Imported revision"}},
		{"id":"88ac95a2-597b-43c6-b601-d4fcc3e81c0a","type":"wordpress.source","version":1,"attrs":{"post_id":"1","source_html":` +
		string(block) + `}}],"seo":{"title":"Imported metadata","noindex":true,"max_snippet":0}}`)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		if seo := ReadSEO(body); seo.Title != "Imported metadata" || !seo.NoIndex {
			b.Fatal("benchmark fixture did not load SEO")
		}
	}
}

func TestNativeSEORevision(t *testing.T) {
	good := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"title":"Мета","social_description":"Description","noindex":true,"canonical_content_id":"c0473094-89e8-441a-90df-62bf865adea7"}}`)
	if _, native, err := ParseBlocks(good); !native || err != nil {
		t.Fatalf("native metadata returned %t, %v", native, err)
	}
	if m := ReadSEO(good); m.Title != "Мета" || m.SocialDescription != "Description" || m.CanonicalContentID.String() != "c0473094-89e8-441a-90df-62bf865adea7" || !m.NoIndex {
		t.Fatalf("metadata did not round trip: %+v", m)
	}
	jpTitle, jpDesc := strings.Repeat("あ", 256), strings.Repeat("漢", 512)
	jpDoc := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"title":"` + jpTitle + `","description":"` + jpDesc + `"}}`)
	if _, native, err := ParseBlocks(jpDoc); !native || err != nil {
		t.Fatalf("256/512 Japanese SEO text was rejected: %t, %v", native, err)
	}
	if m := ReadSEO(jpDoc); m.Title != jpTitle || m.Description != jpDesc {
		t.Fatalf("Japanese SEO text did not round trip: %d/%d", len(m.Title), len(m.Description))
	}
	if _, _, err := ParseBlocks([]byte("{\"format\":\"pressprout.blocks\",\"version\":1,\"blocks\":[],\"seo\":{\"description\":\"\xff\"}}")); err == nil {
		t.Error("accepted broken UTF-8 in SEO description")
	}
	for _, bad := range []string{
		`{"noindex":"true"}`, `{"noindex":null}`, `{"title":false}`, `{"title":null}`, `{"title":"a\nb"}`,
		`{"canonical_content_id":"other"}`, `{"canonical_content_id":null}`, `{"canonical":"https://other.test"}`, `{"title":"` + strings.Repeat("г", 257) + `"}`,
		`{"title":"` + strings.Repeat("あ", 257) + `"}`, `{"description":"` + strings.Repeat("あ", 513) + `"}`,
	} {
		raw := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":` + bad + `}`)
		if _, _, err := ParseBlocks(raw); err == nil {
			t.Errorf("accepted invalid metadata %s", bad)
		}
		if m := ReadSEO(raw); m != (SEO{}) {
			t.Errorf("used invalid metadata %s: %+v", bad, m)
		}
	}
	if m := ReadSEO([]byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"title":23,"noindex":true}}`)); !m.NoIndex || m.Title != "" {
		t.Fatalf("historical metadata should still honor noindex: %+v", m)
	}
	if m := ReadSEO([]byte(`{"seo":{"noindex":true}}`)); m != (SEO{}) {
		t.Fatalf("interpreted an opaque legacy document: %+v", m)
	}
	if _, _, err := ParseBlocks([]byte(`{"seo":{"description":"hi"}}`)); err == nil ||
		!strings.Contains(err.Error(), "format") || !strings.Contains(err.Error(), "version") || !strings.Contains(err.Error(), "blocks") {
		t.Fatalf("bare seo document write error = %v, want error naming format/version/blocks", err)
	}
}

func TestReadSEOHistoricalEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      SEO
	}{
		{"exact names", `{"Format":"pressprout.blocks","version":1,"seo":{"noindex":true}}`, SEO{}},
		{"exact case on version", `{"format":"pressprout.blocks","Version":1,"seo":{"noindex":true}}`, SEO{}},
		{"exact case on SEO", `{"format":"pressprout.blocks","version":1,"SEO":{"noindex":true}}`, SEO{}},
		{"upper case ignored", `{"format":"pressprout.blocks","version":1,"seo":{"noindex":true},"SEO":{"noindex":false}}`, SEO{NoIndex: true}},
		{"escaped name", `{"f\u006frmat":"pressprout.blocks","version":1,"s\u0065o":{"noindex":true}}`, SEO{NoIndex: true}},
		{"last duplicate wins", `{"format":42,"format":"pressprout.blocks","version":{},"version":1,"seo":{"nofollow":true},"seo":{"noindex":true}}`, SEO{NoIndex: true}},
		{"last null version", `{"format":"pressprout.blocks","version":1,"version":null,"seo":{"noindex":true}}`, SEO{}},
		{"last null SEO", `{"format":"pressprout.blocks","version":1,"seo":{"noindex":true},"seo":null}`, SEO{}},
		{"invalid ignored field still fails document", `{"format":"pressprout.blocks","version":1,"seo":{"noindex":true},"blocks":[}`, SEO{}},
		{"trailing value", `{"format":"pressprout.blocks","version":1,"seo":{"noindex":true}}[]`, SEO{}},
		{"retained invalid UTF-8 outside SEO", "{\"format\":\"pressprout.blocks\",\"version\":1,\"blocks\":[\"\xff\"],\"seo\":{\"noindex\":true}}", SEO{NoIndex: true}},
		{"retained malformed string inside SEO", `{"format":"pressprout.blocks","version":1,"seo":{"title":"\ud800","noindex":true}}`, SEO{NoIndex: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReadSEO(json.RawMessage(tc.raw)); got != tc.want {
				t.Fatalf("ReadSEO = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestNativeTwitterAndRobotsSEO(t *testing.T) {
	zero, unlimited := 0, -1
	metadata := SEO{
		TwitterTitle: "Мета", TwitterDescription: "Twitter summary",
		NoFollow: true, NoArchive: true, NoSnippet: true, NoImageIndex: true, NoTranslate: true,
		MaxSnippet: &zero, MaxVideoPreview: &unlimited, MaxImagePreview: "large",
	}
	encode := func(value string) json.RawMessage {
		return json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[
			{"id":"c0473094-89e8-441a-90df-62bf865adea7","type":"core.paragraph","version":1,"attrs":{"text":"Retained paragraph"}}
		],"seo":` + value + `}`)
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	raw := encode(string(data))
	if _, native, err := ParseBlocks(raw); !native || err != nil {
		t.Fatalf("serialized metadata was rejected: %v", err)
	}
	read := ReadSEO(raw)
	if got, _ := json.Marshal(read); string(got) != string(data) {
		t.Fatalf("metadata round trip = %s, want %s", got, data)
	}
	for _, value := range []string{
		`{"max_snippet":2147483647,"max_video_preview":-1,"max_image_preview":"standard"}`,
		`{"max_snippet":0,"max_video_preview":2147483647,"max_image_preview":"none"}`,
	} {
		if _, _, err := ParseBlocks(encode(value)); err != nil {
			t.Errorf("rejected boundary metadata %s: %v", value, err)
		}
	}
	for _, bad := range []string{
		`{"nofollow":"true"}`, `{"noarchive":null}`, `{"nosnippet":1}`,
		`{"noimageindex":[]}`, `{"notranslate":{}}`, `{"max_video_preview":null}`,
		`{"max_snippet":-2}`, `{"max_snippet":2147483648}`, `{"max_video_preview":1.5}`,
		`{"max_video_preview":1e1}`, `{"max_snippet":"5"}`, `{"max_image_preview":"SMALL"}`,
		`{"twitter_title":"a\u0000"}`, `{"twitter_title":"\ud800"}`,
		`{"twitter_description":"` + strings.Repeat("г", 513) + `"}`,
	} {
		if _, _, err := ParseBlocks(encode(bad)); err == nil {
			t.Errorf("accepted invalid metadata %s", bad)
		}
	}
	historical := encode(`{"title":23,"social_title":"ignored", "noindex":true,"nofollow":true,
		"noarchive":true,"nosnippet":true,"noimageindex":true,"notranslate":false,"max_snippet":0,
		"max_video_preview":-4,"max_image_preview":"none","unknown":10}`)
	read = ReadSEO(historical)
	if !read.NoIndex || !read.NoFollow || !read.NoArchive || !read.NoSnippet || !read.NoImageIndex || read.NoTranslate ||
		read.MaxSnippet == nil || *read.MaxSnippet != 0 || read.MaxVideoPreview != nil || read.MaxImagePreview != "none" ||
		read.Title != "" || read.SocialTitle != "" {
		t.Fatalf("historical metadata did not retain only valid restrictions: %+v", read)
	}
	if blocks := PublicBlocks(historical); len(blocks) != 1 || blocks[0].Text != "Retained paragraph" {
		t.Fatalf("historical metadata hid visible content: %+v", blocks)
	}
}
