package importer

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const maxRedirectCSVBytes = 32 << 20

type redirectRow struct {
	source, target string
	status         int
	issue          string
	inactive       bool
}

// WordPressRedirectPlan owns the bounded set of source rows. The entire CSV is
// parsed before applying any rule so a late collision or loop cannot create a
// different route depending on the order of records in the export.
type WordPressRedirectPlan struct {
	provider string
	rows     []redirectRow
}

// ReadWordPressRedirects accepts the plain/exact paths exported by the two
// redirect managers. A source origin is needed only for absolute URLs.
func ReadWordPressRedirects(input io.Reader, provider string, origin *url.URL) (*WordPressRedirectPlan, error) {
	if provider != "yoast" && provider != "rank-math" {
		return nil, errors.New("redirect provider must be yoast or rank-math")
	}
	limited := &io.LimitedReader{R: input, N: maxRedirectCSVBytes + 1}
	reader := csv.NewReader(limited)
	reader.ReuseRecord = true
	header, err := reader.Read()
	if err != nil {
		return nil, errors.New("could not read redirect CSV header")
	}
	columns := make(map[string]int, len(header))
	for i, key := range header {
		if i == 0 {
			key = strings.TrimPrefix(key, "\ufeff")
		}
		if _, repeated := columns[key]; key == "" || repeated || !utf8.ValidString(key) {
			return nil, errors.New("redirect CSV contains an invalid or duplicate column")
		}
		columns[key] = i
	}
	required := []string{"source", "destination"}
	if provider == "yoast" {
		required = []string{"Origin", "Target", "Type", "Format"}
	}
	for _, key := range required {
		if _, ok := columns[key]; !ok {
			return nil, fmt.Errorf("missing redirect CSV column %q", key)
		}
	}
	plan := &WordPressRedirectPlan{provider: provider}
	for {
		fields, err := reader.Read()
		if limited.N == 0 {
			return nil, errors.New("redirect CSV exceeds 32 MiB")
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || len(plan.rows) >= maxItems {
			return nil, fmt.Errorf("invalid or oversized redirect CSV at record %d", len(plan.rows)+2)
		}
		for _, field := range fields {
			if !utf8.ValidString(field) {
				return nil, fmt.Errorf("invalid UTF-8 at redirect CSV record %d", len(plan.rows)+2)
			}
		}
		value := func(key string) string {
			if i, ok := columns[key]; ok {
				return fields[i]
			}
			return ""
		}
		plan.rows = append(plan.rows, parseRedirectRow(provider, value, origin))
	}
	plan.resolveChains()
	return plan, nil
}

func parseRedirectRow(provider string, value func(string) string, origin *url.URL) redirectRow {
	source, target, code := value("Origin"), value("Target"), value("Type")
	var row redirectRow
	if provider == "rank-math" {
		if value("status") == "inactive" {
			row.inactive = true
			return row
		}
		source, target, code = value("source"), value("destination"), value("type")
		if code == "" {
			code = "301"
		}
		switch {
		case value("status") != "" && value("status") != "active":
			row.issue = "unsupported_rule_state"
		case value("matching") != "" && value("matching") != "exact", value("ignore") != "":
			row.issue = "unsupported_matching"
		case target == "DELETE":
			row.issue = "source_requests_deletion"
		}
	} else if value("Format") != "plain" {
		row.issue = "unsupported_matching"
	}
	// Only keep normalized local paths in memory and in reconciliation output.
	// An exact source with an unsupported action still occupies that source.
	row.source = localRedirectPath(source, provider, origin, storage.NormalizeArticleRedirectPath)
	if row.issue != "" {
		return row
	}
	row.status, _ = strconv.Atoi(code)
	row.target = localRedirectPath(target, provider, origin, storage.NormalizeWordPressRedirectTarget)
	switch {
	case row.source == "":
		row.issue = "invalid_or_nonlocal_source"
	case !storage.ValidArticleRedirectStatus(row.status) || strconv.Itoa(row.status) != code:
		row.issue = "unsupported_http_status"
	case row.target == "":
		row.issue = "invalid_or_nonlocal_destination"
	}
	return row
}

func localRedirectPath(raw, provider string, origin *url.URL, normalize func(string) (string, error)) string {
	if raw == "" || len(raw) > 4096 || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "?#\\") || strings.HasPrefix(raw, "//") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return ""
	}
	p := u.EscapedPath()
	if u.IsAbs() {
		if origin == nil || (u.Scheme != "https" && u.Scheme != "http") ||
			!strings.EqualFold(u.Scheme, origin.Scheme) || !strings.EqualFold(u.Hostname(), origin.Hostname()) ||
			strings.HasSuffix(u.Host, ":") || redirectOriginPort(u) != redirectOriginPort(origin) {
			return ""
		}
		if p == "" {
			p = "/"
		}
	} else if !strings.HasPrefix(p, "/") && provider == "rank-math" {
		p = "/" + p
	}
	path, _ := normalize(p)
	return path
}

func redirectOriginPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// Flatten a chain only through permanent redirects. Bypassing a temporary
// intermediate rule would make a permanent first hop outlive its destination.
// Each row is visited once even for long chains with a shared tail.
func (p *WordPressRedirectPlan) resolveChains() {
	sources := make(map[string]int, len(p.rows))
	for i := range p.rows {
		r := &p.rows[i]
		if r.inactive || r.source == "" {
			continue
		}
		if earlier, ok := sources[r.source]; ok {
			p.rows[earlier].issue, r.issue = "duplicate_source", "duplicate_source"
		} else {
			sources[r.source] = i
		}
	}
	// 0 = unseen, 1 = on the current path, 2 = settled.
	state := make([]uint8, len(p.rows))
	var path []int
	for i := range p.rows {
		if state[i] != 0 || p.rows[i].inactive || p.rows[i].issue != "" {
			continue
		}
		path = path[:0]
		for j := i; ; {
			if state[j] == 1 {
				p.rows[j].issue = "redirect_cycle"
				break
			}
			if state[j] == 2 || p.rows[j].issue != "" {
				break
			}
			state[j] = 1
			path = append(path, j)
			next, ok := sources[p.rows[j].target]
			if !ok {
				break
			}
			j = next
		}
		for k := len(path) - 1; k >= 0; k-- {
			r := &p.rows[path[k]]
			if next, ok := sources[r.target]; ok && r.issue == "" {
				target := p.rows[next]
				switch {
				case target.issue == "redirect_cycle":
					r.issue = "redirect_cycle"
				case target.issue != "":
					r.issue = "unresolved_chain"
				case target.status == 302 || target.status == 307:
					r.issue = "temporary_intermediate"
				default:
					r.target = target.target
				}
			}
			state[path[k]] = 2
		}
	}
}

type RedirectCSVDetail struct {
	Record        int        `json:"record"`
	Outcome       string     `json:"outcome"`
	Reason        string     `json:"reason,omitempty"`
	Source        string     `json:"source,omitempty"`
	Destination   string     `json:"destination,omitempty"`
	Status        int        `json:"status,omitempty"`
	DestinationID *uuid.UUID `json:"destination_content_id,omitempty"`
}

type RedirectCSVReport struct {
	Provider       string              `json:"provider"`
	Records        int                 `json:"records"`
	Processed      int                 `json:"processed"`
	Outcomes       map[string]int      `json:"outcomes"`
	Reasons        map[string]int      `json:"reasons"`
	Details        []RedirectCSVDetail `json:"details"`
	OmittedDetails int                 `json:"omitted_details,omitempty"`
	Complete       bool                `json:"complete"`
}

type RedirectTarget interface {
	ResolvePublic(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublishedItem, bool, error)
	ContentStatus(context.Context, uuid.UUID, uuid.UUID) (storage.ContentStatus, error)
	ImportArticleRedirect(context.Context, storage.PublicationChange, uuid.UUID, string, int, string) (int64, error)
}

type RedirectCSVOptions struct {
	SiteID, HostID, ActorID uuid.UUID
	// Destinations maps normalized source destination paths to published
	// article identities when the cutover also changes the canonical path.
	Destinations map[string]uuid.UUID
}

