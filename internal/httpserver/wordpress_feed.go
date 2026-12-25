package httpserver

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type wordPressFeedReader interface {
	WalkWordPressFeed(context.Context, uuid.UUID, uuid.UUID, string, func(string) error, func(string, storage.FeedEntry) error) error
}

type wordPressFeed struct {
	reader wordPressFeedReader
	source string
	home   url.URL
}

func newWordPressFeed(lookup PublicReader, origin url.URL, source, base string) (*wordPressFeed, error) {
	if source == "" && base == "" {
		return nil, nil
	}
	reader, ok := lookup.(wordPressFeedReader)
	if !ok || !storage.ValidWordPressSourceKey(source) {
		return nil, errors.New("WordPress article feeds require a configured import source and feed reader")
	}
	home, err := wordPressFeedHome(origin, base)
	if err != nil {
		return nil, err
	}
	return &wordPressFeed{reader: reader, source: source, home: home}, nil
}

func wordPressFeedHome(origin url.URL, base string) (url.URL, error) {
	if base == "" {
		base = "/"
	}
	// Use the same decoded, canonical path rules as public article links.
	// Keep a trailing slash on the site home, including on a subdirectory site.
	dir := strings.TrimSuffix(base, "/")
	if dir == "" {
		dir = "/"
	}
	home, valid := seo.AbsoluteURL(origin, dir)
	if !valid || base == "//" || (dir != "/" && strings.HasSuffix(dir, "/")) {
		return url.URL{}, errors.New("WordPress feed base must be an absolute, canonical site path")
	}
	if home.Path != "/" {
		home.Path += "/"
	}
	return home, nil
}

// Match only stock main-feed request targets. In particular, an article's
// comment feed and a filtered category or author query have different membership.
func (f *wordPressFeed) format(target *url.URL) string {
	path, ok := strings.CutPrefix(target.EscapedPath(), f.home.EscapedPath())
	if !ok {
		return ""
	}
	if path == "" || path == "index.php" {
		switch target.RawQuery {
		case "feed=rss2":
			return "feed.rss"
		case "feed=atom":
			return "feed.atom"
		}
		return ""
	}
	if target.ForceQuery || target.RawQuery != "" {
		return ""
	}
	path = strings.TrimSuffix(strings.TrimPrefix(path, "index.php/"), "/")
	switch path {
	case "feed", "feed/rss2", "rss2":
		return "feed.rss"
	case "feed/atom", "atom":
		return "feed.atom"
	default:
		return ""
	}
}
