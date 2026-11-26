package content

import (
	"unicode"
	"unicode/utf8"
)

// ValidWritingGuide checks bounded UTF-8 instructions shared by storage and text tools.
// An empty guide clears the instructions. Ordinary line breaks and tabs are allowed.
func ValidWritingGuide(instructions string) bool {
	if len(instructions) > 4096 || !utf8.ValidString(instructions) {
		return false
	}
	for _, r := range instructions {
		if (unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r') || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	return true
}
