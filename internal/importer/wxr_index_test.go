package importer

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestWXRTermEvidencePreservesLegacyTermEncoding(t *testing.T) {
	const source = `<item xmlns:x="urn:other">
		<category domain="category" nicename="oak">Oak</category>
		<x:category domain="category" nicename="oak">Foreign element</x:category>
		<category domain="category" x:domain="topic" nicename="oak">Foreign attribute</category>
	</item>`
	var old struct {
		Terms []struct {
			Domain string `xml:"domain,attr" json:"domain"`
			Key    string `xml:"nicename,attr" json:"key"`
			Name   string `xml:",chardata" json:"name"`
		} `xml:"category"`
	}
	var current sourceItem
	if err := xml.Unmarshal([]byte(source), &old); err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal([]byte(source), &current); err != nil {
		t.Fatal(err)
	}
	legacyJSON, err := json.Marshal(old.Terms)
	if err != nil {
		t.Fatal(err)
	}
	currentJSON, err := json.Marshal(current.Terms)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(legacyJSON, currentJSON) {
		t.Fatal("new term evidence changed the legacy JSON representation")
	}
	if len(current.Terms) != 3 || current.Terms[0].Untrusted || !current.Terms[1].Untrusted || !current.Terms[2].Untrusted {
		t.Fatal("new term evidence did not distinguish native and foreign XML")
	}
	before, err := wxrItemDigest(current)
	if err != nil {
		t.Fatal(err)
	}
	current.Terms[1].Untrusted = false
	after, err := wxrItemDigest(current)
	if err != nil || before == after {
		t.Fatal("indexed reread ignored a change in term evidence")
	}
}

