package httpserver

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Stable links and feed GUIDs refer to one canonical spelling of each UUID.
func canonicalDiscussionID(value string) (uuid.UUID, bool) {
	id, err := uuid.Parse(value)
	return id, err == nil && id != uuid.Nil && id.String() == value
}

func (h *discussionHandler) serveDiscussionComment(w http.ResponseWriter, r *http.Request, edition, comment string) {
	id, validEdition := canonicalDiscussionID(edition)
	commentID, validComment := canonicalDiscussionID(comment)
	if !validEdition || !validComment || r.URL.RawQuery != "" || r.URL.ForceQuery {
		publicError(w, r, http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		publicError(w, r, http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	thread, err := h.reader.ReadPublicDiscussionComment(ctx, h.site, h.host, id, commentID)
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	policy := englishOnly.AddressPolicy(false)
	if lr, ok := h.reader.(languageLayoutReader); ok {
		if layout, err := lr.LanguageLayout(ctx, h.site, h.host); err == nil {
			policy = layout.AddressPolicy(readPermalinkBases(ctx, h.reader, h.site).UseTrailingSlash())
		}
	}
	article, ok := policy.PublicURL(h.origin, thread.Path)
	if !ok {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	item, err := publicDiscussionItem(id, thread.Comment, thread.Locale, thread.Open && h.submitter != nil)
	if err != nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	threadURL, _ := seo.AbsoluteURL(h.origin, discussionPath(id))
	canonical, _ := seo.AbsoluteURL(h.origin, item.URL)
	h.writeDiscussion(ctx, w, r, http.StatusOK, rendering.DiscussionPage{Modules: builtinmodules.FromContext(r.Context()),
		Locale: thread.Locale, Title: thread.Title, Open: thread.Open, ArticleURL: article.String(),
		CanonicalURL: canonical.String(), ThreadURL: threadURL.String(), FeedURL: threadURL.String() + discussionFeedSuffix,
		Items: []rendering.DiscussionItem{item},
	})
}

// A permalink can survive pagination. Its reply form posts to the edition's
// ordinary submission endpoint, which rechecks publication and parent status.
func publicDiscussionItem(id uuid.UUID, comment storage.PublicDiscussionComment, locale string, canReply bool) (rendering.DiscussionItem, error) {
	item := rendering.DiscussionItem{
		ID: comment.ID.String(), URL: discussionCommentPath(id, comment.ID), AuthorName: comment.AuthorName,
		Body: comment.Body, Kind: string(comment.Kind), CreatedAt: comment.CreatedAt.UTC(),
	}
	if comment.ParentID != uuid.Nil {
		item.ParentURL = discussionCommentPath(id, comment.ParentID)
		item.ParentID, item.ParentAuthor = comment.ParentID.String(), comment.ParentAuthor
	}
	if canReply {
		form, err := discussionForm(id, comment.ID)
		if err != nil {
			return rendering.DiscussionItem{}, err
		}
		form.Locale = locale
		item.ReplyForm = form
	}
	return item, nil
}
