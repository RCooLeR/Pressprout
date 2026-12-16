package httpserver

import (
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// Record the compiled entry and its reachable shared templates in the private
// sample. The anonymous HTML cache keeps only the serving entry's identity.
func traceTemplate(capture *diagnostics.Capture, elapsed time.Duration, theme *rendering.Renderer, locale string, lookup rendering.TemplateLookup) {
	// Missing files can include an article ID or a term slug taken from the
	// request. Only a filename that actually belongs to the theme is a source.
	// Candidates are detached from the compiled renderer by the lookup.
	for i, name := range lookup.Candidates {
		if name == lookup.Entry {
			continue
		}
		switch {
		case strings.HasPrefix(name, "content-"):
			lookup.Candidates[i] = "content-{id}.html"
		case strings.HasPrefix(name, "taxonomy-category-"):
			lookup.Candidates[i] = "taxonomy-category-{term}.html"
		case strings.HasPrefix(name, "taxonomy-tag-"):
			lookup.Candidates[i] = "taxonomy-tag-{term}.html"
		}
	}
	capture.Render(lookup.Entry, lookup.Source, elapsed, &diagnostics.TemplateLookup{
		Candidates: lookup.Candidates, Packages: lookup.Packages, Dependencies: lookup.Dependencies,
		Locale: locale, Catalogs: theme.CatalogLocales(lookup.Entry, locale),
	})
}

// TraceArchives samples HTML collection requests after origin selection.
// Collection pages read live rows, so their sample covers the listing and
// the actual chosen template, including requests that finish with a 304.
func TraceArchives(siteID uuid.UUID, store *diagnostics.Store, every uint64, next http.Handler) http.Handler {
	return NewLiveOptions(LiveOptionsSnapshot{TraceEvery: every}).TraceArchives(siteID, store, next)
}

// TraceArchives follows operational changes, including enabling sampling after startup.
func (o *LiveOptions) TraceArchives(siteID uuid.UUID, store *diagnostics.Store, next http.Handler) http.Handler {
	if store == nil {
		return next
	}
	var count atomic.Uint64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		tail, public := strings.CutPrefix(path, collectionPrefix)
		_, route, hasLocale := strings.Cut(tail, "/")
		archive := public && hasLocale && (route == "archive" || strings.HasPrefix(route, "archive/") || strings.HasPrefix(path, TaxonomyPrefix))
		every := o.Snapshot().TraceEvery
		if !archive || every == 0 || (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
			diagnostics.FromContext(r.Context()) != nil ||
			(every > 1 && count.Add(1)%every != 0 && !diagnostics.IsDebug(r.Context())) {
			next.ServeHTTP(w, r)
			return
		}
		ctx, sample := store.Begin(r.Context(), siteID, r.Method, path)
		defer store.Finish(sample)
		response := &archiveTraceResponse{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(response, r.WithContext(ctx))
		sample.Decision(http.StatusText(response.status), "live_archive", 0, 0, 0, 0, 0)
	})
}

type archiveTraceResponse struct {
	http.ResponseWriter
	status int
}

func (w *archiveTraceResponse) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *archiveTraceResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
