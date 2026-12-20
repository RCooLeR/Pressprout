package content

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxArchivePageSize excludes the extra candidate used for paging or source exclusion.
	MaxArchivePageSize = 100
	// MaxArchiveChoiceFilters bounds fixed theme filters and public API selections.
	MaxArchiveChoiceFilters = 8
	MaxChoiceValueBytes     = 4096
)

// ValidArchiveChoice reports whether a schema option can be selected in a public query.
// Empty values clear a form selection. Control characters are not URL selectors.
func ValidArchiveChoice(value string) bool {
	return value != "" && len(value) <= MaxChoiceValueBytes &&
		utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}
