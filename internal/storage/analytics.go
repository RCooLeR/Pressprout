package storage

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Site statistics are daily counters without visitor data. The public server
// aggregates views in memory and adds them here (docs/storage.md, "Site
// statistics").
const (
	// AnalyticsRetentionDays keeps day totals, article views and referrers for
	// two years, so a twelve-month range can be compared with the year before.
	AnalyticsRetentionDays = 730
	// AnalyticsSearchRetentionDays keeps site search terms for 90 days.
	AnalyticsSearchRetentionDays = 90
	// AnalyticsTermThreshold hides a search term from reports and exports
	// until it has this many searches in the selected range.
	AnalyticsTermThreshold = 3
	// AnalyticsMaxRangeDays bounds one report or export.
	AnalyticsMaxRangeDays        = AnalyticsRetentionDays + 1
	AnalyticsMaxTranslationItems = 1024
	AnalyticsExportMaxRows       = 100000
	// MaxAnalyticsExcludedIPs bounds the per-site analytics IP/CIDR exclusion list.
	MaxAnalyticsExcludedIPs     = 256
	MaxAnalyticsExcludedIPBytes = 8192

	analyticsDailyReferrers = 500
	analyticsDailyTerms     = 500
	analyticsDailyListings  = 500
	analyticsBatchSize      = 500
	analyticsPruneDays      = 8
	analyticsMaxArticles    = 16384
	analyticsMaxKeys        = 4096
	analyticsMaxHostBytes   = 253
)

// Listing kinds counted as listing views: a language's home page, the general
// archive, the posts page, a type archive and a term archive.
const (
	ListingHome    = "home"
	ListingArchive = "archive"
	ListingPosts   = "posts"
	ListingType    = "type"
	ListingTerm    = "term"
)

