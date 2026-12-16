package analyticsservice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	jsonv1 "encoding/json"
	json "encoding/json/v2"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

const MaxExportBytes = 16 << 20
const MaxExportRows = storage.AnalyticsExportMaxRows
const MaxExportPageRows = 100
const MaxExportPageBytes = 64 << 10
const MaxExportCursorBytes = 512

type ExportFile struct {
	*os.File
	Name    string
	Size    int64
	Release storage.OperationRelease
}

func (f *ExportFile) Close() error {
	name := f.File.Name()
	err := f.File.Close()
	removeErr := os.Remove(name)
	if err != nil {
		return err
	}
	return removeErr
}

func csvText(value string) string {
	if value != "" && strings.ContainsRune("=+-@\t\r", rune(value[0])) {
		return "'" + value
	}
	return value
}

// exportRows is the single native CSV row contract shared by file transfer and
// structured MCP pages. Text cells include the native spreadsheet escaping.
func (s Service) exportRows(ctx context.Context, site uuid.UUID, report string, p period, today int64, emit func([]string) error) error {
	number := func(n int64) string { return strconv.FormatInt(n, 10) }
	switch report {
	case "days":
		if err := emit([]string{"date", "views", "listing_views", "entrances", "views_from_other_sites", "views_from_search_engines", "views_from_social_networks", "direct_views", "internal_views", "searches", "searches_without_results", "bot_requests_filtered", "not_found"}); err != nil {
			return err
		}
		days, _, err := s.days(ctx, site, p, today)
		if err != nil {
			return err
		}
		for _, day := range days {
			missing := ""
			if !day.NotFoundExpired {
				missing = number(day.NotFound)
			}
			if err := emit([]string{day.Date, number(day.Views), number(day.ListingViews), number(day.Entrances), number(day.ReferredViews), number(day.SearchViews), number(day.SocialViews), number(day.DirectViews), number(day.InternalViews), number(day.Searches), number(day.EmptySearches), number(day.BotRequests), missing}); err != nil {
				return err
			}
		}
		return nil
	case "articles":
		if err := emit([]string{"date", "content_id", "locale", "title", "path", "views"}); err != nil {
			return err
		}
		return s.Store.VisitAnalyticsArticleDaysBounded(ctx, site, p.from, p.to, MaxExportRows+1, func(row storage.AnalyticsArticleDayRow) error {
			return emit([]string{date(row.Day), row.ContentID.String(), row.Locale, csvText(row.Title), csvText(row.Path), number(row.Views)})
		})
	case "listings":
		if err := emit([]string{"date", "listing", "reference", "locale", "views"}); err != nil {
			return err
		}
		return s.Store.VisitAnalyticsListingDaysBounded(ctx, site, p.from, p.to, MaxExportRows+1, func(row storage.AnalyticsListingDayRow) error {
			return emit([]string{date(row.Day), row.Kind, csvText(row.Ref), row.Locale, number(row.Views)})
		})
	case "referrers":
		if err := emit([]string{"date", "referrer_host", "category", "views"}); err != nil {
			return err
		}
		return s.Store.VisitAnalyticsReferrerDaysBounded(ctx, site, p.from, p.to, MaxExportRows+1, func(row storage.AnalyticsReferrerDayRow) error {
			return emit([]string{date(row.Day), row.Host, analytics.ReferrerCategory(row.Host), number(row.Views)})
		})
	case "searches":
		if err := emit([]string{"locale", "term", "searches", "searches_without_results"}); err != nil {
			return err
		}
		p = p.searchTerms(today)
		if p.from > p.to {
			return nil
		}
		return s.Store.VisitAnalyticsSearchesBounded(ctx, site, p.from, p.to, MaxExportRows+1, func(row storage.AnalyticsSearchCount) error {
			return emit([]string{row.Locale, csvText(row.Term), number(row.Searches), number(row.Empty)})
		})
	default:
		return ErrReport
	}
}

func (s Service) exportSelection(ctx context.Context, site uuid.UUID, q Query) (string, period, int64, error) {
	p, today, err := s.dateRange(ctx, site, q)
	if err != nil {
		return "", p, today, err
	}
	report := q.Report
	if report == "" {
		report = "days"
	}
	switch report {
	case "days", "articles", "listings", "referrers", "searches":
		return report, p, today, nil
	}
	return "", p, today, ErrReport
}

func (s Service) ExportCSV(ctx context.Context, a storage.OperationAuthority, q Query) (_ *ExportFile, err error) {
	release, err := s.Store.PrepareSiteOperation(ctx, a, "exportAnalytics")
	if err != nil {
		return nil, err
	}
	report, p, today, err := s.exportSelection(ctx, a.SiteID, q)
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp("", "pressprout-analytics-*.csv")
	if err != nil {
		return nil, err
	}
	out := &ExportFile{File: file, Release: release, Name: "pressprout-analytics-" + report + "-" + date(p.from) + "-" + date(p.to) + ".csv"}
	defer func() {
		if err != nil {
			_ = out.Close()
		}
	}()
	bounded := &boundedWriter{Writer: file, Remaining: MaxExportBytes}
	w := csv.NewWriter(bounded)
	w.UseCRLF = true
	count := -1
	err = s.exportRows(ctx, a.SiteID, report, p, today, func(row []string) error {
		count++
		if count > MaxExportRows {
			return ErrExportLimit
		}
		return w.Write(row)
	})
	w.Flush()
	if err == nil {
		err = w.Error()
	}
	if err != nil {
		return nil, err
	}
	out.Size = MaxExportBytes - bounded.Remaining
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err = s.Store.FenceOperationRelease(ctx, release); err != nil {
		return nil, err
	}
	return out, nil
}

