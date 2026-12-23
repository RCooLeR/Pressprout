// Package quality checks a saved native article using the same block reader
// as the public renderer. Opaque imports and extension payloads stay private.
package quality

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const (
	MissingAlt      = "missing_alt"
	BrokenLocalLink = "broken_local_link"
	maxLinkProbes   = 128
)

type Finding struct {
	Rule       string `json:"rule"`
	Occurrence string `json:"occurrence"`
	Path       string `json:"path,omitempty"`
}

// Document is an article body as readers get it, with its pinned sections in
// place. UncheckedSections counts pins whose content could not be read.
type Document struct {
	Body              json.RawMessage
	UncheckedSections int
}

// CompleteRules distinguishes a clear result from a temporarily uncheckable
// route. On partial checks, only cleared link occurrences can be closed.
type Report struct {
	UncheckedOccurrences map[string]bool `json:"-"`
	ClearedLinks         []string        `json:"-"`
	Findings             []Finding       `json:"findings"`
	CompleteRules        []string        `json:"complete_rules"`
	UncheckedLinks       int             `json:"unchecked_links"`
	UncheckedSections    int             `json:"unchecked_sections"`
}

type LinkChecker func(context.Context, *url.URL) (int, error)

// Analyze checks each distinct public destination once, even when several
// native blocks or formatting runs contain that link. List row IDs remain
// stable when editors move rows between positions.
func Analyze(ctx context.Context, doc Document, articleURL *url.URL, check LinkChecker) (Report, error) {
	return analyze(ctx, doc, articleURL, check, maxLinkProbes)
}

// AnalyzeAll serves the operator's resumable batch sweep. Interactive checks
// have a smaller per-request budget and leave deferred rules open.
func AnalyzeAll(ctx context.Context, doc Document, articleURL *url.URL, check LinkChecker) (Report, error) {
	return analyze(ctx, doc, articleURL, check, math.MaxInt)
}

