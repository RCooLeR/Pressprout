// Package analyticsservice owns native report validation and typed results for
// Desk, personal-key HTTP and delegated MCP. Reads observe live counters.
package analyticsservice

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"net/url"
	"strconv"
	"time"
)

const MaxResponseBytes = 32 << 20
const MaxTranslationItems = 1024

var ErrRange = errors.New("invalid analytics date range")
var ErrLocale = errors.New("invalid analytics locale")
var ErrReport = errors.New("invalid analytics export report")
var ErrExportLimit = errors.New("analytics export exceeds transfer limit")

type Service struct {
	Store  *storage.Store
	HostID uuid.UUID
	Now    func() time.Time
}
type Query struct {
	From         string `json:"from,omitempty"`
	To           string `json:"to,omitempty"`
	Locale       string `json:"locale,omitempty"`
	Page         int    `json:"page,omitempty"`
	PerPage      int    `json:"per_page,omitempty"`
	Sort         string `json:"sort,omitempty"`
	Report       string `json:"report,omitempty"`
	RepeatedDate bool   `json:"-"`
	FromPresent  bool   `json:"-"`
	ToPresent    bool   `json:"-"`
}

func HTTPQuery(values url.Values) Query {
	page, _ := strconv.Atoi(values.Get("page"))
	perPage, _ := strconv.Atoi(values.Get("per_page"))
	return Query{From: values.Get("from"), To: values.Get("to"), Locale: values.Get("locale"), Page: page, PerPage: perPage, Sort: values.Get("sort"), Report: values.Get("report"), RepeatedDate: len(values["from"]) > 1 || len(values["to"]) > 1, FromPresent: values.Has("from"), ToPresent: values.Has("to")}
}
func (q Query) pagination(defaultSize int) (int, int) {
	page, size := q.Page, q.PerPage
	if page < 1 || page > 100000 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = defaultSize
	}
	return page, size
}

type period struct{ from, to int64 }

func (p period) days() int64      { return p.to - p.from + 1 }
func (p period) previous() period { return period{p.from - p.days(), p.from - 1} }
func date(day int64) string       { return time.Unix(day*86400, 0).UTC().Format(time.DateOnly) }
func (s Service) today(ctx context.Context, site uuid.UUID) (int64, error) {
	location, err := s.Store.SiteLocation(ctx, site)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	return storage.SiteDay(now, location), nil
}
func (s Service) dateRange(ctx context.Context, site uuid.UUID, q Query) (period, int64, error) {
	today, err := s.today(ctx, site)
	if err != nil {
		return period{}, 0, err
	}
	p := period{today - 29, today}
	if q.RepeatedDate {
		return p, today, ErrRange
	}
	if q.To != "" || q.ToPresent {
		value, err := time.Parse(time.DateOnly, q.To)
		if err != nil {
			return p, today, ErrRange
		}
		p.to = storage.SiteDay(value, time.UTC)
	}
	p.from = p.to - 29
	if q.From != "" || q.FromPresent {
		value, err := time.Parse(time.DateOnly, q.From)
		if err != nil {
			return p, today, ErrRange
		}
		p.from = storage.SiteDay(value, time.UTC)
	}
	p.to = min(p.to, today)
	p.from = max(p.from, today-storage.AnalyticsRetentionDays+1)
	if p.from > p.to {
		return p, today, ErrRange
	}
	return p, today, nil
}

type Result[T any] struct {
	Data    T
	Release storage.OperationRelease
}

func prepare[T any](ctx context.Context, s Service, a storage.OperationAuthority, operation string, read func() (T, error)) (Result[T], error) {
	release, err := s.Store.PrepareSiteOperation(ctx, a, operation)
	if err != nil {
		return Result[T]{}, err
	}
	data, err := read()
	if err != nil {
		// An unavailable report target is also a response about private site
		// state. Recheck the issuing authority before releasing that result.
		if fenceErr := s.Store.FenceOperationRelease(ctx, release); fenceErr != nil {
			return Result[T]{}, fenceErr
		}
		return Result[T]{}, err
	}
	return Result[T]{Data: data, Release: release}, nil
}
func EncodeAndFence[T any](ctx context.Context, s Service, result Result[T]) ([]byte, error) {
	var body bytes.Buffer
	if err := json.MarshalWrite(&boundedWriter{Writer: &body, Remaining: MaxResponseBytes}, result.Data); err != nil {
		return nil, err
	}
	if err := s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}
func nonNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

type Day struct {
	Date            string `json:"date"`
	NotFoundExpired bool   `json:"not_found_expired,omitempty"`
	storage.AnalyticsTotals
	Entrances int64 `json:"entrances"`
	NotFound  int64 `json:"not_found"`
}
type Totals struct {
	storage.AnalyticsTotals
	Entrances int64 `json:"entrances"`
	NotFound  int64 `json:"not_found"`
}

func (s Service) days(ctx context.Context, site uuid.UUID, p period, today int64) ([]Day, Totals, error) {
	stored, err := s.Store.AnalyticsDays(ctx, site, p.from, p.to)
	if err != nil {
		return nil, Totals{}, err
	}
	cutoff := today - storage.NotFoundRetentionDays + 1
	var missing map[int64]int64
	if p.to >= cutoff {
		missing, err = s.Store.AnalyticsNotFoundDays(ctx, site, s.HostID, max(p.from, cutoff), p.to)
		if err != nil {
			return nil, Totals{}, err
		}
	}
	byDay := make(map[int64]storage.AnalyticsTotals, len(stored))
	for _, entry := range stored {
		byDay[entry.Day] = entry.AnalyticsTotals
	}
	days := make([]Day, 0, p.days())
	var totals Totals
	for day := p.from; day <= p.to; day++ {
		entry := Day{Date: date(day), AnalyticsTotals: byDay[day], NotFound: missing[day], NotFoundExpired: day < cutoff}
		entry.Entrances = entry.AnalyticsTotals.Entrances()
		totals.AnalyticsTotals = totals.Add(entry.AnalyticsTotals)
		totals.Entrances += entry.Entrances
		totals.NotFound += entry.NotFound
		days = append(days, entry)
	}
	return days, totals, nil
}

func (s Service) ReadSettings(ctx context.Context, a storage.OperationAuthority) (Result[storage.AnalyticsSetting], error) {
	return prepare(ctx, s, a, "getAnalyticsSettings", func() (storage.AnalyticsSetting, error) { return s.Store.GetAnalyticsSetting(ctx, a.SiteID) })
}
func (s Service) WriteSettings(ctx context.Context, a storage.OperationAuthority, expected int64, input storage.AnalyticsSetting) (storage.OperationAnalyticsSettingsResult, error) {
	return s.Store.WriteOperationAnalyticsSettings(ctx, a, expected, input)
}
