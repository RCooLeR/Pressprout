package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestWordPressSEOFocusProviders(t *testing.T) {
	yoast := convertWordPressSEO("yoast", "uk", sourceItem{Meta: append(seoSourceMeta(yoastSEOPrefix,
		"focuskw", " Огляд книжки ", "focuskeywords", `[{"keyword":"бібліотека","score":"bad"},{"keyword":"читання"}]`,
		"keywordsynonyms", `["книжковий огляд, рецензія","читальня",""]`),
		seoSourceMeta(rankMathSEOPrefix, "focus_keyword", "unselected target")...)})
	if yoast.Focus == nil || !reflect.DeepEqual(yoast.Focus.Phrases, []string{"Огляд книжки", "книжковий огляд", "рецензія"}) ||
		!reflect.DeepEqual(yoast.Focus.Related, [][]string{{"бібліотека", "читальня"}, {"читання"}}) ||
		yoast.Converted != 3 || len(yoast.Issues) != 1 || yoast.Issues["seo_unselected_provider"] != 1 {
		t.Fatal("Yoast focus targets and their own synonyms did not map in source order")
	}
	rank := convertWordPressSEO("rank-math", "en", sourceItem{Meta: seoSourceMeta(rankMathSEOPrefix,
		"focus_keyword", " shade trees, street cooling, heat resilience ")})
	if rank.Focus == nil || !reflect.DeepEqual(rank.Focus.Phrases, []string{"shade trees"}) ||
		!reflect.DeepEqual(rank.Focus.Related, [][]string{{"street cooling"}, {"heat resilience"}}) ||
		rank.Converted != 1 || len(rank.Issues) != 0 {
		t.Fatal("Rank Math additional focus phrases did not map as independent targets")
	}
}

func TestWordPressSEOFocusAdvisories(t *testing.T) {
	for _, tc := range []struct {
		name  string
		meta  []metaEntry
		issue string
	}{
		{"duplicate source rows", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "focuskw", "two"), "seo_focus_duplicate_metadata"},
		{"duplicate keyword member", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "focuskeywords",
			`[{"keyword":"first","keyword":"second"}]`), "seo_focus_ambiguous"},
		{"malformed JSON", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "focuskeywords", "[broken"), "seo_focus_invalid"},
		{"invalid related surrogate", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "focuskeywords",
			`[{"keyword":"Bad\ud800"}]`), "seo_focus_invalid"},
		{"invalid synonym surrogate", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "keywordsynonyms",
			`["Bad\ud800"]`), "seo_focus_invalid"},
		{"unknown payload", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "focuskeywords",
			`[{"keyword":"two","synonyms":"three"}]`), "seo_focus_ambiguous"},
		{"misaligned synonyms", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "focuskeywords",
			`[{"keyword":"two"}]`, "keywordsynonyms", `["unclear association"]`), "seo_focus_ambiguous"},
		{"synonyms without primary", seoSourceMeta(yoastSEOPrefix, "keywordsynonyms", `["orphan"]`), "seo_focus_ambiguous"},
		{"invalid empty token", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "keywordsynonyms", `["two,,three"]`), "seo_focus_invalid"},
		{"variant count", seoSourceMeta(yoastSEOPrefix, "focuskw", "one", "keywordsynonyms", `["a,b,c,d,e,f"]`), "seo_focus_limits"},
		{"byte length", seoSourceMeta(yoastSEOPrefix, "focuskw", strings.Repeat("я", storage.MaxSEOFocusPhraseBytes/2+1)), "seo_focus_limits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := convertWordPressSEO("yoast", "en", sourceItem{Meta: tc.meta})
			if out.Focus != nil || out.Converted != 0 || out.BlockPublication || len(out.Issues) != 1 || out.Issues[tc.issue] != 1 {
				t.Fatalf("unsafe focus proposal or wrong advisory: %v", out.Issues)
			}
		})
	}
	blankMeta := sourceItem{Meta: seoSourceMeta(yoastSEOPrefix, "focuskw", " ", "focuskeywords", "[]", "keywordsynonyms", `[""]`)}
	for _, item := range []sourceItem{{}, blankMeta} {
		selected := convertWordPressSEO("yoast", "en", item)
		if selected.Focus == nil || len(selected.Focus.Phrases) != 0 || len(selected.Focus.Related) != 0 || len(selected.Issues) != 0 {
			t.Fatal("missing or blank values for the selected provider did not propose an empty replacement")
		}
		if convertWordPressSEO("", "en", item).Focus != nil {
			t.Fatal("unselected provider proposed a private replacement")
		}
	}
}