func analyze(ctx context.Context, doc Document, articleURL *url.URL, check LinkChecker, limit int) (Report, error) {
	if articleURL == nil || articleURL.Host == "" || articleURL.User != nil || (articleURL.Scheme != "https" && articleURL.Scheme != "http") {
		return Report{}, errors.New("quality checks require the article's public URL")
	}
	report := Report{Findings: []Finding{}, CompleteRules: []string{}, UncheckedSections: doc.UncheckedSections}
	// An earlier finding could belong to a section that was not read.
	sectionsRead := doc.UncheckedSections == 0
	if sectionsRead {
		report.CompleteRules = append(report.CompleteRules, MissingAlt)
	}
	uses := make(map[string][]string)
	unknownBase := make(map[string]bool)
	collect := func(id string, runs []content.Run) {
		for _, run := range runs {
			if run.Href == "" || strings.HasPrefix(run.Href, "#") {
				continue
			}
			ref, err := url.Parse(run.Href)
			if err != nil {
				continue
			}
			if articleURL.Path == "" && !ref.IsAbs() && !strings.HasPrefix(ref.Path, "/") {
				if ref.RawQuery == "" && ref.Path != "" {
					unknownBase[run.Href] = true
				}
				continue
			}
			resolved := articleURL.ResolveReference(ref)
			if !publicTarget(articleURL, resolved) {
				continue
			}
			key := resolved.EscapedPath()
			if key == "" {
				key = "/"
			}
			// Consecutive inline marks often split a single hyperlink into runs.
			locations := uses[key]
			if len(locations) == 0 || locations[len(locations)-1] != id {
				uses[key] = append(locations, id)
			}
		}
	}
	var walkList func(*content.List)
	walkList = func(list *content.List) {
		if list == nil {
			return
		}
		for _, row := range list.Items {
			collect(row.ID, row.Runs)
			walkList(row.List)
		}
	}
	for _, block := range content.PublicBlocks(doc.Body) {
		if block.Type == "image" && !block.Decorative && strings.TrimSpace(block.Alt) == "" {
			report.Findings = append(report.Findings, Finding{Rule: MissingAlt, Occurrence: block.ID})
		}
		for _, paragraph := range block.Paragraphs {
			collect(block.ID, paragraph.Runs)
		}
		walkList(block.List)
	}
	paths := make([]string, 0, len(uses))
	report.UncheckedLinks = len(unknownBase)
	for path := range uses {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	// A relative target without a canonical base could match any earlier finding.
	if len(unknownBase) == 0 && sectionsRead {
		report.UncheckedOccurrences = make(map[string]bool)
	}
	for i, path := range paths {
		hash := sha256.Sum256([]byte(path))
		suffix := "/" + hex.EncodeToString(hash[:16])
		deferPath := func() {
			report.UncheckedLinks++
			if report.UncheckedOccurrences != nil {
				for _, id := range uses[path] {
					report.UncheckedOccurrences[id+suffix] = true
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		if check == nil || i >= limit {
			deferPath()
			continue
		}
		target, err := articleURL.Parse(path)
		if err != nil {
			return Report{}, err
		}
		status, err := check(ctx, target)
		if err != nil || (status >= 500 && status != http.StatusLoopDetected) || status == http.StatusTooManyRequests {
			deferPath()
			continue
		}
		broken := status == http.StatusNotFound || status == http.StatusGone || status == http.StatusLoopDetected
		display := path
		if len(display) > 1024 {
			display = "" // The stable occurrence still identifies the full target.
		}
		for _, id := range uses[path] {
			occurrence := id + suffix
			if broken {
				report.Findings = append(report.Findings, Finding{Rule: BrokenLocalLink, Occurrence: occurrence, Path: display})
			} else {
				report.ClearedLinks = append(report.ClearedLinks, occurrence)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if report.UncheckedLinks == 0 && sectionsRead {
		report.ClearedLinks = nil
		report.UncheckedOccurrences = nil
		report.CompleteRules = append(report.CompleteRules, BrokenLocalLink)
	}
	return report, nil
}

// An article's public origin and anonymous path are the full lookup scope.
// Keep signed queries and private or operational endpoints out of receipts.
func publicTarget(origin, target *url.URL) bool {
	if target.User != nil || target.Scheme != origin.Scheme || !strings.EqualFold(target.Host, origin.Host) ||
		target.RawQuery != "" || target.ForceQuery || strings.HasPrefix(target.Path, "//") ||
		strings.Contains(target.Path, "\\") || strings.IndexFunc(target.Path, unicode.IsControl) >= 0 || len(target.EscapedPath()) > 2048 {
		return false
	}
	for segment := range strings.SplitSeq(target.Path, "/") {
		if segment == ".." || segment == "." {
			return false
		}
	}
	// Category and tag archives share a namespace with operational routes.
	// Let the public taxonomy handler decide whether the term still exists.
	if strings.HasPrefix(target.EscapedPath(), content.TaxonomyPrefix) {
		return true
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(strings.ToLower(target.Path), "/"), "/")
	switch first {
	case "admin", "api", "login", "preview", "download", "_pressprout", ".well-known":
		return false
	}
	return true
}

type probeKey struct{}

// IsLinkProbe lets the site's visitor 404 report exclude checks made by an
// editor. Clients cannot set this process-local context value over HTTP.
func IsLinkProbe(ctx context.Context) bool {
	value, _ := ctx.Value(probeKey{}).(bool)
	return value
}

// HandlerChecker uses anonymous HEAD requests against the supplied public
// handler. Local redirects are checked to their final destination.
func HandlerChecker(handler http.Handler, origin *url.URL) LinkChecker {
	return func(ctx context.Context, target *url.URL) (int, error) {
		if handler == nil || origin == nil || target == nil || !publicTarget(origin, target) {
			return 0, errors.New("public link checker unavailable")
		}
		ctx = context.WithValue(ctx, probeKey{}, true)
		seen := make(map[string]bool)
		for len(seen) < 9 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			key := target.EscapedPath()
			if seen[key] {
				return http.StatusLoopDetected, nil
			}
			seen[key] = true
			// A fragment addresses the client document and never enters HTTP.
			withoutFragment := *target
			withoutFragment.Fragment, withoutFragment.RawFragment = "", ""
			req := httptest.NewRequestWithContext(ctx, http.MethodHead, withoutFragment.String(), nil)
			response := httptest.NewRecorder()
			response.Body = nil
			handler.ServeHTTP(response, req)
			switch response.Code {
			case 301, 302, 303, 307, 308:
				location := response.Header().Get("Location")
				next, err := target.Parse(location)
				if err != nil || location == "" || !publicTarget(origin, next) {
					return 0, errors.New("redirect destination outside public link check")
				}
				target = next
			default:
				return response.Code, nil
			}
		}
		return http.StatusLoopDetected, nil
	}
}
