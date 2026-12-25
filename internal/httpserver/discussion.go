package httpserver

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// DiscussionPrefix reserves public discussion pages outside article routes.
const DiscussionPrefix = collectionPrefix + "discussion/"

const discussionPageSize = 20

type publicDiscussionReader interface {
	ReadPublicDiscussion(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, *storage.DiscussionCursor, int) (storage.PublicDiscussionPage, error)
	ReadPublicDiscussionComment(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.PublicDiscussion, error)
}

// NewDiscussionWithThemes serves approved discussion for currently public articles.
func NewDiscussionWithThemes(site, host uuid.UUID, origin string, store *storage.Store, current func(context.Context) (*rendering.Renderer, error), allowedOrigins ...string) (http.Handler, error) {
	if store == nil {
		return nil, storage.ErrInvalid
	}
	return newDiscussionWithThemes(site, host, origin, store, current, allowedOrigins...)
}

func newDiscussionWithThemes(site, host uuid.UUID, origin string, reader publicDiscussionReader, current currentTheme, allowedOrigins ...string) (http.Handler, error) {
	if site == uuid.Nil || host == uuid.Nil || reader == nil || current == nil {
		return nil, storage.ErrInvalid
	}
	base, err := ParseOrigin(origin)
	if err != nil {
		return nil, err
	}
	commands, err := NewVisitorCommandOrigins("public-discussion-origin", allowedOrigins)
	if err != nil {
		return nil, err
	}
	menus, _ := reader.(navigationReader)
	submitter, _ := reader.(discussionSubmitter)
	h := &discussionHandler{site: site, host: host, origin: *base, reader: reader, theme: current,
		submitter: submitter, commandOrigins: commands, navigation: hostNavigation{site, host, menus}}
	selected := AtOrigin(base, h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		publicError(w, r, http.StatusNotFound)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "form-action 'self'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		selected.ServeHTTP(w, r)
	}), nil
}

type discussionHandler struct {
	site, host     uuid.UUID
	origin         url.URL
	reader         publicDiscussionReader
	submitter      discussionSubmitter
	commandOrigins VisitorCommandOrigins
	theme          currentTheme
	navigation     hostNavigation
}

func discussionPath(id uuid.UUID) string { return DiscussionPrefix + id.String() }

func discussionCommentPath(id, commentID uuid.UUID) string {
	return discussionPath(id) + "/comments/" + commentID.String()
}

func (h *discussionHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tail, found := strings.CutPrefix(r.URL.EscapedPath(), DiscussionPrefix)
	if found && tail == recentDiscussionSegment {
		h.serveRecentDiscussion(w, r)
		return
	}
	if found && (tail == discussionCollectionFeed || strings.HasPrefix(tail, discussionLocalizedFeeds)) {
		h.serveDiscussionCollectionFeed(w, r, tail)
		return
	}
	if edition, feed := strings.CutSuffix(tail, discussionFeedSuffix); found && feed {
		h.serveDiscussionFeed(w, r, edition)
		return
	}
	if edition, comment, single := strings.Cut(tail, "/comments/"); found && single {
		h.serveDiscussionComment(w, r, edition, comment)
		return
	}
	if r.Method == http.MethodOptions && len(h.commandOrigins) != 0 {
		if _, valid := canonicalDiscussionID(tail); !found || !valid || r.URL.RawQuery != "" || r.URL.ForceQuery {
			publicError(w, r, 404)
			return
		}
		if status := h.commandOrigins.Check(w, r, h.origin.String(), discussionResultMediaType); status != 0 {
			publicError(w, r, status)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		publicError(w, r, http.StatusMethodNotAllowed)
		return
	}
	id, valid := canonicalDiscussionID(tail)
	if !found || !valid {
		publicError(w, r, http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPost {
		h.submitDiscussion(w, r, id)
		return
	}
	h.readDiscussion(w, r, id, http.StatusOK, "", nil)
}

func (h *discussionHandler) readDiscussion(w http.ResponseWriter, r *http.Request, id uuid.UUID, status int, problem string, retry *rendering.DiscussionForm) {
	submitted := r.Method != http.MethodPost && r.URL.RawQuery == "submitted=1"
	var query string
	if !submitted {
		query = r.URL.RawQuery
	}
	cursor, ok := readArchiveCursor(query, true)
	if !ok || r.URL.ForceQuery {
		publicError(w, r, http.StatusBadRequest)
		return
	}
	var after *storage.DiscussionCursor
	if cursor != nil {
		after = &storage.DiscussionCursor{CreatedAt: cursor.PublishedAt, ID: cursor.ContentID}
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	thread, err := h.reader.ReadPublicDiscussion(ctx, h.site, h.host, id, after, discussionPageSize)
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
	link, _ := seo.AbsoluteURL(h.origin, discussionPath(id))
	page := rendering.DiscussionPage{Modules: builtinmodules.FromContext(r.Context()), Title: thread.Title, Locale: thread.Locale, ArticleURL: article.String(),
		CanonicalURL: link.String(), FeedURL: link.String() + discussionFeedSuffix, Open: thread.Open, Submitted: submitted, Problem: problem,
		Items: make([]rendering.DiscussionItem, 0, len(thread.Comments))}
	if thread.Open && h.submitter != nil {
		switch {
		case status == http.StatusConflict && problem == "discussion.duplicate":
			// No retry or restart is needed for an already received comment.
		case status == http.StatusConflict:
			page.Restart = discussionPath(id)
		case retry != nil:
			retry.Locale = thread.Locale
			page.RetryForm = retry
			if status == http.StatusUnprocessableEntity {
				page.Restart = discussionPath(id)
			}
		default:
			page.Form, err = discussionForm(id, uuid.Nil)
			if err != nil {
				publicError(w, r, http.StatusServiceUnavailable)
				return
			}
			page.Form.Locale = thread.Locale
		}
	}
	if cursor != nil {
		page.CanonicalURL += "?" + r.URL.RawQuery
	}
	if thread.Next != nil {
		token := encodeArchiveCursor(storage.PublishedItem{PublishedAt: thread.Next.CreatedAt, ContentID: thread.Next.ID})
		page.Next = link.String() + "?after=" + token
	}
	for _, comment := range thread.Comments {
		item, err := publicDiscussionItem(id, comment, thread.Locale, page.Form != nil)
		if err != nil {
			publicError(w, r, http.StatusServiceUnavailable)
			return
		}
		page.Items = append(page.Items, item)
	}
	h.writeDiscussion(ctx, w, r, status, page)
}

func (h *discussionHandler) writeDiscussion(ctx context.Context, w http.ResponseWriter, r *http.Request, status int, page rendering.DiscussionPage) {
	theme, err := h.theme(ctx)
	if err != nil || theme == nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	page.Navigation, err = h.navigation.links(ctx, page.Locale, theme.NavigationMenu(theme.DiscussionTemplateName()))
	if err == nil {
		page.Dates, err = h.navigation.dates(ctx)
	}
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	var body bytes.Buffer
	if err := theme.RenderDiscussion(&body, withDiscussionConsent(page, publicConsentSlot(consentEligibleRequest(r)))); err != nil {
		publicError(w, r, http.StatusInternalServerError)
		return
	}
	if status == http.StatusOK {
		addPublicAnnouncements(&body, r, page.Locale)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", page.Locale)
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body.Bytes())
	}
}