// SiteDay converts an instant to the number of its calendar date in loc, as
// days since 1970-01-01. Statistics and the 404 report count by the day in
// the site time zone (General settings); a nil loc means UTC.
func SiteDay(t time.Time, loc *time.Location) int64 {
	if loc == nil {
		loc = time.UTC
	}
	year, month, day := t.In(loc).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// SiteLocation returns the site's time zone from its General settings.
func (s *Store) SiteLocation(ctx context.Context, site uuid.UUID) (*time.Location, error) {
	if site == uuid.Nil {
		return nil, ErrInvalid
	}
	return s.siteLocation(ctx, site)
}

// AnalyticsTotals are one day's site counters, or their sum over a range.
// Views count article pages and ListingViews listing pages. The referrer
// counters cover both: every counted page view is direct, internal or
// referred. ReferredViews include OtherReferrerViews, SearchViews and
// SocialViews (views from search engines and social networks), and Searches
// include OtherSearches: the "other" counters hold what did not fit the daily
// referrer and term caps. Entrances, views that arrived from outside the site
// or with no referrer, are DirectViews plus ReferredViews.
type AnalyticsTotals struct {
	Views              int64 `json:"views"`
	ListingViews       int64 `json:"listing_views"`
	ReferredViews      int64 `json:"referred_views"`
	DirectViews        int64 `json:"direct_views"`
	InternalViews      int64 `json:"internal_views"`
	OtherReferrerViews int64 `json:"other_referrer_views"`
	SearchViews        int64 `json:"search_views"`
	SocialViews        int64 `json:"social_views"`
	Searches           int64 `json:"searches"`
	EmptySearches      int64 `json:"empty_searches"`
	OtherSearches      int64 `json:"other_searches"`
	BotRequests        int64 `json:"bot_requests"`
}

const analyticsTotalColumns = "views,listing_views,referred_views,direct_views,internal_views,other_referrer_views,search_views,social_views," +
	"searches,empty_searches,other_searches,bot_requests"

func (t AnalyticsTotals) values() []int64 {
	return []int64{t.Views, t.ListingViews, t.ReferredViews, t.DirectViews, t.InternalViews, t.OtherReferrerViews, t.SearchViews, t.SocialViews,
		t.Searches, t.EmptySearches, t.OtherSearches, t.BotRequests}
}

func (t *AnalyticsTotals) targets() []any {
	return []any{&t.Views, &t.ListingViews, &t.ReferredViews, &t.DirectViews, &t.InternalViews, &t.OtherReferrerViews, &t.SearchViews, &t.SocialViews,
		&t.Searches, &t.EmptySearches, &t.OtherSearches, &t.BotRequests}
}

// Entrances counts page views that arrived from another site or with no referrer.
func (t AnalyticsTotals) Entrances() int64 { return t.DirectViews + t.ReferredViews }

// Add returns the sum of two totals.
func (t AnalyticsTotals) Add(other AnalyticsTotals) AnalyticsTotals {
	return AnalyticsTotals{
		Views: t.Views + other.Views, ListingViews: t.ListingViews + other.ListingViews, ReferredViews: t.ReferredViews + other.ReferredViews,
		DirectViews: t.DirectViews + other.DirectViews, InternalViews: t.InternalViews + other.InternalViews,
		OtherReferrerViews: t.OtherReferrerViews + other.OtherReferrerViews, SearchViews: t.SearchViews + other.SearchViews,
		SocialViews: t.SocialViews + other.SocialViews, Searches: t.Searches + other.Searches, EmptySearches: t.EmptySearches + other.EmptySearches,
		OtherSearches: t.OtherSearches + other.OtherSearches, BotRequests: t.BotRequests + other.BotRequests,
	}
}

// AnalyticsArticleCount is a number of views of one content item (one locale).
type AnalyticsArticleCount struct {
	ContentID uuid.UUID
	Locale    string
	Views     int64
}

// AnalyticsReferrerCount is a number of views referred by one host.
type AnalyticsReferrerCount struct {
	Host  string `json:"host"`
	Views int64  `json:"views"`
}

// AnalyticsSearchCount counts searches for one normalized term in one locale.
type AnalyticsSearchCount struct {
	Locale   string `json:"locale"`
	Term     string `json:"term"`
	Searches int64  `json:"searches"`
	Empty    int64  `json:"empty"`
}

// AnalyticsListingCount is a number of views of one listing page in one locale.
// Ref names the type (namespace/key), the term or the posts page; home and
// archive listings have none.
type AnalyticsListingCount struct {
	Kind   string `json:"kind"`
	Ref    string `json:"ref"`
	Locale string `json:"locale"`
	Views  int64  `json:"views"`
}

// ValidAnalyticsListing reports whether a listing key can be stored.
func ValidAnalyticsListing(kind, ref string) bool {
	switch kind {
	case ListingHome, ListingArchive:
		return ref == ""
	case ListingPosts, ListingTerm:
		id, err := uuid.Parse(ref)
		return err == nil && id != uuid.Nil && id.String() == ref
	case ListingType:
		namespace, key, found := strings.Cut(ref, "/")
		return found && namespace != "" && key != "" && len(ref) <= 129 && utf8.ValidString(ref) && !strings.ContainsAny(key, "/\\") &&
			strings.IndexFunc(ref, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
	}
	return false
}

// AnalyticsDayBatch holds one serving host's counts for one site day: the day
// in the site time zone of At, the instant the counts were made.
type AnalyticsDayBatch struct {
	At        time.Time
	Totals    AnalyticsTotals
	Articles  []AnalyticsArticleCount
	Listings  []AnalyticsListingCount
	Referrers []AnalyticsReferrerCount
	Searches  []AnalyticsSearchCount
}

// AnalyticsSetting reports whether the public server runs the 404 monitor and
// which client IP addresses or CIDR ranges are excluded from first-party
// analytics, 404 monitoring and optional vendor tags while the analytics module
// is on; statistics collection itself follows the module alone. A site without
// a saved setting runs the 404 monitor with no excluded IPs (Version 0).
type AnalyticsSetting struct {
	NotFoundMonitor bool   `json:"not_found_monitor"`
	ExcludedIPs     string `json:"excluded_ips"`
	Version         int64  `json:"version"`
	// KeepExcludedIPs preserves the currently stored ExcludedIPs during a write
	// when a caller omitted the field (for example an older HTTP/MCP client).
	KeepExcludedIPs bool `json:"-"`
}

// ParseAnalyticsExcludedIPs validates and normalizes a newline-, comma- or
// whitespace-separated list of IPv4/IPv6 addresses and CIDR prefixes. Single
// addresses format without a /32 or /128 suffix and duplicates are removed.
func ParseAnalyticsExcludedIPs(raw string) (string, []netip.Prefix, error) {
	if len(raw) > MaxAnalyticsExcludedIPBytes || !utf8.ValidString(raw) {
		return "", nil, ErrInvalid
	}
	var prefixes []netip.Prefix
	var lines []string
	seen := make(map[netip.Prefix]bool)
	for token := range strings.FieldsFuncSeq(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
	}) {
		if token == "" {
			continue
		}
		var prefix netip.Prefix
		if p, err := netip.ParsePrefix(token); err == nil {
			prefix = p
		} else if ip, err := netip.ParseAddr(token); err == nil && ip.Zone() == "" {
			prefix = netip.PrefixFrom(ip, ip.BitLen())
		} else {
			return "", nil, ErrInvalid
		}
		if prefix.Addr().Zone() != "" {
			return "", nil, ErrInvalid
		}
		if prefix.Addr().Is4In6() {
			if prefix.Bits() < 96 {
				return "", nil, ErrInvalid
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		prefix = prefix.Masked()
		if seen[prefix] {
			continue
		}
		if len(prefixes) >= MaxAnalyticsExcludedIPs {
			return "", nil, ErrInvalid
		}
		seen[prefix] = true
		prefixes = append(prefixes, prefix)
		if prefix.IsSingleIP() {
			lines = append(lines, prefix.Addr().String())
		} else {
			lines = append(lines, prefix.String())
		}
	}
	return strings.Join(lines, "\n"), prefixes, nil
}

// GetAnalyticsSetting returns the site's collection setting.
func (s *Store) GetAnalyticsSetting(ctx context.Context, siteID uuid.UUID) (AnalyticsSetting, error) {
	return s.analyticsSetting(ctx, s.db, siteID)
}
func (s *Store) analyticsSetting(ctx context.Context, q revisionReader, siteID uuid.UUID) (AnalyticsSetting, error) {
	if siteID == uuid.Nil {
		return AnalyticsSetting{}, ErrInvalid
	}
	var setting AnalyticsSetting
	err := q.QueryRowContext(ctx, s.bind("SELECT not_found_monitor,COALESCE(excluded_ips,''),settings_version FROM analytics_settings WHERE site_id=?"), s.id(siteID)).
		Scan(&setting.NotFoundMonitor, &setting.ExcludedIPs, &setting.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return AnalyticsSetting{NotFoundMonitor: true}, nil
	}
	return setting, err
}

// SetAnalyticsSetting saves the 404 monitor switch and excluded IP list when
// the stored version still equals expectedVersion (0 for a site that never saved them).
func (s *Store) SetAnalyticsSetting(ctx context.Context, siteID uuid.UUID, expectedVersion int64, setting AnalyticsSetting) (AnalyticsSetting, error) {
	var result AnalyticsSetting
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.setAnalyticsSettingTx(ctx, tx, siteID, expectedVersion, setting)
		return err
	})
	return result, err
}
func (s *Store) setAnalyticsSettingTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, expectedVersion int64, setting AnalyticsSetting) (AnalyticsSetting, error) {
	if siteID == uuid.Nil || expectedVersion < 0 {
		return AnalyticsSetting{}, ErrInvalid
	}
	var normalizedIPs string
	if !setting.KeepExcludedIPs {
		var err error
		normalizedIPs, _, err = ParseAnalyticsExcludedIPs(setting.ExcludedIPs)
		if err != nil {
			return AnalyticsSetting{}, err
		}
	}
	monitor := setting.NotFoundMonitor
	updated := AnalyticsSetting{NotFoundMonitor: monitor, ExcludedIPs: normalizedIPs, Version: expectedVersion + 1}
	now := s.now().UTC().Truncate(time.Microsecond)
	err := func() error {
		var current int64
		var existingIPs string
		err := tx.QueryRowContext(ctx, s.bind("SELECT settings_version,COALESCE(excluded_ips,'') FROM analytics_settings WHERE site_id=? FOR UPDATE"), s.id(siteID)).
			Scan(&current, &existingIPs)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if expectedVersion != 0 {
				return ErrConflict
			}
			var storedIPs any
			if updated.ExcludedIPs != "" {
				storedIPs = updated.ExcludedIPs
			}
			_, err = tx.ExecContext(ctx, s.bind("INSERT INTO analytics_settings(site_id,not_found_monitor,excluded_ips,settings_version,updated_at) VALUES (?,?,?,?,?)"),
				s.id(siteID), monitor, storedIPs, updated.Version, now)
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		case err != nil:
			return err
		case current != expectedVersion:
			return ErrConflict
		}
		if setting.KeepExcludedIPs {
			updated.ExcludedIPs = existingIPs
		}
		var storedIPs any
		if updated.ExcludedIPs != "" {
			storedIPs = updated.ExcludedIPs
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE analytics_settings SET not_found_monitor=?,excluded_ips=?,settings_version=?,updated_at=? WHERE site_id=?"),
			monitor, storedIPs, updated.Version, now, s.id(siteID))
		return err
	}()
	if err != nil {
		return AnalyticsSetting{}, err
	}
	return updated, nil
}

