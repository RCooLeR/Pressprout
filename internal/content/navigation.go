package content

import (
	"regexp"
	"strings"
)

// NavigationLink is one node in a prepared public menu. URLs and visibility
// are resolved by the caller before the menu reaches a presentation template.
type NavigationLink struct {
	TermID string `json:"term_id,omitempty"`
	Label  string `json:"label"`
	URL    string `json:"url,omitempty"`
	// Locale is populated only when an article menu entry fell back to a different language.
	Locale   string           `json:"locale,omitempty"`
	Group    bool             `json:"group,omitempty"`
	NewTab   bool             `json:"new_tab,omitempty"`
	Rel      string           `json:"rel,omitempty"`
	Title    string           `json:"title,omitempty"`
	// Class holds the editor's CSS class tokens for the item, separated by single spaces.
	Class    string           `json:"class,omitempty"`
	Children []NavigationLink `json:"children,omitempty"`
}

// ValidNavigationKey checks a lowercase, portable menu identifier.
func ValidNavigationKey(key string) bool { return len(key) <= 48 && ValidLayoutKey(key) }

var portableLinkRelToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// navigationClassToken is a CSS class a stylesheet can select without escaping.
var navigationClassToken = regexp.MustCompile(`^-?[A-Za-z_][A-Za-z0-9_-]{0,63}$`)

// MaxNavigationClassBytes bounds the class attribute of one menu item.
const MaxNavigationClassBytes = 160

// ValidNavigationClass accepts distinct CSS class tokens such as "menu-cta
// is-highlighted", separated by single spaces, or the empty string.
func ValidNavigationClass(class string) bool {
	if class == "" {
		return true
	}
	if len(class) > MaxNavigationClassBytes {
		return false
	}
	seen := map[string]bool{}
	for token := range strings.SplitSeq(class, " ") {
		if !navigationClassToken.MatchString(token) || seen[token] {
			return false
		}
		seen[token] = true
	}
	return true
}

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
