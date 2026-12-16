package rendering

import (
	_ "embed"
	"html/template"
	"io"
	"strings"
	"time"

	article "github.com/RCooLeR/Pressprout/internal/content"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

//go:embed default-discussion.html
var defaultDiscussionHTML string

const discussionEntryName = "discussion.html"
const defaultDiscussionEntryName = "default-discussion.html"

// DiscussionPage exposes the public discussion of one currently published article.
type DiscussionPage struct {
	// Modules are the built-in modules that are on (.Modules.<id>).
	Modules                                                           builtinmodules.Set
	Consent                                                           template.HTML
	Locale, Title, ArticleURL, CanonicalURL, Next, FeedURL, ThreadURL string
	Open, Submitted                                                   bool
	Problem, Restart                                                  string
	Form, RetryForm                                                   *DiscussionForm
	Items                                                             []DiscussionItem
	Navigation                                                        []article.NavigationLink
	Dates                                                             article.SiteDates
}

// DiscussionItem holds plain text and the immediate parent only if it is public.
type DiscussionItem struct {
	ID, ParentID, ParentURL, ParentAuthor, AuthorName, Body, Kind, URL string
	CreatedAt                                                          time.Time
	ReplyForm                                                          *DiscussionForm
}

// DiscussionForm contains the controls and stable request ID for one submission.
type DiscussionForm struct {
	NewComment                                            bool
	Action, Locale, RequestID, ParentID, AuthorName, Body string
	AuthorNameLimit, BodyLimit                            int
}

func (r *Renderer) discussionEntry(consulted *[]string) *template.Template {
	return r.selectEntry(consulted, r.discussionFallback, false, discussionEntryName)
}

// DiscussionTemplateName reports the entry selected for public discussion.
func (r *Renderer) DiscussionTemplateName() string { return r.discussionEntry(nil).Name() }

// RenderDiscussion writes the selected public discussion template.
func (r *Renderer) RenderDiscussion(w io.Writer, page DiscussionPage) error {
	entry := r.discussionEntry(nil)
	if r.NavigationMenu(entry.Name()) == "" {
		page.Navigation = nil
	}
	if page.Problem != "" {
		problem, err := r.builtinBundle.Translate(page.Locale, page.Problem)
		if err != nil {
			return err
		}
		page.Problem = problem
	}
	return renderDiscussion(w, entry, page)
}

func renderDiscussion(w io.Writer, entry *template.Template, page DiscussionPage) error {
	view := presentation{Consent: page.Consent, Locale: page.Locale, CanonicalURL: page.CanonicalURL, Content: content{Title: page.Title},
		Discussion: &page, Navigation: page.Navigation, Dates: page.Dates.ForLocale(page.Locale), Modules: page.Modules.Flags()}
	var head strings.Builder
	if err := execute(&head, archiveHead, view); err != nil {
		return err
	}
	view.Head = template.HTML(head.String())
	return execute(w, entry, view)
}

func smokeDiscussion(entry *template.Template, locale string, navigation bool) error {
	page := DiscussionPage{Locale: locale, Title: "Sample article", ArticleURL: "https://example.com/en/sample",
		CanonicalURL: "https://example.com/_pressprout/discussion/sample",
		FeedURL:      "https://example.com/_pressprout/discussion/sample/feed.rss", Open: true}
	page.Form = &DiscussionForm{Action: "/_pressprout/discussion/sample", Locale: locale, RequestID: "sample-request",
		AuthorNameLimit: 160, BodyLimit: 8000}
	page.Items = []DiscussionItem{{ID: "comment-one", AuthorName: "Sample author", Kind: "comment", ReplyForm: page.Form,
		URL: page.CanonicalURL + "/comments/comment-one"}}
	if err := renderDiscussion(io.Discard, entry, page); err != nil {
		return err
	}
	page.RetryForm = page.Form
	page.Form = nil
	page.Items[0].ReplyForm = nil
	page.Problem, page.Restart = "Check your display name and comment.", "/_pressprout/discussion/sample"
	if err := renderDiscussion(io.Discard, entry, page); err != nil {
		return err
	}
	page.RetryForm = nil
	page.Problem, page.Restart = "", ""
	page.Open = false
	page.FeedURL = ""
	page.ThreadURL = page.CanonicalURL
	page.Next = page.CanonicalURL + "?after=cursor"
	page.Items = []DiscussionItem{
		{ID: "comment-one", AuthorName: "Sample author", Body: "Sample comment", Kind: "comment", CreatedAt: time.Unix(1, 0)},
		{ID: "comment-two", ParentID: "comment-one", ParentAuthor: "Sample author", AuthorName: "Sample reply author",
			Body: "Sample reply", Kind: "pingback", CreatedAt: time.Unix(2, 0)},
	}
	if navigation {
		page.Navigation = navigationSample()
	}
	return renderDiscussion(io.Discard, entry, page)
}