func TestWXRTermDefinitionRejectsAmbiguousNames(t *testing.T) {
	for _, names := range []string{
		"<wp:cat_name>One</wp:cat_name><wp:cat_name>Two</wp:cat_name>",
		"<wp:cat_name>One<other/>Two</wp:cat_name>",
	} {
		wxr := taxonomySelectorWXR(`<wp:category><wp:term_id>7</wp:term_id><wp:category_nicename>one</wp:category_nicename>`+names+"</wp:category>", "")
		var definitions []wxrTermDefinition
		if err := scanWXRWithTerms(strings.NewReader(wxr), nil, nil, nil, nil, func(term wxrTermDefinition) error {
			definitions = append(definitions, term)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(definitions) != 1 || !definitions[0].Invalid || definitions[0].AmbiguousIdentity ||
			definitions[0].ID != 7 || definitions[0].Slug != "one" {
			t.Fatalf("invalid term name changed the definition identity: %+v", definitions)
		}
	}
}

func TestIndexedWXRReadsOnlyChannelItemsWithInheritedNamespaces(t *testing.T) {
	const first = `<item><title>First</title><w:post_id>7</w:post_id><w:post_type>post</w:post_type><w:status>draft</w:status>
		<copy:encoded><![CDATA[UTF-8 test: ✓]]></copy:encoded>
		<w:postmeta><w:meta_key>synthetic</w:meta_key><w:meta_value>retained</w:meta_value></w:postmeta>
		<excerpt:encoded>Excerpt</excerpt:encoded></item>`
	const second = `<item xmlns:w="http://wordpress.org/export/1.2/"><title>Second</title><w:post_id>3</w:post_id>
		<post_type xmlns="https://wordpress.org/export/1.2/">page</post_type><w:status>publish</w:status>
		<w:post_password>private-fixture</w:post_password></item>`
	document := `<?xml version="1.0"?><rss xmlns="urn:outer" xmlns:w="urn:shadowed" xmlns:copy="http://purl.org/rss/1.0/modules/content/"
		xmlns:excerpt="https://wordpress.org/export/1.2/excerpt/"><channel xmlns="" xmlns:w="https://wordpress.org/export/1.2/">
		<w:wxr_version>1.2</w:wxr_version><nested><item><w:post_id>99</w:post_id></item></nested>
		<!-- item begins after this multi-byte comment: ✓ -->` + first + "  " + second + "</channel></rss>"
	var index wxrItemIndex
	info := newInventory()
	if err := scanIndexedWXR(strings.NewReader(document), &info, nil, nil, &index); err != nil {
		t.Fatal(err)
	}
	if info.Items != 2 || !slices.Equal(index.order, []int64{7, 3}) {
		t.Fatal("index did not retain channel item order")
	}
	for id, source := range map[int64]string{7: first, 3: second} {
		item, err := index.read(strings.NewReader(document), id)
		if err != nil {
			t.Fatal(err)
		}
		span := index.items[id]
		if span.offset != int64(strings.Index(document, source)) || span.size != int64(len(source)) {
			t.Fatal("item's recorded byte range includes neighboring XML")
		}
		if id == 7 && (item.Type != "post" || item.Status != "draft" || item.Body != "UTF-8 test: ✓" ||
			len(item.Meta) != 1 || item.Meta[0].Value != "retained" || item.Excerpt != "Excerpt") {
			t.Fatal("first indexed record lost inherited field namespaces")
		}
		if id == 3 && (item.Type != "page" || item.Status != "publish" || !item.Protected) {
			t.Fatal("second indexed record lost its inline namespace or protected state")
		}
	}
	if _, err := index.read(strings.NewReader(document), 99); err == nil {
		t.Fatal("ignored nested record was indexed")
	}
	for _, change := range [][2]string{{"retained", "replaced"}, {"draft", "other"}, {"private-fixture", "another-fixturE"}} {
		changed := bytes.ReplaceAll([]byte(document), []byte(change[0]), []byte(change[1]))
		id := int64(7)
		if change[0] == "private-fixture" {
			id = 3
		}
		if _, err := index.read(bytes.NewReader(changed), id); err == nil {
			t.Fatal("changed record passed indexed reread")
		}
	}
}

func TestIndexedWXRRejectsAmbiguousIDsAndSupportsLargeScopes(t *testing.T) {
	const header = `<rss xmlns:w="https://wordpress.org/export/1.2/"`
	const channel = `><channel><w:wxr_version>1.2</w:wxr_version>`
	const item = `<item><w:post_id>7</w:post_id><w:post_type>post</w:post_type></item>`
	var index wxrItemIndex
	if err := scanIndexedWXR(strings.NewReader(header+channel+item+item+"</channel></rss>"), nil, nil, func(DuplicatePostID) {}, &index); !errors.Is(err, ErrDuplicatePostIDs) {
		t.Fatal("index accepted ambiguous post identity")
	}
	var extra strings.Builder
	for n := range 100 {
		fmt.Fprintf(&extra, ` xmlns:extra%d="urn:%s"`, n, strings.Repeat("x", 256))
	}
	bigItem := `<item extra0:ignore="x" payload="` + strings.Repeat("y", maxWXRNamespaceScope+1) + `">
		<w:post_id>7</w:post_id><w:ignore xmlns:w="urn:local"><w:post_type>ignored</w:post_type></w:ignore>
		<w:post_type>post</w:post_type></item>`
	big := header + extra.String() + channel + bigItem + "</channel></rss>"
	if err := scanIndexedWXR(strings.NewReader(big), nil, nil, nil, &index); err != nil {
		t.Fatal(err)
	}
	if index.scope != "" {
		t.Fatal("oversized scope was cached instead of using per-item bindings")
	}
	got, err := index.read(strings.NewReader(big), 7)
	if err != nil || got.Type != "post" {
		t.Fatalf("could not reread indexed WXR with large scope and opening tag: %v", err)
	}
	used, err := usedWXRNamespaces(strings.NewReader(bigItem), index.namespaces)
	if err != nil || len(used) != 2 || used["w"] != "https://wordpress.org/export/1.2/" || used["extra0"] == "" {
		t.Fatal("item did not retain exactly its used inherited namespace bindings")
	}
}
