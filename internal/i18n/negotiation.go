package i18n

import (
	"strconv"
	"strings"

	"golang.org/x/text/language"
)

type languagePreference struct {
	quality, specificity, order int
}

// NegotiateLocale selects a configured content or interface language. A more
// specific range controls the quality for that locale, including a zero that
// excludes it. Across locales the reader's quality and header order win, except
// that "*" only makes unnamed locales acceptable: a locale the reader named
// with a positive quality beats any locale that matches only the wildcard, so
// "uk;q=0.6, *" picks Ukrainian rather than whichever unnamed locale is first.
// Callers supply a deterministic ordering for otherwise equivalent choices.
func NegotiateLocale(values, supported []string, fallback string) string {
	preferences := make([]languagePreference, len(supported))
	size, order := 0, 0
	for _, value := range values {
		size += len(value) + 1
		if size > 1024 {
			return fallback
		}
		for item := range strings.SplitSeq(value, ",") {
			order++
			tag, parameter, hasParameter := strings.Cut(item, ";")
			tag = strings.TrimSpace(tag)
			quality := languageQuality(parameter)
			if quality < 0 || (hasParameter && parameter == "") {
				continue
			}
			if tag != "*" {
				parsed, err := language.Parse(tag)
				if err != nil {
					continue
				}
				tag = parsed.String()
			}
			for i, locale := range supported {
				weight := matchSpecificity(tag, locale, quality)
				p := &preferences[i]
				if weight > 0 && (weight > p.specificity || weight == p.specificity && quality > p.quality) {
					*p = languagePreference{quality: quality, specificity: weight, order: order}
				}
			}
		}
	}
	result, best := fallback, languagePreference{}
	named := func(p languagePreference) bool { return p.specificity > 1 }
	for i, p := range preferences {
		if p.quality <= 0 {
			continue
		}
		if best.quality == 0 || named(p) && !named(best) || named(p) == named(best) && (p.quality > best.quality ||
			p.quality == best.quality && (p.order < best.order || p.order == best.order && p.specificity > best.specificity)) {
			result, best = supported[i], p
		}
	}
	return result
}

func matchSpecificity(requested, supported string, quality int) int {
	switch {
	case requested == "*":
		return 1
	case requested == supported:
		return 100
	case strings.HasPrefix(supported, requested+"-"):
		return 4 + strings.Count(requested, "-")
	case strings.HasPrefix(requested, supported+"-"):
		return 3
	}
	// A Canadian English preference may use a British English edition.
	// Excluding one regional edition does not exclude its siblings, and a
	// language written in a different script is not an equivalent edition.
	requestLanguage, _, _ := strings.Cut(requested, "-")
	siteLanguage, _, _ := strings.Cut(supported, "-")
	if quality > 0 && requestLanguage == siteLanguage {
		requestTag, _ := language.Parse(requested)
		siteTag, _ := language.Parse(supported)
		requestScript, _ := requestTag.Script()
		siteScript, _ := siteTag.Script()
		if requestScript == siteScript {
			return 2
		}
	}
	return 0
}

// HTTP quality values have up to three decimal digits. Compare thousandths
// directly so duplicate ranges and equal weights have predictable results.
func languageQuality(parameter string) int {
	if parameter == "" {
		return 1000
	}
	name, value, ok := strings.Cut(strings.TrimSpace(parameter), "=")
	if !ok || !strings.EqualFold(name, "q") {
		return -1
	}
	whole, fraction, _ := strings.Cut(value, ".")
	if whole != "0" && whole != "1" || len(fraction) > 3 {
		return -1
	}
	for _, digit := range fraction {
		if digit < '0' || digit > '9' {
			return -1
		}
	}
	quality, _ := strconv.Atoi(whole + fraction + strings.Repeat("0", 3-len(fraction)))
	if quality > 1000 {
		return -1
	}
	return quality
}
