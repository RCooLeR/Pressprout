package importer

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	yoastSEOPrefix    = "_yoast_wpseo_"
	rankMathSEOPrefix = "rank_math_"
)

type seoConversion struct {
	Metadata         content.SEO
	Focus            *storage.SEOFocusGroups
	Converted        int
	Issues           map[string]int
	BlockPublication bool
}

type seoSourceValue struct {
	value string
	count int
}

func convertWordPressSEO(provider, locale string, item sourceItem) seoConversion {
	return convertWordPressSEOWithAttachments(provider, locale, item, nil)
}

func convertWordPressSEOWithAttachments(provider, locale string, item sourceItem, attachments map[string]verifiedAttachment) seoConversion {
	prefix := ""
	switch provider {
	case "yoast":
		prefix = yoastSEOPrefix
	case "rank-math":
		prefix = rankMathSEOPrefix
	default:
		return seoConversion{}
	}

	var raw map[string]seoSourceValue
	unselected := 0
	for _, meta := range item.Meta {
		if key, ok := strings.CutPrefix(meta.Key, prefix); ok {
			if raw == nil {
				raw = make(map[string]seoSourceValue)
			}
			original := raw[key]
			if original.count == 0 {
				original.value = meta.Value
			}
			original.count++
			raw[key] = original
		} else if strings.HasPrefix(meta.Key, yoastSEOPrefix) || strings.HasPrefix(meta.Key, rankMathSEOPrefix) {
			unselected++
		}
	}
	if raw == nil && unselected == 0 {
		return seoConversion{Focus: &storage.SEOFocusGroups{}}
	}
	out := seoConversion{Issues: make(map[string]int)}
	if unselected != 0 {
		out.Issues["seo_unselected_provider"] = unselected
	}
	out.focus(provider, locale, raw)

	// Consume a field once and reject ambiguous source rows without choosing
	// between them. Duplicate robots and canonical rows need operator review.
	take := func(key string, restricted bool) seoSourceValue {
		entry := raw[key]
		delete(raw, key)
		if entry.count > 1 {
			out.Issues["seo_duplicate_metadata"] += entry.count - 1
			out.BlockPublication = out.BlockPublication || restricted
		}
		return entry
	}
	metadata := &out.Metadata
	names := [6]string{"title", "metadesc", "opengraph-title", "opengraph-description", "twitter-title", "twitter-description"}
	if provider == "rank-math" {
		names = [6]string{"title", "description", "facebook_title", "facebook_description", "twitter_title", "twitter_description"}
	}
	for i, field := range []struct {
		dest  *string
		limit int
	}{
		{&metadata.Title, 256}, {&metadata.Description, 512},
		{&metadata.SocialTitle, 256}, {&metadata.SocialDescription, 512},
		{&metadata.TwitterTitle, 256}, {&metadata.TwitterDescription, 512},
	} {
		if i == 4 && provider == "rank-math" {
			setting := take("twitter_use_facebook", false)
			copySocial, known := rankMathTwitterUsesFacebook(setting)
			if !known || copySocial {
				if !known && setting.count == 1 {
					out.Issues["seo_invalid_twitter_setting"]++
				}
				for _, key := range names[i:] {
					if entry := take(key, false); entry.count == 1 && strings.TrimSpace(entry.value) != "" {
						out.Issues["seo_inactive_twitter_metadata"]++
					}
				}
				// An absent Twitter override follows the Open Graph value in
				// Pressprout, including after an editor changes it in a later draft.
				if known && setting.count == 1 && strings.TrimSpace(setting.value) != "" {
					out.Converted++
				}
				break
			}
			out.Converted++
		}
		rawText := take(names[i], false)
		if rawText.count > 1 {
			continue
		}
		if strings.TrimSpace(rawText.value) == "" {
			// With Facebook reuse disabled, Rank Math falls back to the
			// search snippet. Preserve a known value when a social override
			// would otherwise take precedence on the destination.
			if provider == "rank-math" && i >= 4 {
				out.rankMathTwitterFallback(i, field.dest)
			}
			continue
		}
		value, issue := wordpressSEOText(provider, item.Title, rawText.value, field.limit)
		if issue != "" {
			out.Issues[issue]++
			continue
		}
		*field.dest = value
		out.Converted++
	}

	canonicalKey := "canonical"
	if provider == "rank-math" {
		canonicalKey = "canonical_url"
	}
	canonical := take(canonicalKey, true)
	if canonical.count == 1 && strings.TrimSpace(canonical.value) != "" {
		if sameSourceCanonical(item.Link, canonical.value) {
			// The destination derives a self canonical from its approved route.
			out.Converted++
		} else {
			out.issue("seo_unsupported_canonical", true)
		}
	}
	if provider == "yoast" {
		out.yoastRobots(take("meta-robots-noindex", true), take("meta-robots-nofollow", true),
			take("meta-robots-adv", true), take("meta-robots", true))
	} else {
		out.rankMathRobots(take("robots", true), take("advanced_robots", true))
	}
	if len(attachments) > 0 {
		idKeys := [2]string{"opengraph-image-id", "twitter-image-id"}
		urlKeys := [2]string{"opengraph-image", "twitter-image"}
		if provider == "rank-math" {
			idKeys = [2]string{"facebook_image_id", "twitter_image_id"}
			urlKeys = [2]string{"facebook_image", "twitter_image"}
		}
		for idx, idKey := range idKeys {
			entry, exists := raw[idKey]
			if !exists || entry.count != 1 {
				continue
			}
			val := strings.TrimSpace(entry.value)
			if val == "" || val == "0" || !attachmentID(val) {
				continue
			}
			if att, ok := attachments[val]; ok && att.image {
				out.Metadata.ImageVersionID = att.version
				out.Converted++
				delete(raw, idKey)
				delete(raw, urlKeys[idx])
				break
			}
		}
	}

	for key, entry := range raw {
		switch {
		case strings.Contains(key, "robots"), strings.Contains(key, "canonical"), strings.Contains(key, "redirect"),
			strings.HasPrefix(key, "noindex"), strings.HasPrefix(key, "nofollow"):
			out.Issues["seo_unrecognized_restriction"] += entry.count
			out.BlockPublication = true
		case strings.HasPrefix(key, "opengraph-image"), strings.HasPrefix(key, "twitter-image"),
			strings.HasPrefix(key, "facebook_image"), strings.HasPrefix(key, "twitter_image"):
			out.Issues["seo_unsupported_social_image"] += entry.count
		default:
			out.Issues["seo_unsupported_metadata"] += entry.count
		}
	}
	return out
}

