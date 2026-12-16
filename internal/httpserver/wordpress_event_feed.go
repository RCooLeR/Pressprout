package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type wordPressEventFeedReader interface {
	WalkWordPressEventFeed(context.Context, uuid.UUID, uuid.UUID, string, bool, func(string) error, func(string, storage.FeedEntry) error) error
}

type wordPressEventFeed struct {
	reader wordPressEventFeedReader
	source string
	home   url.URL
}

func newWordPressEventFeed(lookup PublicReader, origin url.URL, source, base string) (*wordPressEventFeed, error) {
	if source == "" && base == "" {
		return nil, nil
	}
	reader, ok := lookup.(wordPressEventFeedReader)
	if !ok || !storage.ValidWordPressSourceKey(source) {
		return nil, errors.New("WordPress Event feeds require an Event import source and reader")
	}
	home, err := wordPressFeedHome(origin, base)
	if err != nil {
		return nil, err
	}
	return &wordPressEventFeed{reader: reader, source: source, home: home}, nil
}

func (f *wordPressEventFeed) serve(h *publicHandler, w http.ResponseWriter, r *http.Request) bool {
	if f == nil {
		return false
	}
	kind := f.format(r.URL)
	if kind == "" {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		publicError(w, r, http.StatusMethodNotAllowed)
		return true
	}
	h.serveSyndication(w, r, "", kind, "", f)
	return true
}

func (f *wordPressEventFeed) format(target *url.URL) string {
	path, ok := strings.CutPrefix(target.EscapedPath(), f.home.EscapedPath())
	if !ok {
		return ""
	}
	if path == "" || path == "index.php" {
		switch target.RawQuery {
		case "post_type=event&feed=rss2", "feed=rss2&post_type=event":
			return "feed.rss"
		case "post_type=event&feed=atom", "feed=atom&post_type=event":
			return "feed.atom"
		}
	}
	if target.RawQuery != "post_type=event" {
		return ""
	}
	switch strings.TrimPrefix(path, "index.php/") {
	case "feed/", "feed/rss2/":
		return "feed.rss"
	case "feed/atom/":
		return "feed.atom"
	}
	return ""
}

func (f *wordPressEventFeed) atomSelf() string {
	self := f.home
	self.RawQuery = "post_type=event&feed=atom"
	return self.String()
}
