package importer

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

type feedWXRPost struct {
	id        int64
	kind      string
	status    string
	protected bool
}

func readWordPressFeedWXR(ctx context.Context, file io.Reader, links map[string]string) (map[string]feedWXRPost, error) {
	posts := make(map[string]feedWXRPost, len(links))
	seen := make(map[int64]struct{})
	var version bool
	err := readFeedXML(ctx, file, maxWXRBytes, xml.Name{Local: "rss"}, func(r *feedXML, root xml.StartElement) error {
		return readRSSChannel(r, root, func(element xml.StartElement) error {
			name := element.Name
			name.Space = canonicalWXRNamespace(name.Space)
			switch name {
			case xml.Name{Space: wordpressNamespace, Local: "wxr_version"}:
				value, err := r.value()
				if err != nil {
					return err
				}
				if version || strings.TrimSpace(value) != "1.2" {
					return errors.New("expected one WXR version 1.2 declaration")
				}
				version = true
				return nil
			case xml.Name{Local: "item"}:
				if !version || len(seen) >= maxItems {
					return errors.New("WXR item requires a preceding version and an export within item limits")
				}
				post, key, err := readWordPressFeedWXRPost(r)
				if err != nil {
					return fmt.Errorf("item %d: %w", len(seen)+1, err)
				}
				if _, duplicate := seen[post.id]; duplicate {
					return fmt.Errorf("repeated WXR post ID %d", post.id)
				}
				seen[post.id] = struct{}{}
				if _, captured := links[key]; captured {
					if previous, duplicate := posts[key]; duplicate {
						return fmt.Errorf("captured permalink matches WXR post IDs %d and %d", previous.id, post.id)
					}
					posts[key] = post
				}
				return nil
			case xml.Name{Local: "channel"}:
				return errFeedXML
			default:
				return r.skip()
			}
		})
	})
	if err == nil && !version {
		err = errors.New("missing WXR version 1.2 declaration")
	}
	return posts, err
}

func readWordPressFeedWXRPost(r *feedXML) (feedWXRPost, string, error) {
	fields := make(map[xml.Name]string, 5)
	linkName := xml.Name{Local: "link"}
	idName := xml.Name{Space: wordpressNamespace, Local: "post_id"}
	typeName := xml.Name{Space: wordpressNamespace, Local: "post_type"}
	statusName := xml.Name{Space: wordpressNamespace, Local: "status"}
	passwordName := xml.Name{Space: wordpressNamespace, Local: "post_password"}
	err := r.children(func(element xml.StartElement) error {
		name := element.Name
		name.Space = canonicalWXRNamespace(name.Space)
		switch name {
		case linkName, idName, typeName, statusName, passwordName:
			return readFeedField(r, fields, name)
		case xml.Name{Local: "item"}:
			return errFeedXML
		default:
			return r.skip()
		}
	})
	if err != nil {
		return feedWXRPost{}, "", err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(fields[idName]), 10, 64)
	kind, status := fields[typeName], fields[statusName]
	if err != nil || id <= 0 || kind == "" || status == "" {
		return feedWXRPost{}, "", errors.New("missing or invalid WXR post ID, type or status")
	}
	post := feedWXRPost{id: id, kind: kind, status: status, protected: fields[passwordName] != ""}
	link := fields[linkName]
	if strings.TrimSpace(link) == "" && (kind != "post" || status != "publish") {
		return post, "", nil
	}
	key, err := feedPermalinkKey(link)
	return post, key, err
}

// Match how WordPress serializes the same URL into XML text and attributes.
// Keep delimiters, slash structure, query order, and scheme meaningful. IDs
// themselves never pass through this comparison.
func feedPermalinkKey(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	invalid := errors.New("missing or invalid absolute HTTP(S) post permalink")
	if len(raw) > maxFeedFieldBytes || strings.ContainsAny(raw, "#\\") ||
		strings.ContainsFunc(raw, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) {
		return "", invalid
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" ||
		(parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", invalid
	}
	_, authority, found := strings.Cut(raw, "://")
	if !found {
		return "", invalid
	}
	suffix := "/"
	if index := strings.IndexAny(authority, "/?"); index >= 0 {
		suffix = authority[index:]
		if suffix[0] == '?' {
			suffix = "/" + suffix
		}
	}
	suffix, valid := normalizeFeedPermalinkSuffix(suffix)
	if !valid {
		return "", invalid
	}
	return parsed.Scheme + "://" + strings.ToLower(parsed.Host) + suffix, nil
}

func normalizeFeedPermalinkSuffix(suffix string) (string, bool) {
	const hex = "0123456789ABCDEF"
	var normalized strings.Builder
	for i := 0; i < len(suffix); i++ {
		c := suffix[i]
		if c == '%' {
			if i+2 >= len(suffix) {
				return "", false
			}
			high, low := feedHexValue(suffix[i+1]), feedHexValue(suffix[i+2])
			if high < 0 || low < 0 {
				return "", false
			}
			c = byte(high<<4 | low)
			i += 2
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", rune(c))) {
				normalized.WriteByte('%')
				normalized.WriteByte(hex[c>>4])
				normalized.WriteByte(hex[c&15])
				continue
			}
		}
		if c >= 128 {
			normalized.WriteByte('%')
			normalized.WriteByte(hex[c>>4])
			normalized.WriteByte(hex[c&15])
		} else {
			normalized.WriteByte(c)
		}
	}
	return normalized.String(), true
}

func feedHexValue(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}