type exportCursor struct {
	Version int       `json:"version"`
	SiteID  uuid.UUID `json:"site_id"`
	Report  string    `json:"report"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	Offset  int       `json:"offset"`
}

func decodeExportCursor(cursor string, site uuid.UUID, version int) (exportCursor, error) {
	if len(cursor) > MaxExportCursorBytes {
		return exportCursor{}, ErrExportLimit
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil {
		return exportCursor{}, ErrExportLimit
	}
	var c *exportCursor
	if json.Unmarshal(raw, &c, json.RejectUnknownMembers(true)) != nil || c == nil || c.Version != version || c.SiteID != site || c.Report == "" || c.From == "" || c.To == "" || c.Offset < 1 || c.Offset > MaxExportRows {
		return exportCursor{}, ErrExportLimit
	}
	var fields map[string]jsonv1.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return exportCursor{}, ErrExportLimit
	}
	for _, name := range []string{"version", "site_id", "report", "from", "to", "offset"} {
		value, ok := fields[name]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return exportCursor{}, ErrExportLimit
		}
	}
	return *c, nil
}

type ExportPage struct {
	Report        string     `json:"report"`
	From          string     `json:"from"`
	To            string     `json:"to"`
	Columns       []string   `json:"columns"`
	Rows          [][]string `json:"rows"`
	TotalRows     int        `json:"total_rows"`
	TotalCSVBytes int64      `json:"total_csv_bytes"`
	Next          string     `json:"next,omitempty"`
}

// ExportRows pages the same ordered/escaped cells as CSV. Each call re-reads live
// counters and checks the entire native transfer ceiling; it is not a snapshot.
func (s Service) ExportRows(ctx context.Context, a storage.OperationAuthority, q Query, cursor string, limit int) (Result[ExportPage], error) {
	return prepare(ctx, s, a, "exportAnalytics", func() (ExportPage, error) {
		definition, _ := machineops.Lookup("exportAnalytics")
		offset := 0
		if limit < 1 || limit > MaxExportPageRows {
			return ExportPage{}, ErrExportLimit
		}
		if cursor != "" {
			if len(cursor) > MaxExportCursorBytes || q != (Query{}) {
				return ExportPage{}, ErrExportLimit
			}
			c, err := decodeExportCursor(cursor, a.SiteID, definition.SemanticVersion)
			if err != nil {
				return ExportPage{}, ErrExportLimit
			}
			q = Query{Report: c.Report, From: c.From, To: c.To}
			offset = c.Offset
		}
		report, p, today, err := s.exportSelection(ctx, a.SiteID, q)
		if err != nil {
			return ExportPage{}, err
		}
		out := ExportPage{Report: report, From: date(p.from), To: date(p.to), Rows: [][]string{}}
		bounded := &boundedWriter{Writer: io.Discard, Remaining: MaxExportBytes}
		w := csv.NewWriter(bounded)
		w.UseCRLF = true
		index := -1
		pageBytes := 0
		pageFull := false
		err = s.exportRows(ctx, a.SiteID, report, p, today, func(row []string) error {
			index++
			if index > MaxExportRows {
				return ErrExportLimit
			}
			if err := w.Write(row); err != nil {
				return err
			}
			if index == 0 {
				out.Columns = row
				return nil
			}
			if index > offset && !pageFull {
				encoded, err := json.Marshal(row)
				if err != nil {
					return err
				}
				if len(encoded) > MaxExportPageBytes {
					return ErrExportLimit
				}
				if len(out.Rows) >= limit || pageBytes+len(encoded)+1 > MaxExportPageBytes {
					pageFull = true
				} else {
					out.Rows = append(out.Rows, row)
					pageBytes += len(encoded) + 1
				}
			}
			return nil
		})
		w.Flush()
		if err == nil {
			err = w.Error()
		}
		if err != nil {
			return ExportPage{}, err
		}
		out.TotalRows = index
		out.TotalCSVBytes = MaxExportBytes - bounded.Remaining
		if offset > index {
			return ExportPage{}, ErrExportLimit
		}
		if next := offset + len(out.Rows); next < index {
			raw, err := json.Marshal(exportCursor{definition.SemanticVersion, a.SiteID, report, out.From, out.To, next})
			if err != nil {
				return ExportPage{}, err
			}
			out.Next = base64.RawURLEncoding.EncodeToString(raw)
		}
		return out, nil
	})
}