// ValidAnalyticsHost reports whether host is a normalized referrer host:
// lower-case ASCII letters, digits, dots and hyphens, at most 253 bytes.
func ValidAnalyticsHost(host string) bool {
	if host == "" || len(host) > analyticsMaxHostBytes || host[0] == '.' || host[len(host)-1] == '.' {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

// ValidAnalyticsTerm reports whether term can be stored as a search term:
// non-empty UTF-8 of at most 256 bytes without control characters or outer spaces.
func ValidAnalyticsTerm(term string) bool {
	if term == "" || len(term) > MaxSearchQueryBytes || !utf8.ValidString(term) || strings.TrimSpace(term) != term {
		return false
	}
	return strings.IndexFunc(term, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}

func validAnalyticsLocale(locale string) bool {
	canonical, err := CanonicalLocale(locale)
	return err == nil && canonical == locale
}

type analyticsTermKey struct{ locale, term string }

// RecordAnalyticsDay adds one host's counts for one site day, the day of
// batch.At in the site time zone, in a single transaction. Days older than the
// retention window are ignored and a day ahead of the store clock is counted
// today; search terms older than their shorter window are dropped. Each host
// and day admits 500 referrer hosts, 500 search terms and 500 listings, the
// busiest first; referrers and terms beyond that are added to the day's
// "other" counters, and listings beyond it only to the listing total.
// Increments are additive, so several serving processes may record the same day.
func (s *Store) RecordAnalyticsDay(ctx context.Context, siteID, hostID uuid.UUID, batch AnalyticsDayBatch) error {
	if siteID == uuid.Nil || hostID == uuid.Nil || batch.At.IsZero() || len(batch.Articles) > analyticsMaxArticles ||
		len(batch.Referrers) > analyticsMaxKeys || len(batch.Searches) > analyticsMaxKeys || len(batch.Listings) > analyticsMaxKeys {
		return ErrInvalid
	}
	listings := make(map[analyticsListingKey]int64, len(batch.Listings))
	for _, item := range batch.Listings {
		if !ValidAnalyticsListing(item.Kind, item.Ref) || !validAnalyticsLocale(item.Locale) || item.Views < 1 {
			return ErrInvalid
		}
		listings[analyticsListingKey{item.Kind, item.Ref, item.Locale}] += item.Views
	}
	for _, value := range batch.Totals.values() {
		if value < 0 {
			return ErrInvalid
		}
	}
	articles := make(map[uuid.UUID]AnalyticsArticleCount, len(batch.Articles))
	for _, item := range batch.Articles {
		if item.ContentID == uuid.Nil || item.Views < 1 || !validAnalyticsLocale(item.Locale) {
			return ErrInvalid
		}
		if current, ok := articles[item.ContentID]; ok {
			if current.Locale != item.Locale {
				return ErrInvalid
			}
			item.Views += current.Views
		}
		articles[item.ContentID] = item
	}
	referrers := make(map[string]int64, len(batch.Referrers))
	for _, item := range batch.Referrers {
		if !ValidAnalyticsHost(item.Host) || item.Views < 1 {
			return ErrInvalid
		}
		referrers[item.Host] += item.Views
	}
	terms := make(map[analyticsTermKey]AnalyticsSearchCount, len(batch.Searches))
	for _, item := range batch.Searches {
		if !validAnalyticsLocale(item.Locale) || !ValidAnalyticsTerm(item.Term) || item.Searches < 1 || item.Empty < 0 || item.Empty > item.Searches {
			return ErrInvalid
		}
		key := analyticsTermKey{item.Locale, item.Term}
		current := terms[key]
		item.Searches += current.Searches
		item.Empty += current.Empty
		terms[key] = item
	}
	if batch.Totals == (AnalyticsTotals{}) && len(articles) == 0 && len(referrers) == 0 && len(terms) == 0 && len(listings) == 0 {
		return nil
	}
	location, err := s.SiteLocation(ctx, siteID)
	if err != nil {
		return err
	}
	limits := s.Limits()
	today := SiteDay(s.now(), location)
	day := min(SiteDay(batch.At, location), today)
	if day <= today-int64(limits.AnalyticsRetentionDays) {
		return nil
	}
	if day <= today-int64(limits.AnalyticsSearchRetentionDays) {
		clear(terms)
	}
	key := []any{s.id(siteID), day, s.id(hostID)}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		// The upsert locks the day row, which serializes cap admission for
		// this host and day across serving processes.
		if err := s.addAnalyticsTotals(ctx, tx, key, batch.Totals); err != nil {
			return err
		}
		if err := s.addAnalyticsArticles(ctx, tx, key, articles); err != nil {
			return err
		}
		listingKeys, _, err := admitAnalyticsKeys(ctx, s, tx, key, "analytics_listing_days", []string{"listing_kind", "listing_ref", "locale"},
			analyticsDailyListings, mapKeys(listings), func(k analyticsListingKey) int64 { return listings[k] },
			func(k analyticsListingKey) []string { return []string{k.kind, k.ref, k.locale} })
		if err != nil {
			return err
		}
		if err := s.addAnalyticsListings(ctx, tx, key, listingKeys, listings); err != nil {
			return err
		}
		var otherViews, otherSearches int64
		hosts, otherViews, err := admitAnalyticsKeys(ctx, s, tx, key, "analytics_referrer_days", []string{"referrer_host"}, analyticsDailyReferrers,
			mapKeys(referrers), func(host string) int64 { return referrers[host] }, func(host string) []string { return []string{host} })
		if err != nil {
			return err
		}
		if err := s.addAnalyticsReferrers(ctx, tx, key, hosts, referrers); err != nil {
			return err
		}
		termKeys, otherSearches, err := admitAnalyticsKeys(ctx, s, tx, key, "analytics_search_days", []string{"locale", "term"}, analyticsDailyTerms,
			mapKeys(terms), func(k analyticsTermKey) int64 { return terms[k].Searches }, func(k analyticsTermKey) []string { return []string{k.locale, k.term} })
		if err != nil {
			return err
		}
		if err := s.addAnalyticsSearches(ctx, tx, key, termKeys, terms); err != nil {
			return err
		}
		if otherViews == 0 && otherSearches == 0 {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE analytics_days SET other_referrer_views=other_referrer_views+?,other_searches=other_searches+?
			WHERE site_id=? AND utc_day=? AND host_id=?`), append([]any{otherViews, otherSearches}, key...)...)
		return err
	})
}

func mapKeys[K comparable, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// conflictUpdate returns the engine's additive upsert clause for columns.
func (s *Store) conflictUpdate(table, conflict string, columns ...string) string {
	sets := make([]string, len(columns))
	for i, column := range columns {
		if s.engine == PostgreSQL {
			sets[i] = column + "=" + table + "." + column + "+excluded." + column
		} else {
			sets[i] = column + "=" + column + "+VALUES(" + column + ")"
		}
	}
	if s.engine == PostgreSQL {
		return " ON CONFLICT(" + conflict + ") DO UPDATE SET " + strings.Join(sets, ",")
	}
	return " ON DUPLICATE KEY UPDATE " + strings.Join(sets, ",")
}

func analyticsValues(rows, width int) string {
	tuple := "(" + strings.TrimSuffix(strings.Repeat("?,", width), ",") + ")"
	return strings.TrimSuffix(strings.Repeat(tuple+",", rows), ",")
}

func (s *Store) addAnalyticsTotals(ctx context.Context, tx *sql.Tx, key []any, totals AnalyticsTotals) error {
	columns := strings.Split(analyticsTotalColumns, ",")
	query := "INSERT INTO analytics_days(site_id,utc_day,host_id," + analyticsTotalColumns + ") VALUES " + analyticsValues(1, 3+len(columns)) +
		s.conflictUpdate("analytics_days", "site_id,utc_day,host_id", columns...)
	args := slices.Clone(key)
	for _, value := range totals.values() {
		args = append(args, value)
	}
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}

func (s *Store) addAnalyticsArticles(ctx context.Context, tx *sql.Tx, key []any, articles map[uuid.UUID]AnalyticsArticleCount) error {
	rows := make([]AnalyticsArticleCount, 0, len(articles))
	for _, item := range articles {
		rows = append(rows, item)
	}
	// Every writer locks a day's rows in the same order.
	slices.SortFunc(rows, func(a, b AnalyticsArticleCount) int { return bytes.Compare(a.ContentID[:], b.ContentID[:]) })
	for chunk := range slices.Chunk(rows, analyticsBatchSize) {
		query := "INSERT INTO analytics_article_days(site_id,utc_day,host_id,content_id,locale,views) VALUES " + analyticsValues(len(chunk), 6) +
			s.conflictUpdate("analytics_article_days", "site_id,utc_day,host_id,content_id", "views")
		args := make([]any, 0, len(chunk)*6)
		for _, item := range chunk {
			args = append(args, key[0], key[1], key[2], s.id(item.ContentID), item.Locale, item.Views)
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}

type analyticsListingKey struct{ kind, ref, locale string }

func (s *Store) addAnalyticsListings(ctx context.Context, tx *sql.Tx, key []any, keys []analyticsListingKey, views map[analyticsListingKey]int64) error {
	for chunk := range slices.Chunk(keys, analyticsBatchSize) {
		query := "INSERT INTO analytics_listing_days(site_id,utc_day,host_id,listing_kind,listing_ref,locale,views) VALUES " + analyticsValues(len(chunk), 7) +
			s.conflictUpdate("analytics_listing_days", "site_id,utc_day,host_id,listing_kind,listing_ref,locale", "views")
		args := make([]any, 0, len(chunk)*7)
		for _, k := range chunk {
			args = append(args, key[0], key[1], key[2], k.kind, k.ref, k.locale, views[k])
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) addAnalyticsReferrers(ctx context.Context, tx *sql.Tx, key []any, hosts []string, views map[string]int64) error {
	for chunk := range slices.Chunk(hosts, analyticsBatchSize) {
		query := "INSERT INTO analytics_referrer_days(site_id,utc_day,host_id,referrer_host,views) VALUES " + analyticsValues(len(chunk), 5) +
			s.conflictUpdate("analytics_referrer_days", "site_id,utc_day,host_id,referrer_host", "views")
		args := make([]any, 0, len(chunk)*5)
		for _, host := range chunk {
			args = append(args, key[0], key[1], key[2], host, views[host])
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) addAnalyticsSearches(ctx context.Context, tx *sql.Tx, key []any, keys []analyticsTermKey, terms map[analyticsTermKey]AnalyticsSearchCount) error {
	for chunk := range slices.Chunk(keys, analyticsBatchSize) {
		query := "INSERT INTO analytics_search_days(site_id,utc_day,host_id,locale,term,searches,empty_searches) VALUES " + analyticsValues(len(chunk), 7) +
			s.conflictUpdate("analytics_search_days", "site_id,utc_day,host_id,locale,term", "searches", "empty_searches")
		args := make([]any, 0, len(chunk)*7)
		for _, k := range chunk {
			count := terms[k]
			args = append(args, key[0], key[1], key[2], k.locale, k.term, count.Searches, count.Empty)
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}

// admitAnalyticsKeys returns, in a stable lock order, the candidates that
// already have a row for this host and day plus the busiest new ones that fit
// the daily capacity, and the sum of the counts it turned away. Ties between
// new candidates go to the smaller key.
func admitAnalyticsKeys[K comparable](ctx context.Context, s *Store, tx *sql.Tx, key []any, table string, columns []string, capacity int,
	candidates []K, count func(K) int64, parts func(K) []string) ([]K, int64, error) {
	if len(candidates) == 0 {
		return nil, 0, nil
	}
	compare := func(a, b K) int { return slices.Compare(parts(a), parts(b)) }
	index := make(map[string]K, len(candidates))
	for _, candidate := range candidates {
		index[strings.Join(parts(candidate), "\x00")] = candidate
	}
	list := strings.Join(columns, ",")
	existing := make(map[K]bool)
	for chunk := range slices.Chunk(candidates, analyticsBatchSize) {
		match := list + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",") + ")"
		if len(columns) > 1 {
			match = "(" + list + ") IN (" + analyticsValues(len(chunk), len(columns)) + ")"
		}
		args := slices.Clone(key)
		for _, candidate := range chunk {
			for _, part := range parts(candidate) {
				args = append(args, part)
			}
		}
		rows, err := tx.QueryContext(ctx, s.bind("SELECT "+list+" FROM "+table+" WHERE site_id=? AND utc_day=? AND host_id=? AND "+match), args...)
		if err != nil {
			return nil, 0, err
		}
		values := make([]string, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		for rows.Next() {
			if err := rows.Scan(targets...); err != nil {
				rows.Close()
				return nil, 0, err
			}
			if candidate, ok := index[strings.Join(values, "\x00")]; ok {
				existing[candidate] = true
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, 0, err
		}
	}
	admitted := make([]K, 0, len(candidates))
	fresh := make([]K, 0, len(candidates)-len(existing))
	for _, candidate := range candidates {
		if existing[candidate] {
			admitted = append(admitted, candidate)
		} else {
			fresh = append(fresh, candidate)
		}
	}
	var turnedAway int64
	if len(fresh) > 0 {
		var stored int
		if err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM "+table+" WHERE site_id=? AND utc_day=? AND host_id=?"), key...).Scan(&stored); err != nil {
			return nil, 0, err
		}
		slices.SortFunc(fresh, func(a, b K) int { return cmp.Or(cmp.Compare(count(b), count(a)), compare(a, b)) })
		room := max(0, min(capacity-stored, len(fresh)))
		admitted = append(admitted, fresh[:room]...)
		for _, candidate := range fresh[room:] {
			turnedAway += count(candidate)
		}
	}
	slices.SortFunc(admitted, compare)
	return admitted, turnedAway, nil
}

func (s *Store) analyticsRangeArgs(siteID uuid.UUID, from, to int64) ([]any, error) {
	maxRangeDays := int64(s.Limits().AnalyticsRetentionDays) + 1
	if siteID == uuid.Nil || from > to || to-from >= maxRangeDays {
		return nil, ErrInvalid
	}
	return []any{s.id(siteID), from, to}, nil
}

// AnalyticsDayTotals are one UTC day's counters summed over the site's hosts.
type AnalyticsDayTotals struct {
	Day int64
	AnalyticsTotals
}

// AnalyticsDays returns the days from from to to (inclusive UTC day numbers)
// that have counters, in day order, summed over the site's hosts.
func (s *Store) AnalyticsDays(ctx context.Context, siteID uuid.UUID, from, to int64) ([]AnalyticsDayTotals, error) {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil {
		return nil, err
	}
	sums := "SUM(" + strings.ReplaceAll(analyticsTotalColumns, ",", "),SUM(") + ")"
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT utc_day,"+sums+` FROM analytics_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY utc_day ORDER BY utc_day`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var days []AnalyticsDayTotals
	for rows.Next() {
		var day AnalyticsDayTotals
		if err := rows.Scan(append([]any{&day.Day}, day.targets()...)...); err != nil {
			return nil, err
		}
		days = append(days, day)
	}
	return days, rows.Err()
}

// AnalyticsArticleTotal is one content item's views in a range, described by
// its current publication or, when it is not public, its latest revision.
type AnalyticsArticleTotal struct {
	ContentID uuid.UUID `json:"content_id"`
	Locale    string    `json:"locale"`
	Title     string    `json:"title"`
	Path      string    `json:"path,omitempty"`
	// Status is "published", "unpublished" or "deleted".
	Status    string `json:"status"`
	TypeLabel string `json:"type_label,omitempty"`
	Views     int64  `json:"views"`
}

// AnalyticsArticles ranks content items by views in the range, optionally in
// one locale, and returns one page and the number of items with views.
func (s *Store) AnalyticsArticles(ctx context.Context, siteID uuid.UUID, from, to int64, locale string, limit, offset int) ([]AnalyticsArticleTotal, int, error) {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || limit < 1 || limit > 1000 || offset < 0 || locale != "" && !validAnalyticsLocale(locale) {
		return nil, 0, ErrInvalid
	}
	where := "site_id=? AND utc_day BETWEEN ? AND ?"
	if locale != "" {
		where += " AND locale=?"
		args = append(args, locale)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(DISTINCT content_id) FROM analytics_article_days WHERE "+where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT content_id,locale,SUM(views) AS total_views FROM analytics_article_days WHERE "+where+
		" GROUP BY content_id,locale ORDER BY total_views DESC,content_id LIMIT ? OFFSET ?"), append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	var items []AnalyticsArticleTotal
	for rows.Next() {
		var item AnalyticsArticleTotal
		if err := rows.Scan(&item.ContentID, &item.Locale, &item.Views); err != nil {
			rows.Close()
			return nil, 0, err
		}
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := s.describeAnalyticsArticles(ctx, siteID, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (s *Store) describeAnalyticsArticles(ctx context.Context, siteID uuid.UUID, items []AnalyticsArticleTotal) error {
	if len(items) == 0 {
		return nil
	}
	positions := make(map[uuid.UUID][]int, len(items))
	args := []any{s.id(siteID)}
	for i := range items {
		items[i].Status = "deleted"
		if _, seen := positions[items[i].ContentID]; !seen {
			args = append(args, s.id(items[i].ContentID))
		}
		positions[items[i].ContentID] = append(positions[items[i].ContentID], i)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT c.content_id,t.label,COALESCE(p.title,r.title,''),COALESCE(p.canonical_path,''),
		CASE WHEN p.content_id IS NULL THEN 0 ELSE 1 END
		FROM content_items c JOIN content_types t ON t.type_id=c.type_id
		LEFT JOIN published_items p ON p.content_id=c.content_id
		LEFT JOIN article_revisions r ON r.content_id=c.content_id
			AND r.revision=(SELECT MAX(x.revision) FROM article_revisions x WHERE x.content_id=c.content_id)
		WHERE c.site_id=? AND c.content_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(args)-1), ",")+")"), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var label, title, path string
		var published int
		if err := rows.Scan(&id, &label, &title, &path, &published); err != nil {
			return err
		}
		for _, i := range positions[id] {
			items[i].TypeLabel, items[i].Title, items[i].Status = label, title, "unpublished"
			if published == 1 {
				items[i].Path, items[i].Status = path, "published"
			}
		}
	}
	return rows.Err()
}

// AnalyticsArticleGroup returns a content item and its translations, without
// views. A deleted item that still has statistics is returned alone.
func (s *Store) AnalyticsArticleGroup(ctx context.Context, siteID, contentID uuid.UUID) ([]AnalyticsArticleTotal, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT c2.content_id,c2.locale FROM content_items c
		JOIN content_items c2 ON c2.translation_group_id=c.translation_group_id AND c2.site_id=c.site_id
		WHERE c.site_id=? AND c.content_id=? ORDER BY c2.locale,c2.content_id LIMIT ?`), s.id(siteID), s.id(contentID), AnalyticsMaxTranslationItems+1)
	if err != nil {
		return nil, err
	}
	var items []AnalyticsArticleTotal
	for rows.Next() {
		var item AnalyticsArticleTotal
		if err := rows.Scan(&item.ContentID, &item.Locale); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) > AnalyticsMaxTranslationItems {
		return nil, ErrInvalid
	}
	if len(items) == 0 {
		item := AnalyticsArticleTotal{ContentID: contentID}
		err := s.db.QueryRowContext(ctx, s.bind("SELECT locale FROM analytics_article_days WHERE site_id=? AND content_id=? LIMIT 1"),
			s.id(siteID), s.id(contentID)).Scan(&item.Locale)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, s.describeAnalyticsArticles(ctx, siteID, items)
}

// AnalyticsArticleDay is one content item's views on one UTC day.
type AnalyticsArticleDay struct {
	Day       int64
	ContentID uuid.UUID
	Views     int64
}

// AnalyticsArticleDays returns daily views of up to 100 content items, in day order.
func (s *Store) AnalyticsArticleDays(ctx context.Context, siteID uuid.UUID, ids []uuid.UUID, from, to int64) ([]AnalyticsArticleDay, error) {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || len(ids) == 0 || len(ids) > 100 {
		return nil, ErrInvalid
	}
	for _, id := range ids {
		args = append(args, s.id(id))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT utc_day,content_id,SUM(views) FROM analytics_article_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? AND content_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)
		GROUP BY utc_day,content_id ORDER BY utc_day,content_id`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var days []AnalyticsArticleDay
	for rows.Next() {
		var day AnalyticsArticleDay
		if err := rows.Scan(&day.Day, &day.ContentID, &day.Views); err != nil {
			return nil, err
		}
		days = append(days, day)
	}
	return days, rows.Err()
}

// AnalyticsReferrers ranks referrer hosts by views in the range and returns
// one page and the number of hosts.
func (s *Store) AnalyticsReferrers(ctx context.Context, siteID uuid.UUID, from, to int64, limit, offset int) ([]AnalyticsReferrerCount, int, error) {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || limit < 1 || limit > 1000 || offset < 0 {
		return nil, 0, ErrInvalid
	}
	var total int
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(DISTINCT referrer_host) FROM analytics_referrer_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ?`), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT referrer_host,SUM(views) AS total_views FROM analytics_referrer_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY referrer_host ORDER BY total_views DESC,referrer_host LIMIT ? OFFSET ?`),
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var items []AnalyticsReferrerCount
	for rows.Next() {
		var item AnalyticsReferrerCount
		if err := rows.Scan(&item.Host, &item.Views); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

// AnalyticsSearchReport lists the search terms that reach the threshold.
// Terms below it are only counted.
type AnalyticsSearchReport struct {
	Items          []AnalyticsSearchCount `json:"items"`
	Total          int                    `json:"total"`
	HiddenTerms    int                    `json:"hidden_terms"`
	HiddenSearches int64                  `json:"hidden_searches"`
}

// AnalyticsSearches ranks the terms with at least AnalyticsTermThreshold
// searches in the range, by searches or, with emptyFirst, by searches without
// results. A limit of 0 returns every listed term.
func (s *Store) AnalyticsSearches(ctx context.Context, siteID uuid.UUID, from, to int64, emptyFirst bool, limit, offset int) (AnalyticsSearchReport, error) {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || limit < 0 || limit > 1000 || offset < 0 {
		return AnalyticsSearchReport{}, ErrInvalid
	}
	threshold := s.Limits().AnalyticsTermThreshold
	var report AnalyticsSearchReport
	grouped := `SELECT SUM(searches) AS total_searches FROM analytics_search_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY locale,term`
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT COALESCE(SUM(CASE WHEN total_searches>=? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN total_searches<? THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN total_searches<? THEN total_searches ELSE 0 END),0)
		FROM (`+grouped+`) grouped_terms`), append([]any{threshold, threshold, threshold}, args...)...).
		Scan(&report.Total, &report.HiddenTerms, &report.HiddenSearches)
	if err != nil {
		return AnalyticsSearchReport{}, err
	}
	order := "total_searches DESC,total_empty DESC"
	if emptyFirst {
		order = "total_empty DESC,total_searches DESC"
	}
	query := `SELECT locale,term,SUM(searches) AS total_searches,SUM(empty_searches) AS total_empty FROM analytics_search_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY locale,term HAVING SUM(searches)>=? ORDER BY ` + order + ",locale,term"
	args = append(args, threshold)
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return AnalyticsSearchReport{}, err
	}
	defer rows.Close()
	report.Items = []AnalyticsSearchCount{}
	for rows.Next() {
		var item AnalyticsSearchCount
		if err := rows.Scan(&item.Locale, &item.Term, &item.Searches, &item.Empty); err != nil {
			return AnalyticsSearchReport{}, err
		}
		report.Items = append(report.Items, item)
	}
	return report, rows.Err()
}

