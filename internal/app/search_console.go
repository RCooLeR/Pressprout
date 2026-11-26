package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"
	"pressprout/internal/origin"
	"pressprout/internal/seo"
	"pressprout/internal/storage"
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
			item, _, err := store.ResolvePublic(ctx, site, host, c.String("path"))
			if err != nil {
				return err
			}
			report, err := newSearchConsoleReport(public, item, start, end)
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
	page, ok := seo.AbsoluteURL(public, item.Path)
	if !ok {
		return searchConsoleReport{}, errors.New("article has no valid canonical URL")
	}
	return searchConsoleReport{ContentID: item.ContentID, Property: public.String() + "/", Page: page.String(), StartDate: start, EndDate: end}, nil
}

func readSearchConsoleQueries(ctx context.Context, transport http.RoundTripper, token string, limit int, report *searchConsoleReport) error {
	// A URL-prefix property plus an exact canonical-page filter keeps the
	// report within one publication, including on multilingual sites.
	pageFilter := []map[string]string{{"dimension": "page", "operator": "equals", "expression": report.Page}}
	params := map[string]any{
		"startDate": report.StartDate, "endDate": report.EndDate, "dimensions": []string{"query"},
		"rowLimit": limit, "type": "web", "dataState": "final", "aggregationType": "byPage",
		"dimensionFilterGroups": []map[string]any{{"filters": pageFilter}},
	}
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	endpoint := "https://www.googleapis.com/webmasters/v3/sites/" + url.QueryEscape(report.Property) + "/searchAnalytics/query"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not reach Google Search Console")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Google Search Console returned HTTP %d", resp.StatusCode)
	}
	const maxResponse = 16 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return errors.New("unable to read the Search Console report")
	}
	var result struct {
		Aggregation string `json:"responseAggregationType"`
		Rows        []struct {
			Keys                               []string `json:"keys"`
			Clicks, Impressions, CTR, Position *float64
		} `json:"rows"`
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Rows) > limit || result.Aggregation != "byPage" {
		return errors.New("invalid page report from Google Search Console")
	}
	queries := make([]searchConsoleRow, 0, len(result.Rows))
	for _, row := range result.Rows {
		if len(row.Keys) != 1 || row.Keys[0] == "" || row.Clicks == nil || row.Impressions == nil || row.CTR == nil || row.Position == nil ||
			*row.Clicks < 0 || *row.Impressions < 0 || *row.CTR < 0 || *row.CTR > 1 || *row.Position < 0 {
			return errors.New("invalid query metrics from Google Search Console")
		}
		queries = append(queries, searchConsoleRow{row.Keys[0], *row.Clicks, *row.Impressions, *row.CTR, *row.Position})
	}
	report.Queries = queries
	return nil
}