func TestWordPressSEOFocusRankMathLargerTargetLists(t *testing.T) {
	phrases := make([]string, 0, 1+storage.MaxSEORelatedTargets+1)
	for i := range 2 + storage.MaxSEORelatedTargets {
		phrases = append(phrases, fmt.Sprintf("phrase %d", i+1))
	}
	convert := func(value string) seoConversion {
		return convertWordPressSEO("rank-math", "en", sourceItem{Meta: seoSourceMeta(rankMathSEOPrefix, "focus_keyword", value)})
	}
	twentyTargets := convert(strings.Join(phrases[:20], ","))
	if twentyTargets.Focus == nil || len(twentyTargets.Focus.Related) != 19 || len(twentyTargets.Issues) != 0 {
		t.Fatal("rank math lost independent focus targets")
	}
	withEmpty := convert(phrases[0] + ", ," + strings.Join(phrases[1:1+storage.MaxSEORelatedTargets], ",") + ",")
	if withEmpty.Focus == nil || len(withEmpty.Focus.Related) != storage.MaxSEORelatedTargets ||
		withEmpty.Focus.Phrases[0] != phrases[0] || withEmpty.Focus.Related[0][0] != phrases[1] ||
		withEmpty.Issues["seo_focus_empty_related"] != 2 || withEmpty.Converted != 1 || withEmpty.BlockPublication {
		t.Fatal("valid Rank Math targets or the ignored empty-position advisory were lost")
	}
	if missingPrimary := convert(" ,later"); missingPrimary.Focus != nil || missingPrimary.Issues["seo_focus_invalid"] != 1 {
		t.Fatal("an empty primary was inferred from a secondary target")
	}
	for _, aboveLimit := range []string{strings.Join(phrases, ","), strings.Repeat(",", maxWordPressFocusMetadataBytes+1)} {
		if out := convert(aboveLimit); out.Focus != nil || out.Issues["seo_focus_limits"] != 1 || out.BlockPublication {
			t.Fatal("over-limit proposal was accepted or held the publication")
		}
	}
}

