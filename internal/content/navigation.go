package content

import (
	"regexp"
	"strings"
)

// NavigationLink is one node in a prepared public menu. URLs and visibility
// are resolved by the caller before the menu reaches a presentation template.
type NavigationLink struct {
	Label    string           `json:"label"`
	URL      string           `json:"url,omitempty"`
	Group    bool             `json:"group,omitempty"`
	NewTab   bool             `json:"new_tab,omitempty"`
	Rel      string           `json:"rel,omitempty"`
	Title    string           `json:"title,omitempty"`
	Children []NavigationLink `json:"children,omitempty"`
}

// ValidNavigationKey checks a lowercase, portable menu identifier.
func ValidNavigationKey(key string) bool { return len(key) <= 48 && ValidLayoutKey(key) }

var portableLinkRelToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidNavigationRel accepts portable extension tokens and preserves opener
// isolation for links that open a new browsing context.
func ValidNavigationRel(rel string, newTab bool) bool {
	_, valid := navigationRelTokens(rel, newTab)
	return valid
}

func navigationRelTokens(rel string, newTab bool) ([]string, bool) {
	if rel == "" {
		return nil, true
	}
	if len(rel) > 160 {
		return nil, false
	}
	var tokens []string
	seen := map[string]bool{}
	for token := range strings.SplitSeq(rel, " ") {
		if token == "" {
			continue
		}
		key := strings.ToLower(token)
		if !portableLinkRelToken.MatchString(token) || seen[key] || (newTab && key == "opener") {
			return nil, false
		}
		seen[key] = true
		tokens = append(tokens, token)
	}
	return tokens, len(tokens) != 0
}

// LinkRel is the safe relation attribute for a rendered hyperlink. Rel holds
// the saved metadata. LinkRel adds noopener when the theme opens a new tab.
func (n NavigationLink) LinkRel() string {
	if n.Group {
		return ""
	}
	tokens, _ := navigationRelTokens(n.Rel, n.NewTab)
	if n.NewTab {
		for _, token := range tokens {
			if strings.EqualFold(token, "noopener") {
				return strings.Join(tokens, " ")
			}
		}
		tokens = append(tokens, "noopener")
	}
	return strings.Join(tokens, " ")
}
