package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type urlExpectation struct {
	ID          string    `json:"id"`
	Path        string    `json:"path"`
	Status      int       `json:"status"`
	RedirectTo  string    `json:"redirect_to,omitempty"`
	FinalStatus int       `json:"final_status,omitempty"`
	Locale      string    `json:"locale,omitempty"`
	WithGrant   bool      `json:"with_download_grant,omitempty"`
	ContentID   uuid.UUID `json:"content_id,omitzero"`
}

type urlObservation struct {
	ID          string   `json:"id"`
	Status      int      `json:"status"`
	FinalStatus int      `json:"final_status"`
	RedirectTo  string   `json:"redirect_to,omitempty"`
	Locale      string   `json:"locale,omitempty"`
	Mismatches  []string `json:"mismatches,omitempty"`
}

var baselineID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func verifyURLsCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "verify-urls", Usage: "Check a saved URL baseline against the installed public site",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")},
			&cli.StringFlag{Name: "host-id", Required: true, Sources: cli.EnvVars("PRESSPROUT_HOST_ID")},
			&cli.StringFlag{Name: "public-origin", Required: true, Sources: cli.EnvVars("PRESSPROUT_PUBLIC_ORIGIN")},
			&cli.StringFlag{Name: "baseline", Required: true, Usage: "JSON array of expected public routes"},
			&cli.StringFlag{Name: "download-token-file", Usage: "Private token file produced by download grant"},
			&cli.StringFlag{Name: "record-quality-as", Usage: "Site account UUID for recording mismatches in the editorial quality queue"},
			&cli.StringFlag{Name: "baseline-id", Usage: "Stable baseline name used with --record-quality-as"},
			&cli.StringFlag{Name: "theme-dir", Usage: "Trusted local theme used to serve the site", Sources: cli.EnvVars("PRESSPROUT_THEME_DIR")},
			&cli.StringFlag{Name: "wordpress-feed-source", Sources: cli.EnvVars("PRESSPROUT_WORDPRESS_FEED_SOURCE")},
			wordPressEventFeedSourceFlag(), wordPressEventFeedBaseFlag(),
			newsPublicationFlag(),
			&cli.StringFlag{Name: "wordpress-feed-base", Sources: cli.EnvVars("PRESSPROUT_WORDPRESS_FEED_BASE")},
			themesDirFlag(), privateFilesDirFlag(),
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("verify-urls accepts named flags only")
			}
			site, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			host, err := scheduleUUID(c, "host-id")
			if err != nil {
				return err
			}
			origin, err := httpserver.ParseOrigin(c.String("public-origin"))
			if err != nil {
				return err
			}
			raw, err := readBoundedTextFile(c.String("baseline"), 1<<20)
			if err != nil {
				return errors.New("cannot read URL baseline within 1 MiB")
			}
			var entries []urlExpectation
			if err = jsonv2.Unmarshal([]byte(raw), &entries, jsonv2.RejectUnknownMembers(true)); err != nil {
				return errors.New("expected a JSON array of URL checks with recognized fields")
			}
			token := ""
			if path := c.String("download-token-file"); path != "" {
				raw, readErr := readBoundedTextFile(path, 128)
				token = strings.TrimSpace(raw)
				decoded, decodeErr := base64.RawURLEncoding.Strict().DecodeString(token)
				if readErr != nil || decodeErr != nil || len(decoded) != 32 {
					return errors.New("invalid download token file")
				}
			}
			if err := validateURLBaseline(entries, token != ""); err != nil {
				return err
			}
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			actor, baseline := uuid.Nil, c.String("baseline-id")
			versions := make(map[uuid.UUID]storage.ContentStatus)
			if c.IsSet("record-quality-as") || c.IsSet("baseline-id") {
				actor, err = scheduleUUID(c, "record-quality-as")
				if err != nil || !baselineID.MatchString(baseline) {
					return errors.New("recording findings requires a stable baseline-id and a site account UUID")
				}
				scope, err := store.QualitySweepScope(ctx, site, actor)
				if err != nil {
					return err
				}
				// Resolve scopes and item versions before probing. Publication or
				// access changes between observation and recording must not silently
				// overwrite the result for a newer edition.
				for _, entry := range entries {
					if entry.ContentID == uuid.Nil {
						return fmt.Errorf("recorded check %s needs its editorial content_id", entry.ID)
					}
					if _, known := versions[entry.ContentID]; known {
						continue
					}
					if scope.ContentID != uuid.Nil && scope.ContentID != entry.ContentID {
						return storage.ErrQualityForbidden
					}
					item, err := store.ContentStatus(ctx, site, entry.ContentID)
					if err != nil || item.Trashed || (scope.Locale != "" && scope.Locale != item.Locale) {
						return errors.New("an editorial target is unavailable to the recording account")
					}
					versions[entry.ContentID] = item
				}
			}
			handler, err := newSiteHandler(ctx, site, host, store, commandRegistry(c), siteConfig{pages: commandPages(c), public: origin.String(), themeDir: c.String("theme-dir"),
				themesDir: c.String("themes-dir"), privateFiles: c.String("private-files-dir"),
				wordpressFeedSource: c.String("wordpress-feed-source"), wordpressFeedBase: c.String("wordpress-feed-base"),
				wordpressEventFeedSource: c.String("wordpress-event-feed-source"), wordpressEventFeedBase: c.String("wordpress-event-feed-base"),
				newsPublicationName: c.String("news-publication-name")})
			if err != nil {
				return err
			}
			failed := 0
			checks := make([]urlObservation, 0, len(entries))
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				check := observeURL(ctx, handler, origin, entry, token)
				checks = append(checks, check)
				if len(check.Mismatches) > 0 {
					failed++
				}
			}
			var recording *urlQualityRecording
			if actor != uuid.Nil {
				recording = &urlQualityRecording{}
				err = recording.record(ctx, store.ReconcileContentQuality, site, host, actor, baseline, versions, entries, checks)
			}
			return writeURLReport(output, checks, failed, recording, err)
		},
	}
}

