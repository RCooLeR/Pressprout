package importer

import (
	"maps"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func seoSourceMeta(prefix string, pairs ...string) []metaEntry {
	var out []metaEntry
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, metaEntry{Key: prefix + pairs[i], Value: pairs[i+1]})
	}
	return out
}

func TestWordPressSEOYoast(t *testing.T) {
	item := sourceItem{Title: "A &amp; B", Link: "https://old.invalid/post/?p=44"}
	item.Meta = append(seoSourceMeta(yoastSEOPrefix,
		"title", "%%title%% | Guide",
		"metadesc", "Desc &amp; overview",
		"opengraph-title", "OG title",
		"opengraph-description", "OG description",
		"twitter-title", "Twitter title",
		"twitter-description", "Twitter description",
		"canonical", "https://OLD.invalid/post/?p=44",
		"meta-robots-noindex", "1",
		"meta-robots-nofollow", "1",
		"meta-robots-adv", "noarchive, nosnippet,noimageindex,notranslate",
		"opengraph-image", "https://old.invalid/private.png",
		"focuskw", "source-only analysis"),
		seoSourceMeta(rankMathSEOPrefix, "title", "unselected provider text")...)
	got := convertWordPressSEO("yoast", "en", item)
	want := content.SEO{
		Title: "A & B | Guide", Description: "Desc & overview", SocialTitle: "OG title", SocialDescription: "OG description",
		TwitterTitle: "Twitter title", TwitterDescription: "Twitter description",
		NoIndex: true, NoFollow: true, NoArchive: true, NoSnippet: true, NoImageIndex: true, NoTranslate: true,
	}
	issues := map[string]int{"seo_unsupported_social_image": 1, "seo_unselected_provider": 1}
	if got.Metadata != want || got.Converted != 11 || got.Focus == nil || len(got.Focus.Phrases) != 1 ||
		got.Focus.Phrases[0] != "source-only analysis" || got.BlockPublication || !maps.Equal(got.Issues, issues) {
		t.Fatalf("unexpected metadata or counters: %+v", got)
	}
	disabled := convertWordPressSEO("", "en", item)
	if disabled.Metadata != (content.SEO{}) || disabled.Converted != 0 || disabled.Issues != nil || disabled.BlockPublication {
		t.Fatalf("unselected provider returned a conversion: %+v", disabled)
	}
}

func TestWordPressSEOYoastRestrictions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pairs   []string
		reason  string
		noindex bool
	}{
		{"known index and follow", []string{"meta-robots-noindex", "2", "meta-robots-nofollow", "0"}, "", false},
		{"explicit inherited robots", []string{"meta-robots-noindex", "0"}, "seo_inherited_robots", false},
		{"invalid tri-state", []string{"meta-robots-noindex", "true"}, "seo_invalid_robots", false},
		{"unknown advanced directive", []string{"meta-robots-noindex", "1", "meta-robots-adv", "noarchive,unknown"}, "seo_invalid_robots", true},
		{"advanced legacy none", []string{"meta-robots-adv", "none"}, "", false},
		{"ambiguous old and new", []string{"meta-robots-noindex", "2", "meta-robots", "noindex"}, "seo_legacy_robots_conflict", true},
		{"duplicate noindex", []string{"meta-robots-noindex", "1", "meta-robots-noindex", "2"}, "seo_duplicate_metadata", false},
		{"cross-page canonical", []string{"canonical", "https://old.invalid/different"}, "seo_unsupported_canonical", false},
		{"canonical with credentials", []string{"canonical", "https://u@old.invalid/page/"}, "seo_unsupported_canonical", false},
		{"unrecognized directive field", []string{"custom_robots", "unknown"}, "seo_unrecognized_restriction", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := sourceItem{Link: "https://old.invalid/page/", Meta: seoSourceMeta(yoastSEOPrefix, tc.pairs...)}
			got := convertWordPressSEO("yoast", "en", item)
			if got.BlockPublication != (tc.reason != "") || got.Metadata.NoIndex != tc.noindex ||
				tc.reason != "" && got.Issues[tc.reason] != 1 {
				t.Fatalf("wrong publication hold or counters: %+v", got)
			}
		})
	}
}

