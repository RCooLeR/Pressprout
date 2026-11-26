package importer

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

type seoPHPScalar struct {
	text    string
	integer bool
}

type seoPHPPair struct {
	key, value seoPHPScalar
}

// WXR includes raw postmeta strings. Rank Math uses PHP arrays for robots
// selections and preview limits. Only a small flat array of scalars is read.
func parseSEOPHPArray(raw string) ([]seoPHPPair, bool) {
	if len(raw) > maxRobotMetaBytes || !strings.HasPrefix(raw, "a:") {
		return nil, false
	}
	countText, body, ok := strings.Cut(raw[2:], ":{")
	count, valid := seoPHPNumber(countText, 0, 32)
	if !ok || !valid {
		return nil, false
	}
	pairs := make([]seoPHPPair, 0, count)
	seen := make(map[seoPHPScalar]bool, count)
	for range count {
		key, rest, ok := readSEOPHPScalar(body)
		if !ok || seen[key] {
			return nil, false
		}
		value, rest, ok := readSEOPHPScalar(rest)
		if !ok {
			return nil, false
		}
		seen[key] = true
		pairs = append(pairs, seoPHPPair{key, value})
		body = rest
	}
	return pairs, body == "}"
}

func readSEOPHPScalar(raw string) (seoPHPScalar, string, bool) {
	switch {
	case strings.HasPrefix(raw, "i:"):
		value, rest, ok := strings.Cut(raw[2:], ";")
		_, valid := seoPHPNumber(value, -2147483648, 2147483647)
		return seoPHPScalar{value, true}, rest, ok && valid
	case strings.HasPrefix(raw, "s:"):
		countText, body, ok := strings.Cut(raw[2:], ":\"")
		count, valid := seoPHPNumber(countText, 0, maxRobotMetaBytes)
		if !ok || !valid || count+2 > len(body) || body[count:count+2] != "\";" || !utf8.ValidString(body[:count]) {
			return seoPHPScalar{}, "", false
		}
		return seoPHPScalar{text: body[:count]}, body[count+2:], true
	default:
		return seoPHPScalar{}, "", false
	}
}

func seoPHPNumber(raw string, min, max int64) (int, bool) {
	number, err := strconv.ParseInt(raw, 10, 32)
	return int(number), err == nil && number >= min && number <= max && strconv.FormatInt(number, 10) == raw
}
