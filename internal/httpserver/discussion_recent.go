package httpserver

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	recentDiscussionSegment = "recent"
	recentDiscussionPath    = DiscussionPrefix + recentDiscussionSegment
	recentDiscussionTitle   = "Recent comments"
)

func recentCommentTitle(comment storage.PublicDiscussionFeedItem) string {
	if comment.AuthorName == "" {
		return comment.ArticleTitle
	}
	return comment.AuthorName + " — " + comment.ArticleTitle
}

func recentCommentGUID(comment storage.PublicDiscussionFeedItem) uuid.UUID {
	// The comment ID is unique within its edition.
	return uuid.NewSHA1(comment.ContentID, comment.ID[:])
}

func recentCommentExcerpt(body string) string {
	const limit = 160
	// Stop as soon as the excerpt is full. A long imported comment may be
	// nearly the whole page's byte allowance even when its first words fit.
	text := make([]rune, 0, limit+2)
	space := false
	for _, r := range body {
		if unicode.IsSpace(r) {
			space = len(text) > 0
			continue
		}
		if space {
			text = append(text, ' ')
			space = false
		}
		text = append(text, r)
		if len(text) > limit {
			return strings.TrimSuffix(string(text[:limit-1]), " ") + "…"
		}
	}
	return string(text)
}

func (h *discussionHandler) serveRecentDiscussion(w http.ResponseWriter, r *http.Request) {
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
	rows, err := reader.ListPublicDiscussionFeed(ctx, h.site, h.host, "", discussionPageSize)
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	policy := readAddressPolicyOrFallback(ctx, h.reader, h.site, h.host)
	prefix := policyGardenPrefix(policy)
	link, _ := seo.AbsoluteURL(h.origin, prefix+recentDiscussionPath)
	page := rendering.ArchivePage{Modules: builtinmodules.FromContext(r.Context()),
		Locale: "en", Title: recentDiscussionTitle, CanonicalURL: link.String(),
		EmptyLabel: "No comments yet.", RecentComments: true,
		CommentFeeds: []rendering.ArchiveFeedLink{
			{URL: discussionCollectionFeedURLInGarden(h.origin, prefix, ""), Label: "Recent comments (all languages) RSS"},
		},
		Items: make([]rendering.ArchiveItem, 0, len(rows)),
	}
	for _, row := range rows {
		link, _ := seo.AbsoluteURL(h.origin, prefix+discussionCommentPath(row.ContentID, row.ID))
		page.Items = append(page.Items, rendering.ArchiveItem{
			Title: recentCommentTitle(row), URL: link.String(), ID: recentCommentGUID(row).URN(), PublishedAt: row.CreatedAt,
			Excerpt: recentCommentExcerpt(row.Body),
		})
	}
	theme, err := h.theme(ctx)
	if err != nil || theme == nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	page.Navigation, err = h.navigation.links(ctx, page.Locale, theme.NavigationMenu(theme.ArchiveTemplateName(page)))
	if err == nil {
		page.Dates, err = h.navigation.dates(ctx)
	}
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	var body bytes.Buffer
	if err := theme.RenderArchive(&body, withArchiveConsent(page, publicConsentSlot(consentEligibleRequest(r)))); err != nil {
		publicError(w, r, http.StatusInternalServerError)
		return
	}
	addPublicAnnouncements(&body, r, page.Locale)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", page.Locale)
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body.Bytes())
	}
}
