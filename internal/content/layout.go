package content

import "regexp"

var layoutKey = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// ValidLayoutKey checks a logical article layout name. An empty selection
// is handled by the caller and requests the normal theme hierarchy.
func ValidLayoutKey(key string) bool {
	return len(key) <= 64 && layoutKey.MatchString(key)
}
