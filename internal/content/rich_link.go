package content

import "strings"

// RichTextLink is the authored link shared by article runs, list items and
// formatted fields. Its public form can add a browser isolation relationship
// without changing the editor's saved attributes.
type RichTextLink struct {
	Href, Target, Rel string
}

// SetAttribute accepts the same three authored attributes from block JSON and
// HTML. Each reader handles duplicate names according to its source format.
func (link *RichTextLink) SetAttribute(name, value string) bool {
	switch name {
	case "href":
		link.Href = value
	case "target":
		link.Target = value
	case "rel":
		link.Rel = value
	default:
		return false
	}
	return true
}

// Normalize returns the first unrepresentable attribute. HTML relationship
// tokens are case-insensitive and use ASCII whitespace, including form feed.
func (link *RichTextLink) Normalize() string {
	if !AllowedRichTextLink(link.Href) {
		return "href"
	}
	if len(link.Target) > len("_blank") {
		return "target"
	}
	target := strings.ToLower(link.Target)
	switch target {
	case "", "_blank", "_self":
		if len(target) != len(link.Target) {
			return "target"
		}
		link.Target = target
	default:
		return "target"
	}
	if link.Rel == "" {
		return ""
	}
	if len(link.Rel) > 256 {
		return "rel"
	}
	var normalized strings.Builder
	seen := make(map[string]bool)
	for token := range strings.FieldsFuncSeq(link.Rel, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\f'
	}) {
		// WordPress themes and plugins also use extension tokens such as
		// attachment and me. Share the portable menu syntax for these values.
		if !portableLinkRelToken.MatchString(token) {
			return "rel"
		}
		key := strings.ToLower(token)
		if key == "opener" {
			return "rel"
		}
		if seen[key] {
			continue
		}
		if normalized.Len() != 0 {
			normalized.WriteByte(' ')
		}
		normalized.WriteString(key)
		seen[key] = true
	}
	link.Rel = normalized.String()
	return ""
}

// PublicRel makes new-tab behavior explicit in public HTML. Call after Normalize.
func (link RichTextLink) PublicRel() string {
	if link.Target != "_blank" || strings.Contains(" "+link.Rel+" ", " noopener ") {
		return link.Rel
	}
	if link.Rel == "" {
		return "noopener"
	}
	return link.Rel + " noopener"
}
