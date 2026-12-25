package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RCooLeR/kit/searchconsole"
	"github.com/google/uuid"
	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/origin"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type searchConsoleRow struct {
	Query       string  `json:"query"`
	Clicks      float64 `json:"clicks"`
	Impressions float64 `json:"impressions"`
	CTR         float64 `json:"ctr"`
	Position    float64 `json:"position"`
}

type searchConsoleReport struct {
	ContentID uuid.UUID          `json:"content_id"`
	Property  string             `json:"property"`
	Page      string             `json:"page"`
	StartDate string             `json:"start_date"`
	EndDate   string             `json:"end_date"`
	Queries   []searchConsoleRow `json:"queries"`
}

func searchConsoleCommand(output io.Writer, transport http.RoundTripper) *cli.Command {
	return &cli.Command{Name: "search-console", Usage: "Read top Google Search queries for a published article",
		Flags: []cli.Flag{installedSiteFlag(), publicationHostFlag(),
			&cli.StringFlag{Name: "public-origin", Required: true, Sources: cli.EnvVars("PRESSPROUT_PUBLIC_ORIGIN"), Usage: "Public origin of the Google URL-prefix property"},
			&cli.StringFlag{Name: "path", Required: true, Usage: "Public article path on this host"},
			&cli.StringFlag{Name: "start-date", Required: true, Usage: "First day (YYYY-MM-DD, Pacific time)"},
			&cli.StringFlag{Name: "end-date", Required: true, Usage: "Last day (YYYY-MM-DD, inclusive)"},
			&cli.IntFlag{Name: "limit", Value: 25, Usage: "Maximum top queries, from 1 to 1000"},
			&cli.StringFlag{Name: "token-file", Required: true, Sources: cli.EnvVars("PRESSPROUT_SEARCH_CONSOLE_TOKEN_FILE"), Usage: "File containing a Google OAuth access token with Search Console read access"},
		}, Action: func(ctx context.Context, c *cli.Command) error {
			start, end, limit := c.String("start-date"), c.String("end-date"), c.Int("limit")
			from, startErr := time.Parse(time.DateOnly, start)
			to, endErr := time.Parse(time.DateOnly, end)
			if c.NArg() != 0 || startErr != nil || endErr != nil || to.Before(from) || limit < 1 || limit > 1000 {
				return errors.New("supply an ordered pair of calendar dates and a query limit from 1 to 1000")
			}
			public, err := origin.Parse(c.String("public-origin"))
			if err != nil {
				return err
			}
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			site, host, err := publicationIdentity(ctx, c, store)
			if err != nil {
				return err
			}
			// Resolve locally before contacting the provider. Former article
			// paths use the article's current canonical URL; drafts stay private.
			policy, err := store.AddressPolicy(ctx, site, host)
			if err != nil {
				return err
			}
			lookupPath := c.String("path")
			if resolved, ok := policy.ResolveRequest(lookupPath); ok && resolved.InsidePath != "" {
				lookupPath = (&url.URL{Path: resolved.InsidePath}).EscapedPath()
			}
			item, _, err := store.ResolvePublic(ctx, site, host, lookupPath)
			if err != nil {
				return err
			}
			report, err := newSearchConsoleReportWithPolicy(public, policy, item, start, end)
			if err != nil {
				return err
			}
			raw, err := readBoundedTextFile(c.String("token-file"), 16<<10)
			if err != nil {
				return errors.New("unable to read the Search Console token file")
			}
			token := strings.TrimSpace(raw)
			if token == "" || strings.ContainsFunc(token, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
				return errors.New("Search Console requires a single OAuth access token")
			}
			if err := readSearchConsoleQueries(ctx, transport, token, limit, &report); err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(report)
		}}
}

func newSearchConsoleReport(public url.URL, item storage.PublishedItem, start, end string) (searchConsoleReport, error) {
	return newSearchConsoleReportWithPolicy(public, address.Policy{}, item, start, end)
}

func newSearchConsoleReportWithPolicy(public url.URL, policy address.Policy, item storage.PublishedItem, start, end string) (searchConsoleReport, error) {
	page, ok := seo.PublicURL(public, policy, item.Path)
	if !ok {
		return searchConsoleReport{}, errors.New("article has no valid canonical URL")
	}
	return searchConsoleReport{ContentID: item.ContentID, Property: public.String() + "/", Page: page.String(), StartDate: start, EndDate: end}, nil
}

func readSearchConsoleQueries(ctx context.Context, transport http.RoundTripper, token string, limit int, report *searchConsoleReport) error {
	client, err := searchconsole.New(searchconsole.Options{AccessToken: token, Timeout: 20 * time.Second, Transport: transport})
	if err != nil {
		return err
	}
	rows, err := client.QueryPage(ctx, searchconsole.PageQuery{
		Property: report.Property, Page: report.Page, StartDate: report.StartDate, EndDate: report.EndDate, Limit: limit,
	})
	if err != nil {
		return err
	}
	queries := make([]searchConsoleRow, 0, len(rows))
	for _, row := range rows {
		queries = append(queries, searchConsoleRow{row.Query, row.Clicks, row.Impressions, row.CTR, row.Position})
	}
	report.Queries = queries
	return nil
}