// AnalyticsNotFoundDays sums the existing 404 report's hits per UTC day for
// one site and host (the 404 monitor keeps 30 days).
func (s *Store) AnalyticsNotFoundDays(ctx context.Context, siteID, hostID uuid.UUID, from, to int64) (map[int64]int64, error) {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || hostID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT utc_day,SUM(hits) FROM not_found_hits
		WHERE site_id=? AND host_id=? AND utc_day BETWEEN ? AND ? GROUP BY utc_day`), args[0], s.id(hostID), from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := make(map[int64]int64)
	for rows.Next() {
		var day, hits int64
		if err := rows.Scan(&day, &hits); err != nil {
			return nil, err
		}
		days[day] = hits
	}
	return days, rows.Err()
}

// AnalyticsArticleDayRow is one exported row of views by article and day.
type AnalyticsArticleDayRow struct {
	Day       int64
	ContentID uuid.UUID
	Locale    string
	Title     string
	Path      string
	Views     int64
}

// VisitAnalyticsArticleDays visits views by day and content item in the range
// from one query, with the current public title and path when there is one.
// The visitor runs with the query open and should avoid network I/O.
func (s *Store) VisitAnalyticsArticleDays(ctx context.Context, siteID uuid.UUID, from, to int64, visit func(AnalyticsArticleDayRow) error) error {
	return s.visitAnalyticsArticleDays(ctx, siteID, from, to, 0, visit)
}
func (s *Store) VisitAnalyticsArticleDaysBounded(ctx context.Context, siteID uuid.UUID, from, to int64, limit int, visit func(AnalyticsArticleDayRow) error) error {
	if limit < 1 || limit > AnalyticsExportMaxRows+1 {
		return ErrInvalid
	}
	return s.visitAnalyticsArticleDays(ctx, siteID, from, to, limit, visit)
}
func (s *Store) visitAnalyticsArticleDays(ctx context.Context, siteID uuid.UUID, from, to int64, limit int, visit func(AnalyticsArticleDayRow) error) error {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || visit == nil {
		return ErrInvalid
	}
	query := `SELECT a.utc_day,a.content_id,a.locale,SUM(a.views),COALESCE(MAX(p.title),''),COALESCE(MAX(p.canonical_path),'')
		FROM analytics_article_days a LEFT JOIN published_items p ON p.content_id=a.content_id AND p.site_id=a.site_id
		WHERE a.site_id=? AND a.utc_day BETWEEN ? AND ? GROUP BY a.utc_day,a.content_id,a.locale ORDER BY a.utc_day,a.content_id,a.locale`
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row AnalyticsArticleDayRow
		if err := rows.Scan(&row.Day, &row.ContentID, &row.Locale, &row.Views, &row.Title, &row.Path); err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// AnalyticsListingTotal is one listing page's views in a range, described for
// the reports: the type's label, the term's name and taxonomy, or the posts
// page's title. A type, term or page that no longer exists has an empty Title.
type AnalyticsListingTotal struct {
	AnalyticsListingCount
	Title string `json:"title,omitempty"`
	// Group is the term's kind, category or tag, for a term listing.
	Group string `json:"group,omitempty"`
}

// AnalyticsListings ranks listing pages by views in the range and returns one
// page and the number of listings with views.
func (s *Store) AnalyticsListings(ctx context.Context, siteID uuid.UUID, from, to int64, limit, offset int) ([]AnalyticsListingTotal, int, error) {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || limit < 1 || limit > 1000 || offset < 0 {
		return nil, 0, ErrInvalid
	}
	var total int
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM (SELECT listing_kind FROM analytics_listing_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY listing_kind,listing_ref,locale) listings`), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT listing_kind,listing_ref,locale,SUM(views) AS total_views FROM analytics_listing_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY listing_kind,listing_ref,locale
		ORDER BY total_views DESC,listing_kind,listing_ref,locale LIMIT ? OFFSET ?`), append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	var items []AnalyticsListingTotal
	for rows.Next() {
		var item AnalyticsListingTotal
		if err := rows.Scan(&item.Kind, &item.Ref, &item.Locale, &item.Views); err != nil {
			rows.Close()
			return nil, 0, err
		}
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for i := range items {
		if err := s.describeAnalyticsListing(ctx, siteID, &items[i]); err != nil {
			return nil, 0, err
		}
	}
	return items, total, nil
}

// describeAnalyticsListing names one listing. A page of at most 100 listings
// reads each name with one indexed lookup.
func (s *Store) describeAnalyticsListing(ctx context.Context, siteID uuid.UUID, item *AnalyticsListingTotal) error {
	var err error
	switch item.Kind {
	case ListingType:
		namespace, key, _ := strings.Cut(item.Ref, "/")
		err = s.db.QueryRowContext(ctx, s.bind(`SELECT label FROM content_types WHERE site_id=? AND namespace=? AND api_key=?`),
			s.id(siteID), namespace, key).Scan(&item.Title)
	case ListingTerm:
		err = s.db.QueryRowContext(ctx, s.bind(`SELECT label,kind FROM taxonomy_localizations WHERE site_id=? AND term_id=? AND locale=?`),
			s.id(siteID), s.id(uuid.MustParse(item.Ref)), item.Locale).Scan(&item.Title, &item.Group)
	case ListingPosts:
		err = s.db.QueryRowContext(ctx, s.bind(`SELECT title FROM published_items WHERE site_id=? AND content_id=?`),
			s.id(siteID), s.id(uuid.MustParse(item.Ref))).Scan(&item.Title)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// AnalyticsListingDayRow is one exported row of listing views by day.
type AnalyticsListingDayRow struct {
	Day int64
	AnalyticsListingCount
}

// VisitAnalyticsListingDays visits listing views by day and listing in the range.
func (s *Store) VisitAnalyticsListingDays(ctx context.Context, siteID uuid.UUID, from, to int64, visit func(AnalyticsListingDayRow) error) error {
	return s.visitAnalyticsListingDays(ctx, siteID, from, to, 0, visit)
}
func (s *Store) VisitAnalyticsListingDaysBounded(ctx context.Context, siteID uuid.UUID, from, to int64, limit int, visit func(AnalyticsListingDayRow) error) error {
	if limit < 1 || limit > AnalyticsExportMaxRows+1 {
		return ErrInvalid
	}
	return s.visitAnalyticsListingDays(ctx, siteID, from, to, limit, visit)
}
func (s *Store) visitAnalyticsListingDays(ctx context.Context, siteID uuid.UUID, from, to int64, limit int, visit func(AnalyticsListingDayRow) error) error {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || visit == nil {
		return ErrInvalid
	}
	query := `SELECT utc_day,listing_kind,listing_ref,locale,SUM(views) FROM analytics_listing_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY utc_day,listing_kind,listing_ref,locale
		ORDER BY utc_day,listing_kind,listing_ref,locale`
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row AnalyticsListingDayRow
		if err := rows.Scan(&row.Day, &row.Kind, &row.Ref, &row.Locale, &row.Views); err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// AnalyticsReferrerDayRow is one exported row of referred views by host and day.
type AnalyticsReferrerDayRow struct {
	Day   int64
	Host  string
	Views int64
}

// VisitAnalyticsReferrerDays visits referred views by day and host in the range.
func (s *Store) VisitAnalyticsReferrerDays(ctx context.Context, siteID uuid.UUID, from, to int64, visit func(AnalyticsReferrerDayRow) error) error {
	return s.visitAnalyticsReferrerDays(ctx, siteID, from, to, 0, visit)
}
func (s *Store) VisitAnalyticsReferrerDaysBounded(ctx context.Context, siteID uuid.UUID, from, to int64, limit int, visit func(AnalyticsReferrerDayRow) error) error {
	if limit < 1 || limit > AnalyticsExportMaxRows+1 {
		return ErrInvalid
	}
	return s.visitAnalyticsReferrerDays(ctx, siteID, from, to, limit, visit)
}
func (s *Store) visitAnalyticsReferrerDays(ctx context.Context, siteID uuid.UUID, from, to int64, limit int, visit func(AnalyticsReferrerDayRow) error) error {
	args, err := s.analyticsRangeArgs(siteID, from, to)
	if err != nil || visit == nil {
		return ErrInvalid
	}
	query := `SELECT utc_day,referrer_host,SUM(views) FROM analytics_referrer_days
		WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY utc_day,referrer_host ORDER BY utc_day,referrer_host`
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row AnalyticsReferrerDayRow
		if err := rows.Scan(&row.Day, &row.Host, &row.Views); err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// PruneAnalytics removes bounded batches of expired host days, announcement
// days and search terms. A full batch signals that another call may find more.
func (s *Store) PruneAnalytics(ctx context.Context, siteID uuid.UUID) (more bool, err error) {
	if siteID == uuid.Nil {
		return false, ErrInvalid
	}
	location, err := s.SiteLocation(ctx, siteID)
	if err != nil {
		return false, err
	}
	limits := s.Limits()
	today := SiteDay(s.now(), location)
	expired, err := s.pruneAnalyticsDays(ctx, siteID, "analytics_days", "host_id", `SELECT host_id,utc_day FROM analytics_days WHERE site_id=? AND utc_day<=?
		ORDER BY utc_day,host_id LIMIT ? FOR UPDATE SKIP LOCKED`, today-int64(limits.AnalyticsRetentionDays))
	if err != nil {
		return false, err
	}
	terms, err := s.pruneAnalyticsDays(ctx, siteID, "analytics_search_days", "host_id", `SELECT DISTINCT host_id,utc_day FROM analytics_search_days WHERE site_id=? AND utc_day<=?
		ORDER BY utc_day,host_id LIMIT ?`, today-int64(limits.AnalyticsSearchRetentionDays))
	if err != nil {
		return false, err
	}
	announcements, err := s.pruneAnalyticsDays(ctx, siteID, "analytics_announcement_days", "announcement_id",
		`SELECT announcement_id,utc_day FROM analytics_announcement_days WHERE site_id=? AND utc_day<=?
		ORDER BY utc_day,announcement_id LIMIT ? FOR UPDATE SKIP LOCKED`, today-int64(limits.AnalyticsRetentionDays))
	return expired == analyticsPruneDays || terms == analyticsPruneDays || announcements == analyticsPruneDays, err
}

func (s *Store) pruneAnalyticsDays(ctx context.Context, siteID uuid.UUID, table, idColumn, selection string, cutoff int64) (int, error) {
	var count int
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, s.bind(selection), s.id(siteID), cutoff, analyticsPruneDays)
		if err != nil {
			return err
		}
		args := []any{s.id(siteID)}
		for rows.Next() {
			var id uuid.UUID
			var day int64
			if err := rows.Scan(&id, &day); err != nil {
				rows.Close()
				return err
			}
			args = append(args, s.id(id), day)
		}
		rows.Close()
		count = (len(args) - 1) / 2
		if err := rows.Err(); err != nil || count == 0 {
			return err
		}
		pair := "(" + idColumn + "=? AND utc_day=?)"
		predicate := strings.Repeat(pair+" OR ", count-1) + pair
		_, err = tx.ExecContext(ctx, s.bind("DELETE FROM "+table+" WHERE site_id=? AND ("+predicate+")"), args...)
		return err
	})
	return count, err
}