// Reconcile previews when target is nil. Otherwise each accepted redirect and
// its audit entry commit together. A retry cannot overwrite an editor's rule.
func (p *WordPressRedirectPlan) Reconcile(ctx context.Context, target RedirectTarget, opts RedirectCSVOptions) (report RedirectCSVReport, err error) {
	report = RedirectCSVReport{Provider: p.provider, Records: len(p.rows), Outcomes: map[string]int{}, Reasons: map[string]int{}, Details: []RedirectCSVDetail{}}
	if target != nil && (opts.SiteID == uuid.Nil || opts.ActorID == uuid.Nil || opts.HostID == uuid.Nil) {
		return report, errors.New("applying redirects requires site, host and actor IDs")
	}
	// Keep early review items even when thousands of successful rows precede them.
	var ordinary []RedirectCSVDetail
	defer func() {
		report.Details = append(report.Details, ordinary[:min(len(ordinary), maxReportDetails-len(report.Details))]...)
		report.OmittedDetails = report.Processed - len(report.Details)
	}()
	writer := redirectCSVWriter{target: target, opts: opts, paths: make(map[string]uuid.UUID), versions: make(map[uuid.UUID]int64)}
	for i, row := range p.rows {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		d := RedirectCSVDetail{Record: i + 2, Outcome: "ready", Reason: row.issue, Source: row.source, Destination: row.target, Status: row.status}
		if id, mapped := opts.Destinations[row.target]; mapped {
			d.DestinationID = &id
		}
		switch {
		case row.issue != "":
			d.Outcome = "review"
		case row.inactive:
			d.Outcome = "inactive"
		case target != nil:
			var err error
			d.Outcome, d.Reason, err = writer.apply(ctx, row)
			if err != nil {
				return report, fmt.Errorf("apply redirect CSV record %d: %w", i+2, err)
			}
		}
		report.Outcomes[d.Outcome]++
		report.Processed++
		if d.Reason != "" {
			report.Reasons[d.Reason]++
			if len(report.Details) < maxReportDetails {
				report.Details = append(report.Details, d)
			}
		} else if len(ordinary) < maxReportDetails {
			ordinary = append(ordinary, d)
		}
	}
	report.Complete = true
	if report.Outcomes["review"] > 0 {
		return report, ErrUnreconciled
	}
	return report, nil
}

// Many historical paths often converge on one live article. Cache its identity
// and last observed version within this run. Each write still rechecks the
// canonical, eligibility and version under the article lock.
type redirectCSVWriter struct {
	target   RedirectTarget
	opts     RedirectCSVOptions
	paths    map[string]uuid.UUID
	versions map[uuid.UUID]int64
}

func (w *redirectCSVWriter) apply(ctx context.Context, row redirectRow) (string, string, error) {
	id := w.opts.Destinations[row.target]
	expectedCanonical := ""
	if id == uuid.Nil {
		expectedCanonical = row.target
		id = w.paths[row.target]
		if id == uuid.Nil {
			p, alias, err := w.target.ResolvePublic(ctx, w.opts.SiteID, w.opts.HostID, row.target)
			if errors.Is(err, storage.ErrNotFound) || err == nil && alias {
				return "review", "destination_requires_mapping", nil
			}
			if err != nil {
				return "", "", err
			}
			id = p.ContentID
			w.paths[row.target] = id
		}
	}
	before := w.versions[id]
	if before == 0 {
		current, err := w.target.ContentStatus(ctx, w.opts.SiteID, id)
		if errors.Is(err, storage.ErrNotFound) {
			return "review", "destination_unavailable", nil
		}
		if err != nil {
			return "", "", err
		}
		before = current.Version
	}
	change := storage.PublicationChange{SiteID: w.opts.SiteID, ContentID: id, ActorID: w.opts.ActorID, ExpectedVersion: before}
	version, err := w.target.ImportArticleRedirect(ctx, change, w.opts.HostID, row.source, row.status, expectedCanonical)
	if err == nil {
		w.versions[id] = version
	} else {
		delete(w.versions, id)
		delete(w.paths, row.target)
	}
	switch {
	case errors.Is(err, storage.ErrArticleRedirectRemoved):
		return "review", "removed_by_publisher", nil
	case errors.Is(err, storage.ErrConflict):
		return "review", "route_or_version_conflict", nil
	case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrInvalid):
		return "review", "destination_or_route_unavailable", nil
	case err != nil:
		return "", "", err
	case version == before:
		return "unchanged", "", nil
	default:
		return "created", "", nil
	}
}
