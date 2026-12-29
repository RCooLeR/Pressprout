package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

var (
	// ErrPagePrint is a failure in the site's own code.
	ErrPagePrint = errors.New("the site's own code could not print the page")
	// ErrPageMissing is a page that the site's own code does not show.
	ErrPageMissing = errors.New("the site's own code has no page here")
)

// PagePrinter hands rendered pages to the code of a custom host. A nil printer
// keeps the page of the theme.
type PagePrinter struct {
	Hooks          pages.Hooks
	ContentVersion func(context.Context) (string, error)
	// Address gives the public address of a path in a garden. Previews and
	// password pages use it; a public page brings its canonical address.
	Address func(ctx context.Context, garden uuid.UUID, path string) (string, error)
}

// Active tells whether this request gets a printed page.
func (p *PagePrinter) Active(ctx context.Context) bool {
	return p != nil && p.Hooks.Print != nil && !pages.IsRaw(ctx)
}

// Print never lets a panic out: a cached page is rendered outside the
// recovery of the web server.
func (p *PagePrinter) Print(ctx context.Context, page pages.Page) (printed pages.Printed, err error) {
	if !p.Active(ctx) {
		return pages.Printed{HTML: page.HTML}, nil
	}
	if page.CanonicalURL == "" && page.Path != "" && p.Address != nil {
		if page.CanonicalURL, err = p.Address(ctx, page.HostID, page.Path); err != nil {
			return pages.Printed{}, err
		}
	}
	defer func() {
		if cause := recover(); cause != nil {
			slog.ErrorContext(ctx, "the site's own code panicked while it printed a page", "content_id", page.ContentID, "panic", cause)
			printed, err = pages.Printed{}, ErrPagePrint
		}
	}()
	printed, err = p.Hooks.Print(ctx, page)
	switch {
	case err != nil:
		slog.WarnContext(ctx, "the site's own code could not print a page", "content_id", page.ContentID, "error", err)
		return pages.Printed{}, fmt.Errorf("%w: %w", ErrPagePrint, err)
	case printed.Missing:
		return pages.Printed{}, ErrPageMissing
	}
	return printed, nil
}

// validity adds what the printed page depends on to the checks of its head.
// False means that a dependency has no way to be checked.
func (p *PagePrinter) validity(printed pages.Printed, head *metadataValidity) (*metadataValidity, bool) {
	if len(printed.Dependencies) > 0 && p.Hooks.Version == nil || printed.ContentVersion != "" && p.ContentVersion == nil {
		return nil, false
	}
	check := newMetadataValidity(printed.ExpiresAt, printed.Dependencies, p.versionOf)
	if printed.ContentVersion != "" {
		check = check.and(newMetadataValidity(time.Time{}, []metadata.Dependency{{Version: printed.ContentVersion}},
			func(ctx context.Context, _ string) (string, error) { return p.ContentVersion(ctx) }))
	}
	return check.and(head), true
}

func (p *PagePrinter) versionOf(ctx context.Context, key string) (string, error) {
	return p.Hooks.Version(ctx, key)
}

type visitorQuery struct{}

// withVisitorQuery keeps the query for the printer. The shared render of a
// cached page never has one.
func withVisitorQuery(r *http.Request) *http.Request {
	if r.URL.RawQuery == "" {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), visitorQuery{}, r.URL.Query()))
}

func queryOf(ctx context.Context) url.Values {
	query, _ := ctx.Value(visitorQuery{}).(url.Values)
	return query
}
