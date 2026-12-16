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
const cueTime = `((?:\d{2,}:)?[0-5]\d:[0-5]\d\.\d{3})`

var subtitleCue = regexp.MustCompile(`^` + cueTime + `[ \t]+-->[ \t]+` + cueTime + `(?:[ \t].*)?$`)

// Timestamps have fixed-width minutes, seconds and milliseconds, but their
// optional hour can be arbitrarily long. Compare without integer overflow.
func increasingCue(line []byte) bool {
	matches := subtitleCue.FindSubmatch(line)
	if matches == nil {
		return false
	}
	start, end := bytes.TrimLeft(matches[1], "0:"), bytes.TrimLeft(matches[2], "0:")
	return len(start) < len(end) || len(start) == len(end) && bytes.Compare(start, end) < 0
}

// sniffSubtitles reports the WebVTT signature: "WEBVTT" alone or followed by
// a space, a tab or a line end.
func sniffSubtitles(sample []byte) bool {
	rest, found := bytes.CutPrefix(bytes.TrimPrefix(sample, utf8BOM), []byte("WEBVTT"))
	return found && (len(rest) == 0 || bytes.IndexByte([]byte(" \t\r\n"), rest[0]) >= 0)
}

// validSubtitles accepts a UTF-8 WebVTT document with at least one timed cue.
func validSubtitles(raw []byte) bool {
	if !sniffSubtitles(raw) || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return false
	}
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	raw = bytes.ReplaceAll(raw, []byte("\r"), []byte("\n"))
	// Ignore the header and NOTE blocks, even if they quote a complete cue.
	const (
		skip = iota
		first
		timing
		payload
	)
	state := skip
	for line := range bytes.SplitSeq(raw, []byte("\n")) {
		if len(line) == 0 {
			state = first
			continue
		}
		switch state {
		case first:
			if bytes.Equal(line, []byte("NOTE")) || bytes.HasPrefix(line, []byte("NOTE ")) || bytes.HasPrefix(line, []byte("NOTE\t")) {
				state = skip
				continue
			}
			if !bytes.Contains(line, []byte("-->")) {
				state = timing
				continue
			}
			fallthrough
		case timing:
			state = skip
			if increasingCue(line) {
				state = payload
			}
		case payload:
			if len(bytes.TrimSpace(line)) > 0 && !bytes.Contains(line, []byte("-->")) {
				return true
			}
		}
	}
	return false
}