func TestWordPressSEOFocusYoastWiderPhrases(t *testing.T) {
	const bytesInRealPhrase = 171
	primary := strings.Repeat("y", bytesInRealPhrase)
	related := make([]map[string]string, storage.MaxSEORelatedTargets)
	synonyms := make([]string, len(related)+1)
	for i := range related {
		related[i] = map[string]string{"keyword": fmt.Sprintf("related phrase %d", i+1), "score": "ok"}
	}
	synonyms[len(synonyms)-1] = "last related synonym"
	encode := func(value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	got := convertWordPressSEO("yoast", "en", sourceItem{Meta: seoSourceMeta(yoastSEOPrefix,
		"focuskw", primary, "focuskeywords", encode(related), "keywordsynonyms", encode(synonyms))})
	if got.Focus == nil || len(got.Focus.Related) != storage.MaxSEORelatedTargets ||
		got.Focus.Phrases[0] != primary || !reflect.DeepEqual(got.Focus.Related[len(related)-1], []string{related[len(related)-1]["keyword"], synonyms[len(synonyms)-1]}) {
		t.Fatal("wider Yoast phrases or related targets did not survive conversion")
	}
}

func TestWordPressSEOFocusFingerprintAndReport(t *testing.T) {
	wxr, acf, mapping := fixture(t)
	wxr = bytes.Replace(wxr, []byte(menuMeta(yoastSEOPrefix+"title", "Unmigrated SEO override")), nil, 1)
	target := newFakeTarget(mapping)
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New(), Publish: true}
	apply := func(raw []byte) Report {
		t.Helper()
		report, err := Apply(t.Context(), target, bytes.NewReader(raw), bytes.NewReader(acf), mapping, opts)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	needle := []byte("<wp:post_id>100</wp:post_id>")
	withMeta := func(meta string) []byte {
		return bytes.Replace(wxr, needle, append(bytes.Clone(needle), []byte(meta)...), 1)
	}
	const private = "private audition phrase"
	historical := withMeta(menuMeta(yoastSEOPrefix+"focuskw", private))
	apply(historical)
	old := target.items[100]
	opts.SEOProvider = "yoast"
	report := apply(historical)
	newItem := target.items[100]
	if old.SEOFocus != nil || newItem.SEOFocus == nil || newItem.Fingerprint != old.Fingerprint ||
		!bytes.Equal(newItem.Draft.Body, old.Draft.Body) || report.Outcomes["updated"] != 0 || !report.Complete {
		t.Fatal("private focus backfill changed the unchanged source body or its older checkpoint")
	}
	if got := report.Inventory.SEO.ConvertedMetadata; got != 1 {
		t.Fatalf("converted metadata = %d, want 1", got)
	}
	report = apply(withMeta(menuMeta(yoastSEOPrefix+"focuskw", private) + menuMeta(yoastSEOPrefix+"keywordsynonyms", "[invalid")))
	if target.items[100].SEOFocus != nil || report.Inventory.SEO.Issues["seo_focus_invalid"] != 1 ||
		target.items[100].PublishPath != old.PublishPath || report.PublicationHeld != 0 ||
		report.Outcomes["updated"] != 1 || !bytes.Contains(target.items[100].Draft.Body, []byte(private)) {
		t.Fatal("invalid focus proposal altered import publication policy")
	}
	receipt, err := json.Marshal(report)
	if err != nil || bytes.Contains(receipt, []byte(private)) {
		t.Fatal("private focus phrase leaked into the import report")
	}
}

func TestWordPressSEOFocusReplaysWithPostObjectGroup(t *testing.T) {
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), SEOProvider: "yoast"}
	mapping, definitions := templateCycleMapping(t, opts.SiteID)
	target := &templateCycleTarget{definitions: definitions, screenFixtureTarget: screenFixtureTarget{
		nestedFixtureTarget: nestedFixtureTarget{fakeTarget: *newFakeTarget(mapping)},
	}}
	wxr := templateCycleWXR("draft", "publish", menuMeta(yoastSEOPrefix+"focuskw", "cycle focus"))
	report, err := Apply(t.Context(), target, strings.NewReader(wxr), strings.NewReader(templateCycleACF), mapping, opts)
	focus := target.items[1].SEOFocus
	if err != nil || target.groups != 1 || focus == nil || !reflect.DeepEqual(focus.Phrases, []string{"cycle focus"}) ||
		report.Inventory.SEO.ConvertedMetadata != 1 {
		t.Fatalf("cycle replay lost its focus proposal or counted metadata twice: %v", err)
	}
	if target.items[2].SEOFocus == nil || len(target.items[2].SEOFocus.Phrases) != 0 {
		t.Fatal("cycle replay lost the explicit empty proposal")
	}
}

func TestWordPressSEOFocusCommittedReceipt(t *testing.T) {
	report := &Report{Inventory: newInventory(), Outcomes: make(map[string]int)}
	run := wordpressRun{report: report}
	err := run.recordWrite(1, storage.WordPressImportResult{Action: "unchanged", SEOFocusUpdated: true}, nil)
	if err != nil || report.SEOFocusUpdated != 1 || report.Outcomes["unchanged"] != 1 {
		t.Fatal("private write must have a separate committed count")
	}
}
