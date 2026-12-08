package importer

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const maxWordPressFocusMetadataBytes = 64 << 10

func (out *seoConversion) focus(provider, locale string, raw map[string]seoSourceValue) {
	var groups storage.SEOFocusGroups
	var issue string
	var converted, duplicates, emptyRelated int
	keys := []string{"focus_keyword"}
	if provider == "yoast" {
		keys = []string{"focuskw", "focuskeywords", "keywordsynonyms"}
	}
	for _, key := range keys {
		entry := raw[key]
		if entry.count > 1 {
			duplicates += entry.count - 1
		}
		if entry.count == 1 && strings.TrimSpace(entry.value) != "" {
			converted++
		}
	}
	if duplicates == 0 {
		switch provider {
		case "yoast":
			groups, issue = yoastFocus(raw["focuskw"].value, raw["focuskeywords"].value, raw["keywordsynonyms"].value)
		case "rank-math":
			groups, emptyRelated, issue = rankMathFocus(raw["focus_keyword"].value)
		}
	}
	for _, key := range keys {
		delete(raw, key)
	}
	if duplicates != 0 {
		out.Issues["seo_focus_duplicate_metadata"] += duplicates
		return
	}
	if issue == "" {
		for _, group := range append([][]string{groups.Phrases}, groups.Related...) {
			for _, phrase := range group {
				if len(phrase) > storage.MaxSEOFocusPhraseBytes {
					issue = "seo_focus_limits"
					break
				}
			}
		}
	}
	if issue == "" {
		normalized, err := storage.NormalizeSEOFocusGroups(locale, groups)
		if err == nil {
			out.Focus = &normalized
			out.Converted += converted
			if emptyRelated > 0 {
				out.Issues["seo_focus_empty_related"] += emptyRelated
			}
			return
		}
		issue = "seo_focus_invalid"
	}
	out.Issues[issue]++
}

func rankMathFocus(raw string) (storage.SEOFocusGroups, int, string) {
	var groups storage.SEOFocusGroups
	if len(raw) > maxWordPressFocusMetadataBytes {
		return groups, 0, "seo_focus_limits"
	}
	if strings.TrimSpace(raw) == "" {
		return groups, 0, ""
	}
	primary, related, hasRelated := strings.Cut(raw, ",")
	if strings.TrimSpace(primary) == "" {
		// Rank Math makes the first position primary. Later entries cannot fill it.
		return groups, 0, "seo_focus_invalid"
	}
	groups.Phrases = []string{primary}
	empty := 0
	if hasRelated {
		for phrase := range strings.SplitSeq(related, ",") {
			if strings.TrimSpace(phrase) == "" {
				empty++
				continue
			}
			if len(groups.Related) == storage.MaxSEORelatedTargets {
				return storage.SEOFocusGroups{}, 0, "seo_focus_limits"
			}
			groups.Related = append(groups.Related, []string{phrase})
		}
	}
	return groups, empty, ""
}

func yoastFocus(primary, related, synonyms string) (storage.SEOFocusGroups, string) {
	var groups storage.SEOFocusGroups
	if len(related) > maxWordPressFocusMetadataBytes || len(synonyms) > maxWordPressFocusMetadataBytes {
		return groups, "seo_focus_limits"
	}
	related = strings.TrimSpace(related)
	synonyms = strings.TrimSpace(synonyms)
	var targets []json.RawMessage
	var variants []*string
	// The object reader below reports duplicate members as ambiguous. The
	// outer decoder still rejects invalid Unicode before reading any phrases.
	if (related != "" && (related[0] != '[' || jsonv2.Unmarshal([]byte(related), &targets, jsontext.AllowDuplicateNames(true)) != nil)) ||
		(synonyms != "" && (synonyms[0] != '[' || jsonv2.Unmarshal([]byte(synonyms), &variants) != nil)) {
		return groups, "seo_focus_invalid"
	}
	if len(targets) > storage.MaxSEORelatedTargets || len(variants) > storage.MaxSEORelatedTargets+1 {
		return groups, "seo_focus_limits"
	}
	hasSynonyms := false
	for _, variant := range variants {
		if variant == nil {
			return groups, "seo_focus_invalid"
		}
		hasSynonyms = hasSynonyms || strings.TrimSpace(*variant) != ""
	}
	if !hasSynonyms {
		variants = nil
	}
	if strings.TrimSpace(primary) == "" {
		if len(targets) != 0 || len(variants) != 0 {
			return groups, "seo_focus_ambiguous"
		}
		return groups, ""
	}
	// Yoast stores the primary separately, followed by related targets, and
	// uses the same order for the strings in its parallel synonym array.
	if len(variants) != 0 && len(variants) != len(targets)+1 {
		return groups, "seo_focus_ambiguous"
	}
	groups.Phrases = []string{primary}
	for _, target := range targets {
		phrase, issue := yoastRelatedFocus(target)
		if issue != "" {
			return storage.SEOFocusGroups{}, issue
		}
		groups.Related = append(groups.Related, []string{phrase})
	}
	for i, variant := range variants {
		if strings.TrimSpace(*variant) == "" {
			continue
		}
		if strings.Count(*variant, ",") >= 5 {
			return storage.SEOFocusGroups{}, "seo_focus_limits"
		}
		phrases := strings.Split(*variant, ",")
		if i == 0 {
			groups.Phrases = append(groups.Phrases, phrases...)
		} else {
			groups.Related[i-1] = append(groups.Related[i-1], phrases...)
		}
	}
	return groups, ""
}

func yoastRelatedFocus(raw json.RawMessage) (string, string) {
	object := json.NewDecoder(bytes.NewReader(raw))
	if first, _ := object.Token(); first != json.Delim('{') {
		return "", "seo_focus_invalid"
	}
	var phrase string
	seen := make(map[string]bool, 2)
	for object.More() {
		token, err := object.Token()
		if err != nil {
			return "", "seo_focus_invalid"
		}
		key, ok := token.(string)
		if !ok || seen[key] || (key != "keyword" && key != "score") {
			return "", "seo_focus_ambiguous"
		}
		seen[key] = true
		if key == "keyword" {
			var value json.RawMessage
			err = object.Decode(&value)
			if err == nil {
				err = jsonv2.Unmarshal(value, &phrase)
			}
		} else {
			// Score is an analysis result, independent of the target phrase.
			var score json.RawMessage
			err = object.Decode(&score)
		}
		if err != nil {
			return "", "seo_focus_invalid"
		}
	}
	if strings.TrimSpace(phrase) == "" {
		return "", "seo_focus_invalid"
	}
	return phrase, ""
}
