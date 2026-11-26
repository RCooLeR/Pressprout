// Package apiversion implements the stable manifest version syntax shared by
// the theme installer and compiled extension registry.
package apiversion

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

var stablePattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

type version struct{ major, minor, patch int }

func parse(raw string) (version, bool) {
	parts := stablePattern.FindStringSubmatch(raw)
	if parts == nil {
		return version{}, false
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	patch, _ := strconv.Atoi(parts[3])
	return version{major, minor, patch}, true
}

// Valid reports whether raw is a canonical stable manifest version.
func Valid(raw string) bool {
	_, ok := parse(raw)
	return ok
}

// Compare orders two stable manifest versions.
func Compare(a, b string) (int, bool) {
	x, xOK := parse(a)
	y, yOK := parse(b)
	if !xOK || !yOK {
		return 0, false
	}
	return compare(x, y), true
}

func compare(x, y version) int {
	if x.major != y.major {
		return cmp.Compare(x.major, y.major)
	}
	if x.minor != y.minor {
		return cmp.Compare(x.minor, y.minor)
	}
	return cmp.Compare(x.patch, y.patch)
}

// Accepts matches an exact stable version or a caret range. A caret keeps
// the first nonzero component fixed and cannot match below its lower bound.
func Accepts(expression, actual string) bool {
	raw, caret := strings.CutPrefix(expression, "^")
	want, ok := parse(raw)
	have, valid := parse(actual)
	if !ok || !valid {
		return false
	}
	if !caret || want.major == 0 && want.minor == 0 {
		return have == want
	}
	if have.major != want.major || want.major == 0 && have.minor != want.minor {
		return false
	}
	return compare(have, want) >= 0
}