func (out *seoConversion) issue(key string, block bool) {
	out.Issues[key]++
	out.BlockPublication = out.BlockPublication || block
}

func rankMathTwitterUsesFacebook(entry seoSourceValue) (bool, bool) {
	if entry.count > 1 {
		return false, false
	}
	// Rank Math's metadata lookup applies its true default to absent and
	// falsey raw values before normalizing the stored on/off switch.
	switch entry.value {
	case "", "0", "1", "on", "true":
		return true, true
	case "off", "false":
		return false, true
	default:
		return false, false
	}
}

func (out *seoConversion) rankMathTwitterFallback(index int, dest *string) {
	search, social := out.Metadata.Title, out.Metadata.SocialTitle
	if index == 5 {
		search, social = out.Metadata.Description, out.Metadata.SocialDescription
	}
	if social == "" {
		return
	}
	if search == "" {
		out.Issues["seo_unresolved_twitter_fallback"]++
		return
	}
	*dest = search
}

var (
	rankMathSEOVariable      = regexp.MustCompile(`%(?:[a-zA-Z0-9_-]+\([^)]*\)|[^\s]+)%`)
	rankMathUnclosedVariable = regexp.MustCompile(`(?:^|[^\pL\pN%])%[a-zA-Z_][a-zA-Z0-9_-]*`)
)

func wordpressSEOText(provider, title, value string, limit int) (string, string) {
	if len(value) > 8192 {
		return "", "seo_invalid_text"
	}
	// Decode the stored text once. Percent-delimited markers are handled on
	// the decoded template, before any title characters are substituted.
	value = html.UnescapeString(value)
	var replace string
	if provider == "yoast" {
		if strings.Contains(value, "%%") {
			const marker = "%%title%%"
			rest := strings.ReplaceAll(value, marker, "")
			if strings.Contains(rest, "%%") || strings.TrimSpace(title) == "" {
				return "", "seo_unresolved_template"
			}
			replace = marker
		}
	} else {
		const marker = "%title%"
		value = strings.ReplaceAll(value, "%seo_title%", marker)
		patterns := rankMathSEOVariable.FindAllString(value, -1)
		for _, pattern := range patterns {
			if pattern != marker || strings.TrimSpace(title) == "" {
				return "", "seo_unresolved_template"
			}
		}
		if strings.Contains(value, "%%") || rankMathUnclosedVariable.MatchString(strings.ReplaceAll(value, marker, "")) {
			return "", "seo_unresolved_template"
		}
		if len(patterns) != 0 {
			replace = marker
		}
	}
	if replace != "" {
		title = html.UnescapeString(title)
		if !content.ValidSEOChars(title, limit) ||
			utf8.RuneCountInString(value)+(utf8.RuneCountInString(title)-utf8.RuneCountInString(replace))*strings.Count(value, replace) > limit {
			return "", "seo_invalid_text"
		}
		value = strings.ReplaceAll(value, replace, title)
	}
	if !content.ValidSEOChars(value, limit) {
		return "", "seo_invalid_text"
	}
	return strings.TrimSpace(value), ""
}

func sameSourceCanonical(link, canonical string) bool {
	clean := func(raw string) *url.URL {
		raw = strings.TrimSpace(raw)
		if len(raw) > 4096 || strings.ContainsAny(raw, "#\\") || strings.IndexFunc(raw, unicode.IsSpace) != -1 {
			return nil
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil
		}
		return parsed
	}
	source, candidate := clean(link), clean(canonical)
	return source != nil && candidate != nil && source.Scheme == candidate.Scheme &&
		strings.EqualFold(source.Host, candidate.Host) && source.EscapedPath() == candidate.EscapedPath() &&
		source.RawQuery == candidate.RawQuery && source.ForceQuery == candidate.ForceQuery
}
