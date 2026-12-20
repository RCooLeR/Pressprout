// Package metadata lets a custom Pressprout host adapt public page metadata
// without replacing the head template or handling raw markup.
package metadata

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Identity identifies a published edition on one host. Path is the decoded
// public route. CanonicalURL includes the configured origin and, for HTML,
// honors an editorial canonical target. RenderedAt is the UTC evaluation
// instant, independent of both publication clocks.
type Identity struct {
	SiteID, HostID, ContentID, TypeID  uuid.UUID
	TypeNamespace, TypeKey             string
	Locale, Path, CanonicalURL         string
	Revision                           int64
	PublishedAt, UpdatedAt, RenderedAt time.Time
}

// Page supplies the published title and resolved metadata after applying
// site, type and localized revision settings.
type Page struct {
	Identity
	Title    string
	Resolved Resolved
}

// Resolved contains plain text. SchemaType identifies the article entity or
// WebPage for a standalone page. Archives have no WebPage node.
type Resolved struct {
	Title, Description                   string
	OpenGraphTitle, OpenGraphDescription string
	TwitterTitle, TwitterDescription     string
	WebPageDescription                   string
	SchemaType, Robots                   string
}

// Overrides changes only the named fields. Nil preserves a description and
// a pointer to an empty string omits it. A zero date leaves WebPage untouched.
// ExpiresAt is an exclusive, absolute limit on HTML reuse. Leave it zero for
// no time limit. Declare every mutable external input in Dependencies.
type Overrides struct {
	Description, OpenGraphDescription, TwitterDescription *string
	WebPageDescription                                    *string
	WebPageDateModified                                   time.Time
	ExpiresAt                                             time.Time
	Dependencies                                          []Dependency
}

// Dependency identifies the version of a host-owned input used in a render.
// Keys must distinguish all relevant sites, editions and data sources.
type Dependency struct {
	Key, Version string
}

// Hooks belongs to one host invocation. Callbacks must be safe for concurrent
// use, honor cancellation and return only public, visitor-independent data.
// Errors fail the affected response without serving stale metadata. The
// zero value keeps Pressprout's built-in behavior.
type Hooks struct {
	// Page runs before rendering a public edition, including a Page assigned
	// to a listing. It does not run on warm hits or private previews.
	Page func(context.Context, Page) (Overrides, error)
	// Version returns the current version for a declared dependency key.
	// Pressprout checks it on cache fills and hits, including conditional
	// GETs. Declaring dependencies without Version bypasses the HTML cache.
	Version func(ctx context.Context, key string) (string, error)
	// SitemapLastModified runs for each eligible ordinary sitemap URL.
	// Return zero to keep UpdatedAt. It receives the URL listed in the shard.
	SitemapLastModified func(context.Context, Identity) (time.Time, error)
}