type urlQualityRecording struct {
	CompletedBatches int       `json:"completed_batches"`
	StoppedAt        uuid.UUID `json:"stopped_at_content_id,omitzero"`
}

func writeURLReport(output io.Writer, checks []urlObservation, failed int, recording *urlQualityRecording, recordErr error) error {
	err := json.NewEncoder(output).Encode(struct {
		Checks    []urlObservation     `json:"checks"`
		Failed    int                  `json:"failed"`
		Recording *urlQualityRecording `json:"recording,omitempty"`
	}{checks, failed, recording})
	if recordErr != nil || err != nil {
		return errors.Join(recordErr, err)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d URL checks failed", failed, len(checks))
	}
	return nil
}

func (r *urlQualityRecording) record(ctx context.Context, reconcile func(context.Context, storage.QualityCheck) (storage.QualityCheckResult, error),
	site, host, actor uuid.UUID, baseline string, versions map[uuid.UUID]storage.ContentStatus, entries []urlExpectation, checks []urlObservation) error {
	groups := make(map[uuid.UUID][]int)
	var order []uuid.UUID
	for index, entry := range entries {
		if len(groups[entry.ContentID]) == 0 {
			order = append(order, entry.ContentID)
		}
		groups[entry.ContentID] = append(groups[entry.ContentID], index)
	}
	for _, id := range order {
		item := versions[id]
		for chunk := range slices.Chunk(groups[id], 200) {
			request := storage.QualityCheck{SiteID: site, ActorID: actor, ContentID: id, Revision: item.DraftRevision,
				ExpectedVersion: item.Version, CompleteRules: []string{"url_baseline"}}
			for _, index := range chunk {
				entry := entries[index]
				key := host.String() + "/" + baseline + "/" + entry.ID
				request.ObservedURLs = append(request.ObservedURLs, key)
				if len(checks[index].Mismatches) != 0 {
					// The stable operator label connects this finding to the report.
					// Identifiers of protected downloads never enter the general queue.
					request.Findings = append(request.Findings, storage.QualityCandidate{Rule: "url_baseline", Occurrence: key})
				}
			}
			if _, err := reconcile(ctx, request); err != nil {
				r.StoppedAt = id
				return fmt.Errorf("record URL findings for %s: %w", id, err)
			}
			r.CompletedBatches++
		}
	}
	return nil
}

// Baselines contain route paths, never fully qualified addresses or signed
// query strings. This also makes a receipt safe to retain for private routes.
func baselinePath(raw string) (*url.URL, bool) {
	if len(raw) > 2048 || !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "?#") {
		return nil, false
	}
	path, err := url.ParseRequestURI(raw)
	if err != nil || path.Host != "" || path.Scheme != "" || strings.HasPrefix(path.Path, "//") ||
		strings.Contains(path.Path, "\\") || strings.IndexFunc(path.Path, unicode.IsControl) >= 0 {
		return nil, false
	}
	for segment := range strings.SplitSeq(path.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, false
		}
	}
	return path, true
}

func isBaselineRedirect(code int) bool {
	return code == 301 || code == 302 || code == 303 || code == 307 || code == 308
}

