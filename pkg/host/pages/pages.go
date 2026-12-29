// Package pages lets a custom Pressprout host print public pages and answer
// addresses of its own with its own Go code, inside the web server.
package pages

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

// Kind tells where a page is shown.
type Kind string

const (
	// Public is a published page at its canonical address.
	Public Kind = "public"
	// Protected is a published page after its visitor gave the password.
	Protected Kind = "protected"
	// Preview is a draft or an earlier revision at a private preview address.
	Preview Kind = "preview"
	// PreviewRow is one row of a flexible field at a private preview address.
	PreviewRow Kind = "preview-row"
)

// Page is one edition as the active theme rendered it. Pressprout has already
// decided that this visitor may see it.
type Page struct {
	Kind                      Kind
	SiteID, HostID, ContentID uuid.UUID
	TypeKey, Locale, Title    string
	Revision                  int64
	// Path is the decoded path in the page's garden, CanonicalURL the complete
	// public address, also for a preview.
	Path, CanonicalURL string
	// Query is what the visitor added to the address. Pages with a query are
	// never cached.
	Query url.Values
	// HTML is the complete output of the theme, with everything that its
	// template chose to hand over. It may be changed in place.
	HTML []byte
}

// Printed is the page to send. Without ContentVersion, Dependencies and
// ExpiresAt it is cached like a page of the theme, until this page changes.
type Printed struct {
	HTML []byte
	// Missing answers as for an address without a page. HTML is ignored.
	Missing bool
	// ContentVersion is the Site.ContentVersion of the lists, counts or menus
	// that the page shows. A cached copy is used while it is the current one.
	ContentVersion string
	// Dependencies and ExpiresAt work as in metadata.Overrides.
	Dependencies []metadata.Dependency
	ExpiresAt    time.Time
}

// Site is what the host's own code may ask Pressprout.
type Site interface {
	// ContentVersion changes with every publication, withdrawal, move, menu,
	// category and site setting, whichever process made the change. It costs
	// one small database read.
	ContentVersion(context.Context) (string, error)
}

// Hooks belongs to one host invocation. Callbacks must be safe for concurrent
// use and honor cancellation. The zero value keeps the pages of the theme.
type Hooks struct {
	// Print runs after the theme rendered a page. An error answers 503 and is
	// logged. Print must not request pages from this server: it holds one of
	// the limited places for rendering.
	Print func(context.Context, Page) (Printed, error)
	// Version returns the current version of a declared dependency, as in
	// metadata.Hooks. Declaring dependencies without it bypasses the cache.
	Version func(ctx context.Context, key string) (string, error)
	// Handler wraps the public site once, at the start of the server. It
	// stands behind the access rules and the maintenance mode, and it does not
	// see the desk, its API, agents or previews. Pass on what is not yours.
	Handler func(ctx context.Context, site Site, next http.Handler) (http.Handler, error)
}

type rawKey struct{}

// Raw marks a request that the host's own code sends to the handler it wraps.
// A page comes as the theme rendered it, neither printed nor cached. The public
// content API answers even while its module is off for visitors, who cannot
// make such a request.
func Raw(ctx context.Context) context.Context { return context.WithValue(ctx, rawKey{}, true) }

// IsRaw tells whether Raw marked the request.
func IsRaw(ctx context.Context) bool { return ctx.Value(rawKey{}) != nil }

// Transport sends the requests of an http.Client to a handler in this process,
// without a network connection. Use the site's public origin in the address.
func Transport(handler http.Handler) http.RoundTripper { return transport{handler} }

type transport struct{ handler http.Handler }

func (t transport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Body != nil {
		defer request.Body.Close()
	}
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	// A server request has a target without scheme and host.
	inside := request.Clone(request.Context())
	if inside.Host == "" {
		inside.Host = request.URL.Host
	}
	inside.URL.Scheme, inside.URL.Host = "", ""
	inside.RequestURI, inside.RemoteAddr = inside.URL.RequestURI(), "127.0.0.1:0"
	if inside.Body == nil {
		inside.Body = http.NoBody
	}
	answer := &recorder{header: http.Header{}}
	t.handler.ServeHTTP(answer, inside)
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	answer.WriteHeader(http.StatusOK) // Nothing, when the handler wrote a status.
	return &http.Response{
		Status: strconv.Itoa(answer.status) + " " + http.StatusText(answer.status), StatusCode: answer.status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: answer.sent,
		Body: io.NopCloser(&answer.body), ContentLength: int64(answer.body.Len()), Request: request,
	}, nil
}

type recorder struct {
	header, sent http.Header
	status       int
	body         bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 && status >= 200 {
		r.status, r.sent = status, r.header.Clone()
	}
}

func (r *recorder) Write(body []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	if r.status == http.StatusNoContent || r.status == http.StatusNotModified {
		return 0, errors.New("this status has no body")
	}
	return r.body.Write(body)
}