func TestWordPressSEORankMathRobotsAndTwitter(t *testing.T) {
	item := sourceItem{Title: "Opening remarks", Link: "https://old.invalid/notes/",
		Meta: seoSourceMeta(rankMathSEOPrefix,
			"title", "%title% | Forum",
			"description", "Search description",
			"facebook_title", "Facebook title",
			"facebook_description", "Facebook description",
			"twitter_use_facebook", "off",
			"twitter_title", "Independent &amp; exact",
			"twitter_description", "Independent description",
			"robots", `a:4:{i:0;s:7:"noindex";i:1;s:8:"nofollow";i:2;s:9:"noarchive";i:3;s:12:"noimageindex";}`,
			"advanced_robots", `a:3:{s:11:"max-snippet";i:0;s:17:"max-video-preview";s:2:"-1";s:17:"max-image-preview";s:4:"none";}`,
			"canonical_url", "https://old.invalid/notes/")}
	got := convertWordPressSEO("rank-math", "en", item)
	meta := got.Metadata
	if got.BlockPublication || got.Converted != 10 || len(got.Issues) != 0 ||
		meta.Title != "Opening remarks | Forum" || meta.Description != "Search description" ||
		meta.TwitterTitle != "Independent & exact" || meta.TwitterDescription != "Independent description" ||
		meta.SocialTitle != "Facebook title" || meta.SocialDescription != "Facebook description" ||
		!meta.NoIndex || !meta.NoFollow || !meta.NoArchive || !meta.NoImageIndex ||
		meta.MaxSnippet == nil || *meta.MaxSnippet != 0 || meta.MaxVideoPreview == nil || *meta.MaxVideoPreview != -1 || meta.MaxImagePreview != "none" {
		t.Fatalf("unexpected Rank Math import: %+v", got)
	}

	for _, tc := range []struct{ value, wanted, reason string }{
		{"", "", "seo_inactive_twitter_metadata"},
		{"0", "", "seo_inactive_twitter_metadata"},
		{"on", "", "seo_inactive_twitter_metadata"},
		{"true", "", "seo_inactive_twitter_metadata"},
		{"off", "Twitter", ""},
		{"false", "Twitter", ""},
		{" off ", "", "seo_invalid_twitter_setting"},
		{"unexpected", "", "seo_invalid_twitter_setting"},
	} {
		item.Meta = seoSourceMeta(rankMathSEOPrefix, "twitter_use_facebook", tc.value, "facebook_title", "Facebook", "twitter_title", "Twitter")
		out := convertWordPressSEO("rank-math", "en", item)
		if out.Metadata.TwitterTitle != tc.wanted || out.BlockPublication || (tc.reason != "" && out.Issues[tc.reason] != 1) {
			t.Errorf("wrong Twitter policy for %q: %+v", tc.value, out)
		}
	}
}

func TestWordPressSEORankMathIndependentTwitterFallback(t *testing.T) {
	item := sourceItem{Meta: seoSourceMeta(rankMathSEOPrefix, "twitter_use_facebook", "off",
		"title", "Search title", "facebook_title", "Facebook title", "facebook_description", "Facebook description")}
	got := convertWordPressSEO("rank-math", "en", item)
	if got.BlockPublication || got.Metadata.TwitterTitle != "Search title" || got.Metadata.TwitterDescription != "" ||
		got.Issues["seo_unresolved_twitter_fallback"] != 1 || got.Converted != 4 {
		t.Fatalf("independent Twitter fallback was not accounted for: %+v", got)
	}
}

func TestWordPressSEOConflictingRankMathDirectives(t *testing.T) {
	for _, tc := range []struct {
		robots string
		index  bool
		follow bool
	}{
		{`a:2:{i:0;s:5:"index";i:1;s:7:"noindex";}`, true, false},
		{`a:2:{i:0;s:8:"nofollow";i:1;s:6:"follow";}`, false, true},
		{"all,none", true, true},
	} {
		got := convertWordPressSEO("rank-math", "en", sourceItem{Meta: seoSourceMeta(rankMathSEOPrefix, "robots", tc.robots)})
		if !got.BlockPublication || got.Issues["seo_conflicting_robots"] != 1 || got.Converted != 0 ||
			got.Metadata.NoIndex != tc.index || got.Metadata.NoFollow != tc.follow {
			t.Errorf("conflicting directives did not keep the strongest known restrictions: %+v", got)
		}
	}
}

