package importer

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestSEOInventoryPrioritizesLatePublicationBlockers(t *testing.T) {
	info := newInventory()
	if err := info.selectSEOProvider("yoast"); err != nil {
		t.Fatal(err)
	}
	// In a site that switched plugins, nearly every article can have old
	// metadata. A blocker near the end must still appear in the bounded receipt.
	advisory := sourceItem{Type: "post", Meta: []metaEntry{{Key: "rank_math_description", Value: "private old description"}}}
	for i := range maxReportDetails + 3 {
		info.record(advisory, "en")
		info.recordSEO(int64(i+1), convertWordPressSEO("yoast", "en", advisory))
	}
	blocker := sourceItem{Type: "post", Meta: []metaEntry{
		{Key: "_yoast_wpseo_title", Value: "private new title"},
		{Key: "_yoast_wpseo_canonical", Value: "https://private.invalid/old-path"},
	}}
	info.record(blocker, "en")
	info.recordSEO(2000, convertWordPressSEO("yoast", "en", blocker))
	report := info.SEO
	if len(report.Examples) != maxReportDetails || report.OmittedExamples != 4 || report.BlockedItems != 1 ||
		report.ConvertedMetadata != 1 || report.ConvertedItems != 1 || info.Unsupported["seo_metadata"] != maxReportDetails+4 {
		t.Fatalf("incorrect bounded SEO inventory: examples=%d omitted=%d blocked=%d converted=%d outstanding=%d",
			len(report.Examples), report.OmittedExamples, report.BlockedItems, report.ConvertedMetadata, info.Unsupported["seo_metadata"])
	}
	last := report.Examples[len(report.Examples)-1]
	if last.ExternalID != 2000 || !last.BlocksPublication || len(last.Issues) != 1 || last.Issues[0] != "seo_unsupported_canonical" {
		t.Fatalf("late publication blocker missing: %+v", last)
	}
	raw, err := json.Marshal(info)
	if err != nil || bytes.Contains(raw, []byte("private")) {
		t.Fatal("unserializable inventory or source SEO values in receipt")
	}
}

func TestWordPressSEOProfileSelection(t *testing.T) {
	const mappingJSON = `{"source_key":"seo","types":{"post":{"type_id":"00000000-0000-0000-0000-000000000001","locale":"en"}},"seo_provider":"yoast"}`
	mapping, err := ReadMapping(strings.NewReader(mappingJSON))
	if err != nil || mapping.SEOProvider != "yoast" {
		t.Fatalf("valid mapping profile: %v", err)
	}
	if _, err := ReadMapping(strings.NewReader(strings.Replace(mappingJSON, "yoast", "other", 1))); err == nil {
		t.Fatal("accepted unknown provider in mapping")
	}
	if _, err := Apply(t.Context(), nil, nil, nil, mapping, Options{SEOProvider: "rank-math"}); err == nil || !strings.Contains(err.Error(), "differs") {
		t.Fatalf("conflicting CLI and mapping profiles: %v", err)
	}
	if _, err := InspectWordPress(nil, nil, nil, "unknown"); err == nil {
		t.Fatal("inventory accepted unknown provider")
	}
}
