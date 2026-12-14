package svgsanitize

import "bytes"

// Sniff reports whether a file's first bytes start an SVG document: an
// optional byte order mark, XML declaration, comments, whitespace and a
// DOCTYPE, then an <svg> root element. It decides only the detected type;
// Sanitize decides whether the file can become a rendition.
func Sniff(sample []byte) bool {
	rest := bytes.TrimPrefix(sample, []byte("\xef\xbb\xbf"))
	for {
		rest = bytes.TrimLeft(rest, " \t\r\n")
		switch {
		case bytes.HasPrefix(rest, []byte("<?")):
			end := bytes.Index(rest, []byte("?>"))
			if end < 0 {
				return false
			}
			rest = rest[end+2:]
		case bytes.HasPrefix(rest, []byte("<!--")):
			end := bytes.Index(rest[4:], []byte("-->"))
			if end < 0 {
				return false
			}
			rest = rest[4+end+3:]
		case len(rest) >= 9 && bytes.EqualFold(rest[:9], []byte("<!DOCTYPE")):
			end := bytes.IndexByte(rest, '>')
			if open := bytes.IndexByte(rest, '['); open >= 0 && (end < 0 || open < end) {
				end = bytes.Index(rest, []byte("]>"))
				if end >= 0 {
					end++
				}
			}
			if end < 0 {
				return false
			}
			rest = rest[end+1:]
		default:
			if !bytes.HasPrefix(rest, []byte("<svg")) || len(rest) < 5 {
				return false
			}
			switch rest[4] {
			case ' ', '\t', '\r', '\n', '>', '/':
				return true
			}
			return false
		}
	}
}
