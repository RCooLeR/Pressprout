package importer

import (
	"strconv"
	"strings"
)

const maxRobotMetaBytes = 4096

func (out *seoConversion) yoastRobots(index, follow, advanced, old seoSourceValue) {
	if index.count == 1 {
		switch strings.TrimSpace(index.value) {
		case "", "0":
			out.issue("seo_inherited_robots", true)
		case "1":
			out.Metadata.NoIndex = true
			out.Converted++
		case "2":
			out.Converted++
		default:
			out.issue("seo_invalid_robots", true)
		}
	}
	if follow.count == 1 {
		switch strings.TrimSpace(follow.value) {
		case "", "0":
			out.Converted++
		case "1":
			out.Metadata.NoFollow = true
			out.Converted++
		default:
			out.issue("seo_invalid_robots", true)
		}
	}
	if advanced.count == 1 {
		raw := strings.TrimSpace(advanced.value)
		// Legacy Yoast used a lone none for no special directives.
		if raw == "none" {
			out.Converted++
		} else if raw != "" {
			out.applyRobotTokens(commaRobotValues(raw), true)
		}
	}
	if old.count == 1 && strings.TrimSpace(old.value) != "" {
		if index.count != 0 || follow.count != 0 {
			out.issue("seo_legacy_robots_conflict", true)
		}
		out.applyRobotTokens(commaRobotValues(old.value), false)
	}
}

func (out *seoConversion) rankMathRobots(robots, advanced seoSourceValue) {
	if robots.count == 1 {
		raw := strings.TrimSpace(robots.value)
		tokens := commaRobotValues(raw)
		if strings.HasPrefix(raw, "a:") {
			values, ok := parseSEOPHPArray(raw)
			tokens = nil
			if ok {
				tokens = make([]string, 0, len(values))
				for _, pair := range values {
					if !pair.key.integer || pair.value.integer {
						tokens = nil
						break
					}
					tokens = append(tokens, pair.value.text)
				}
			}
		}
		if raw == "" || tokens != nil && len(tokens) == 0 {
			out.issue("seo_inherited_robots", true)
		} else {
			out.applyRobotTokens(tokens, false)
		}
	}
	if advanced.count != 1 {
		return
	}
	raw := strings.TrimSpace(advanced.value)
	if raw == "" {
		out.issue("seo_inherited_robots", true)
		return
	}
	tokens := commaRobotValues(raw)
	if strings.HasPrefix(raw, "a:") {
		values, ok := parseSEOPHPArray(raw)
		tokens = nil
		if ok {
			tokens = make([]string, 0, len(values))
			for _, pair := range values {
				if pair.key.integer || strings.ContainsAny(pair.key.text, ":=") {
					tokens = nil
					break
				}
				tokens = append(tokens, pair.key.text+":"+pair.value.text)
			}
		}
	}
	if tokens != nil && len(tokens) == 0 {
		out.issue("seo_inherited_robots", true)
		return
	}
	out.applyRobotTokens(tokens, true)
}

func commaRobotValues(raw string) []string {
	if len(raw) > maxRobotMetaBytes || strings.Count(raw, ",") >= 32 {
		return nil
	}
	return strings.Split(raw, ",")
}

func (out *seoConversion) applyRobotTokens(values []string, advanced bool) {
	if values == nil {
		out.issue("seo_invalid_robots", true)
		return
	}
	conflicts := out.Issues["seo_conflicting_robots"]
	converted := true
	var index, noindex, follow, nofollow bool
	for _, raw := range values {
		token := strings.ToLower(strings.TrimSpace(raw))
		if !out.applyRobotToken(token, advanced) {
			converted = false
			out.issue("seo_invalid_robots", true)
			continue
		}
		switch token {
		case "all":
			index, follow = true, true
		case "none":
			noindex, nofollow = true, true
		case "index":
			index = true
		case "noindex":
			noindex = true
		case "follow":
			follow = true
		case "nofollow":
			nofollow = true
		}
	}
	if index && noindex || follow && nofollow {
		out.issue("seo_conflicting_robots", true)
	}
	if converted && out.Issues["seo_conflicting_robots"] == conflicts {
		out.Converted++
	}
}

func (out *seoConversion) applyRobotToken(token string, advanced bool) bool {
	metadata := &out.Metadata
	switch token {
	case "index", "follow", "all":
		return !advanced
	case "none":
		if advanced {
			return false
		}
		metadata.NoIndex, metadata.NoFollow = true, true
	case "noindex":
		if advanced {
			return false
		}
		metadata.NoIndex = true
	case "nofollow":
		if advanced {
			return false
		}
		metadata.NoFollow = true
	case "noarchive":
		metadata.NoArchive = true
	case "nosnippet":
		metadata.NoSnippet = true
	case "noimageindex":
		metadata.NoImageIndex = true
	case "notranslate":
		metadata.NoTranslate = true
	default:
		return out.applyRobotLimit(token)
	}
	return true
}

func (out *seoConversion) applyRobotLimit(token string) bool {
	at := strings.IndexAny(token, ":=")
	if at < 1 {
		return false
	}
	name, raw := strings.TrimSpace(token[:at]), strings.TrimSpace(token[at+1:])
	if name == "max-image-preview" {
		rank := func(value string) int {
			switch value {
			case "none":
				return 0
			case "standard":
				return 1
			case "large":
				return 2
			default:
				return 3
			}
		}
		if rank(raw) == 3 {
			return false
		}
		prior := out.Metadata.MaxImagePreview
		if prior != "" && prior != raw {
			out.issue("seo_conflicting_robots", true)
		}
		if rank(raw) < rank(prior) {
			out.Metadata.MaxImagePreview = raw
		}
		return true
	}
	var limit **int
	switch name {
	case "max-snippet":
		limit = &out.Metadata.MaxSnippet
	case "max-video-preview":
		limit = &out.Metadata.MaxVideoPreview
	default:
		return false
	}
	parsed, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || parsed < -1 || strconv.FormatInt(parsed, 10) != raw {
		return false
	}
	number := int(parsed)
	if *limit != nil && **limit != number {
		out.issue("seo_conflicting_robots", true)
	}
	if *limit == nil || **limit == -1 || (number != -1 && number < **limit) {
		*limit = &number
	}
	return true
}
