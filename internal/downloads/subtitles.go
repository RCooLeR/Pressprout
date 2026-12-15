package downloads

import (
	"bytes"
	"regexp"
	"unicode/utf8"
)

// maxSubtitleBytes is far above the subtitles of a feature film.
const maxSubtitleBytes = 2 << 20

var utf8BOM = []byte("\xef\xbb\xbf")

// subtitleCue is the timing line every WebVTT cue starts with.
var subtitleCue = regexp.MustCompile(`(?m)^(?:\d{2,}:)?[0-5]\d:[0-5]\d\.\d{3}[ \t]+-->[ \t]+(?:\d{2,}:)?[0-5]\d:[0-5]\d\.\d{3}(?:[ \t].*)?\r?$`)

// sniffSubtitles reports the WebVTT signature: "WEBVTT" alone or followed by
// a space, a tab or a line end.
func sniffSubtitles(sample []byte) bool {
	rest, found := bytes.CutPrefix(bytes.TrimPrefix(sample, utf8BOM), []byte("WEBVTT"))
	return found && (len(rest) == 0 || bytes.IndexByte([]byte(" \t\r\n"), rest[0]) >= 0)
}

// validSubtitles accepts a UTF-8 WebVTT document with at least one timed cue.
func validSubtitles(raw []byte) bool {
	return sniffSubtitles(raw) && utf8.Valid(raw) && bytes.IndexByte(raw, 0) < 0 && subtitleCue.Match(raw)
}
