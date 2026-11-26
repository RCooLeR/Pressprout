package content

import "strings"

// DuplicateRichLinkAttribute reports repeated authored link options in a raw
// opening tag. The HTML tokenizer drops duplicate attributes from its token.
func DuplicateRichLinkAttribute(raw string) string {
	if len(raw) < 3 || raw[0] != '<' || (raw[1] != 'a' && raw[1] != 'A') ||
		(!htmlAttributeSpace(raw[2]) && raw[2] != '/' && raw[2] != '>') {
		return ""
	}
	var seen uint8
	for at := 2; at < len(raw) && raw[at] != '>'; {
		if htmlAttributeSpace(raw[at]) || raw[at] == '/' {
			at++
			continue
		}
		start := at
		at++ // An equals sign at the start is part of the attribute name.
		for at < len(raw) && !htmlAttributeSpace(raw[at]) && !strings.ContainsRune("/=>", rune(raw[at])) {
			at++
		}
		name := raw[start:at]
		var key uint8
		var attribute string
		switch {
		case strings.EqualFold(name, "href"):
			key, attribute = 1, "href"
		case strings.EqualFold(name, "target"):
			key, attribute = 2, "target"
		case strings.EqualFold(name, "rel"):
			key, attribute = 4, "rel"
		}
		if key != 0 && seen&key != 0 {
			return attribute
		}
		seen |= key
		for at < len(raw) && htmlAttributeSpace(raw[at]) {
			at++
		}
		if at == len(raw) || raw[at] != '=' {
			continue
		}
		at++
		for at < len(raw) && htmlAttributeSpace(raw[at]) {
			at++
		}
		if at == len(raw) {
			break
		}
		if quote := raw[at]; quote == '\'' || quote == '"' {
			end := strings.IndexByte(raw[at+1:], quote)
			if end < 0 {
				break
			}
			at += end + 2
		} else {
			for at < len(raw) && !htmlAttributeSpace(raw[at]) && raw[at] != '>' {
				at++
			}
		}
	}
	return ""
}

func htmlAttributeSpace(ch byte) bool {
	switch ch {
	case ' ', '\t', '\n', '\r', '\f':
		return true
	default:
		return false
	}
}