func validateURLBaseline(entries []urlExpectation, hasGrant bool) error {
	if len(entries) == 0 || len(entries) > 4096 {
		return errors.New("supply between 1 and 4096 URL checks")
	}
	seen := make(map[string]bool, len(entries))
	for i, entry := range entries {
		path, ok := baselinePath(entry.Path)
		if !ok || !baselineID.MatchString(entry.ID) || seen[entry.ID] || entry.Status < 200 || entry.Status > 599 ||
			(entry.FinalStatus != 0 && (entry.FinalStatus < 200 || entry.FinalStatus > 599)) {
			return fmt.Errorf("invalid or duplicate URL check at position %d", i+1)
		}
		seen[entry.ID] = true
		if entry.RedirectTo != "" {
			if _, ok := baselinePath(entry.RedirectTo); !ok || !isBaselineRedirect(entry.Status) {
				return fmt.Errorf("invalid expected redirect for check %s", entry.ID)
			}
		}
		if entry.Locale != "" {
			if canonical, err := storage.CanonicalLocale(entry.Locale); err != nil || canonical != entry.Locale {
				return fmt.Errorf("expected a canonical locale for check %s", entry.ID)
			}
		}
		if entry.WithGrant {
			suffix, found := strings.CutPrefix(path.Path, downloads.PathPrefix)
			id, err := uuid.Parse(suffix)
			if !hasGrant || !found || err != nil || id == uuid.Nil || suffix != id.String() || path.Path != path.EscapedPath() {
				return fmt.Errorf("check %s needs a download grant path and token file", entry.ID)
			}
		}
	}
	return nil
}

// Dispatch HEAD through the installed HTTP handler. This observes the real
// theme, redirects and download entitlement without fetching remote sites.
// Only the first request for an explicitly selected download receives a bearer.
func observeURL(ctx context.Context, handler http.Handler, origin *url.URL, entry urlExpectation, token string) urlObservation {
	result := urlObservation{ID: entry.ID}
	path, _ := baselinePath(entry.Path) // All entries are validated before the first request.
	current := origin.ResolveReference(path)
	seen := map[string]bool{}
	for hop := 0; ; hop++ {
		key := current.EscapedPath()
		if hop > 8 || seen[key] {
			result.Mismatches = append(result.Mismatches, "redirect_loop_or_limit")
			break
		}
		seen[key] = true
		req := httptest.NewRequestWithContext(ctx, http.MethodHead, current.String(), nil)
		if hop == 0 && entry.WithGrant {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		response.Body = nil // Discard bodies even if a custom handler writes one on HEAD.
		handler.ServeHTTP(response, req)
		if hop == 0 {
			result.Status = response.Code
		}
		result.FinalStatus = response.Code
		result.Locale = response.Header().Get("Content-Language")
		if !isBaselineRedirect(response.Code) {
			break
		}
		location := response.Header().Get("Location")
		next, err := current.Parse(location)
		if err != nil || location == "" || next.User != nil || !strings.EqualFold(next.Host, origin.Host) ||
			next.Scheme != origin.Scheme || next.RawQuery != "" || next.ForceQuery || next.Fragment != "" {
			result.Mismatches = append(result.Mismatches, "unsupported_redirect")
			break
		}
		if _, ok := baselinePath(next.EscapedPath()); !ok {
			result.Mismatches = append(result.Mismatches, "invalid_redirect_path")
			break
		}
		if hop == 0 {
			result.RedirectTo = next.EscapedPath()
			if entry.RedirectTo != "" {
				expected, _ := baselinePath(entry.RedirectTo)
				if result.RedirectTo != expected.EscapedPath() {
					result.Mismatches = append(result.Mismatches, "redirect_to")
				}
			}
			// A misconfigured redirect can put an entire preview grant in
			// its path. Compare the destination first and redact the receipt.
			prefix, _, _ := strings.Cut(strings.TrimPrefix(strings.ToLower(next.Path), "/"), "/")
			switch prefix {
			case "download":
				result.RedirectTo = "[protected download]"
			case "preview", "admin", "api", "login":
				result.RedirectTo = "[private route]"
			}
		}
		current = next
	}
	if result.Status != entry.Status {
		result.Mismatches = append(result.Mismatches, "status")
	}
	if entry.FinalStatus != 0 && result.FinalStatus != entry.FinalStatus {
		result.Mismatches = append(result.Mismatches, "final_status")
	}
	if entry.Locale != "" && result.Locale != entry.Locale {
		result.Mismatches = append(result.Mismatches, "locale")
	}
	return result
}
