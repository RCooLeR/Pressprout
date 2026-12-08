package httpserver

import (
	"context"
	"encoding/xml"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	discussionFeedSuffix     = "/feed.rss"
	discussionCollectionFeed = "feed.rss"
	discussionLocalizedFeeds = "feeds/"
	// SiteDiscussionFeedPath is the mixed-language RSS feed on the public host.
	SiteDiscussionFeedPath = DiscussionPrefix + discussionCollectionFeed
)

type discussionFeedReader interface {
	ListPublicDiscussionFeed(context.Context, uuid.UUID, uuid.UUID, string, int) ([]storage.PublicDiscussionFeedItem, error)
}

func discussionCollectionFeedURL(origin url.URL, locale string) string {
	tail := discussionCollectionFeed
	if locale != "" {
		tail = discussionLocalizedFeeds + locale + ".rss"
	}
	link, ok := seo.AbsoluteURL(origin, DiscussionPrefix+tail)
	if !ok {
		return ""
	}
	return link.String()
}

func (h *discussionHandler) serveDiscussionCollectionFeed(w http.ResponseWriter, r *http.Request, tail string) {
	var locale string
	if tail != discussionCollectionFeed {
		segment := strings.TrimPrefix(tail, discussionLocalizedFeeds)
		tag, ok := strings.CutSuffix(segment, ".rss")
		canonical, err := storage.CanonicalLocale(tag)
		if !ok || err != nil || canonical != tag || tag == "" {
			publicError(w, r, http.StatusNotFound)
			return
		}
		locale = tag
	}
	if !allowDiscussionRead(w, r) {
		return
	}
	reader, ok := h.reader.(discussionFeedReader)
	if !ok {
		publicError(w, r, http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	rows, err := reader.ListPublicDiscussionFeed(ctx, h.site, h.host, locale, discussionPageSize)
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	recent, _ := seo.AbsoluteURL(h.origin, recentDiscussionPath)
	channel := rssChannel{Title: recentDiscussionTitle, Link: recent.String(), Language: locale}
	if locale != "" {
		channel.Link = collectionURL(h.origin, locale, "archive")
	}
	if locale != "" {
		channel.Title = publicText(locale, recentDiscussionTitle)
	}
	channel.Description = channel.Title
	for _, comment := range rows {
		channel.Items = append(channel.Items, discussionRSSItem(h.origin, comment.ContentID, comment.ID, recentCommentGUID(comment),
			recentCommentTitle(comment), comment.Body, comment.CreatedAt))
	}
	writeDiscussionRSS(w, r, channel)
}

func (h *discussionHandler) serveDiscussionFeed(w http.ResponseWriter, r *http.Request, edition string) {
	id, ok := canonicalDiscussionID(edition)
	if !ok {
		publicError(w, r, http.StatusNotFound)
		return
	}
	if !allowDiscussionRead(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	thread, err := h.reader.ReadPublicDiscussion(ctx, h.site, h.host, id, nil, discussionPageSize)
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	link, _ := seo.AbsoluteURL(h.origin, discussionPath(id))
	channel := rssChannel{Title: thread.Title, Link: link.String(),
		Description: thread.Title, Language: thread.Locale}
	for _, comment := range thread.Comments {
		title := comment.AuthorName
		if title == "" {
			title = thread.Title
		}
		channel.Items = append(channel.Items, discussionRSSItem(h.origin, id, comment.ID, comment.ID, title, comment.Body, comment.CreatedAt))
	}
	writeDiscussionRSS(w, r, channel)
}

func allowDiscussionRead(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		publicError(w, r, http.StatusNotFound)
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		publicError(w, r, http.StatusMethodNotAllowed)
		return false
	}
	return true
}

func discussionRSSItem(origin url.URL, edition, comment, guid uuid.UUID, title, body string, createdAt time.Time) rssItem {
	link, _ := seo.AbsoluteURL(origin, discussionCommentPath(edition, comment))
	return rssItem{
		Title: title, Link: link.String(), GUID: rssGUID{Value: guid.URN()},
		PubDate: createdAt.UTC().Format(time.RFC1123Z),
		// RSS descriptions can contain HTML. Escape visitor text before XML encoding.
		Description: html.EscapeString(body),
	}
}

func writeDiscussionRSS(w http.ResponseWriter, r *http.Request, channel rssChannel) {
	data, err := xml.Marshal(rssFeed{Version: "2.0", Channel: channel})
	if err != nil {
		publicError(w, r, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	if channel.Language != "" {
		w.Header().Set("Content-Language", channel.Language)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(xml.Header)+len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(xml.Header))
		_, _ = w.Write(data)
	}
}