func TestWordPressSEORankMathMalformedRobots(t *testing.T) {
	for _, tc := range []struct{ name, key, value, reason string }{
		{"empty robots inherit", "robots", `a:0:{}`, "seo_inherited_robots"},
		{"invalid string length", "robots", `a:1:{i:0;s:6:"noindex";}`, "seo_invalid_robots"},
		{"duplicate key", "robots", `a:2:{i:0;s:7:"noindex";i:0;s:5:"index";}`, "seo_invalid_robots"},
		{"extra trailing data", "robots", `a:1:{i:0;s:7:"noindex";}extra`, "seo_invalid_robots"},
		{"nested PHP", "robots", `a:1:{i:0;a:1:{i:0;s:7:"noindex";}}`, "seo_invalid_robots"},
		{"PHP object", "robots", `O:8:"stdClass":0:{}`, "seo_invalid_robots"},
		{"out of range", "advanced_robots", `a:1:{s:11:"max-snippet";s:10:"2147483648";}`, "seo_invalid_robots"},
		{"unknown key", "advanced_robots", `a:1:{s:7:"missing";i:5;}`, "seo_invalid_robots"},
		{"conflicting limits", "advanced_robots", "max-snippet:0,max-snippet=40", "seo_conflicting_robots"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := convertWordPressSEO("rank-math", "en", sourceItem{Meta: seoSourceMeta(rankMathSEOPrefix, tc.key, tc.value)})
			if !got.BlockPublication || got.Issues[tc.reason] == 0 || got.Converted != 0 {
				t.Fatalf("did not hold publication for unsupported restriction: %+v", got)
			}
		})
	}
}

func TestWordPressSEOTemplateAndDuplicateText(t *testing.T) {
	for _, tc := range []struct{ provider, prefix, title string }{
		{"yoast", yoastSEOPrefix, "%%title%% %%sep%% %%sitename%%"},
		{"rank-math", rankMathSEOPrefix, "%title% %sep% %sitename%"},
	} {
		got := convertWordPressSEO(tc.provider, "en", sourceItem{Title: "Post", Meta: seoSourceMeta(tc.prefix, "title", tc.title)})
		if got.BlockPublication || got.Metadata.Title != "" || got.Issues["seo_unresolved_template"] != 1 {
			t.Errorf("unresolved template was exposed: %+v", got)
		}
	}
	jp512 := strings.Repeat("界", 512)
	okJP := convertWordPressSEO("yoast", "en", sourceItem{Meta: seoSourceMeta(yoastSEOPrefix, "metadesc", jp512)})
	if okJP.Metadata.Description != jp512 || okJP.Converted != 1 || len(okJP.Issues) != 0 {
		t.Fatalf("512 Japanese characters were not imported: %+v", okJP)
	}
	got := convertWordPressSEO("yoast", "en", sourceItem{Meta: seoSourceMeta(yoastSEOPrefix,
		"title", "first", "title", "last", "metadesc", strings.Repeat("界", 513), "opengraph-title", "bad\ntitle")})
	if got.BlockPublication || got.Metadata != (content.SEO{}) || got.Issues["seo_duplicate_metadata"] != 1 ||
		got.Issues["seo_invalid_text"] != 2 || got.Converted != 0 {
		t.Fatalf("invalid, oversized or repeated text entered the native document: %+v", got)
	}
	for _, value := range []string{"%%title%%", "%title", "%categories(separator= | )%", "%" + strings.Repeat("x", 300) + "%"} {
		got := convertWordPressSEO("rank-math", "en", sourceItem{Title: "Post", Meta: seoSourceMeta(rankMathSEOPrefix, "description", value)})
		if got.Metadata.Description != "" || got.Issues["seo_unresolved_template"] != 1 {
			t.Errorf("did not report a malformed or unresolved Rank Math variable: %+v", got)
		}
	}
	const discount = "50% off now, 75% later, or 80%off today."
	got = convertWordPressSEO("rank-math", "en", sourceItem{Meta: seoSourceMeta(rankMathSEOPrefix, "description", discount)})
	if got.Metadata.Description != discount || got.Converted != 1 || len(got.Issues) != 0 {
		t.Errorf("native description lost literal percentages: %+v", got)
	}
	got = convertWordPressSEO("yoast", "en", sourceItem{Meta: []metaEntry{{Key: "unrelated", Value: "any"}}})
	if got.Metadata != (content.SEO{}) || got.Issues != nil || got.Converted != 0 || got.BlockPublication {
		t.Fatalf("an article without SEO metadata produced a report: %+v", got)
	}
}
