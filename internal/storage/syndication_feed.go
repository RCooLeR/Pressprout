package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const (
	FeedContentLinks   = "links"
	FeedContentExcerpt = "excerpt"
	FeedContentFull    = "full"

	defaultFeedItems   = 20
	maxFeedItems       = 100
	smallFeedBodyBatch = 2
	feedBodyBatchBytes = 2 << 20
)

// FeedEntry holds the current publication's coordinates. Summary is the authored
// excerpt or a generated preview. Text is present only for full feeds.
type FeedEntry struct {
	PublishedItem
	Summary      string
	Text         string
	RSSGUID      string
	RSSPermalink bool
	AtomID       string
	Event        *WordPressEventFeedDetails
}

func validFeedSettings(items int, mode string) bool {
	return items >= 1 && items <= maxFeedItems &&
		(mode == FeedContentLinks || mode == FeedContentExcerpt || mode == FeedContentFull)
}

// FeedMetadata belongs to the same snapshot as the entries. A withdrawal
// can be the last change even when there are no entries left.
type FeedMetadata struct {
	Profile   SiteProfile
	ChangedAt time.Time
	TypeLabel string
}

func (s *Store) advanceFeed(ctx context.Context, tx *sql.Tx, t transition, when time.Time) error {
	slot, err := s.archiveGardenSlot(ctx, tx, t.SiteID, t.gardenID)
	if err != nil {
		return err
	}
	query := `INSERT INTO feed_changes(site_id,garden_id,locale,type_id,changed_at) VALUES(?,?,?,?,?)`
	if s.engine == PostgreSQL {
		query += ` ON CONFLICT(site_id,garden_id,locale,type_id) DO UPDATE SET changed_at=GREATEST(feed_changes.changed_at,EXCLUDED.changed_at)`
	} else {
		query += ` ON DUPLICATE KEY UPDATE changed_at=GREATEST(changed_at,?)`
		_, err := tx.ExecContext(ctx, query, s.id(t.SiteID), s.id(slot), t.locale, s.id(t.typeID), when, when)
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(query), s.id(t.SiteID), s.id(slot), t.locale, s.id(t.typeID), when)
	return err
}

// WalkPublicFeed supplies each selected edition in archive order from one
// read snapshot. Callbacks consume one entry at a time. Full entries and
// generated previews read revision bodies in small batches.
func (s *Store) WalkPublicFeed(ctx context.Context, site, host uuid.UUID, locale string, emit func(string, FeedEntry) error) error {
	return s.WalkPublicFeedWithProfile(ctx, site, host, locale, nil, emit)
}

// WalkPublicFeedWithProfile reads the edition's profile and subscription preferences
// in the same snapshot as the entries. begin also runs for an empty subscription.
func (s *Store) WalkPublicFeedWithProfile(ctx context.Context, site, host uuid.UUID, locale string, begin func(SiteProfile) error, emit func(string, FeedEntry) error) error {
	return s.WalkArchiveFeed(ctx, site, host, locale, "", "", func(meta FeedMetadata) error {
		if begin == nil {
			return nil
		}
		return begin(meta.Profile)
	}, emit)
}

// WalkArchiveFeed applies the optional type scope before limiting the feed.
func (s *Store) WalkArchiveFeed(ctx context.Context, site, host uuid.UUID, locale, namespace, key string, begin func(FeedMetadata) error, emit func(string, FeedEntry) error) error {
	locale, err := normalizeLocale(locale)
	if err != nil || site == uuid.Nil || host == uuid.Nil || emit == nil {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	limit, mode, profile, err := s.publicFeedSettings(ctx, tx, site, host, locale)
	if err != nil {
		return err
	}
	slot, err := s.archiveGardenSlot(ctx, tx, site, host)
	if err != nil {
		return err
	}
	meta := FeedMetadata{Profile: profile}
	q := ArchiveQuery{SiteID: site, HostID: host, Locale: locale, Limit: limit, omitExcerpt: mode == FeedContentLinks, omitNoIndexTypes: true}
	clock := `SELECT MAX(changed_at) FROM feed_changes WHERE site_id=? AND garden_id=? AND locale=?`
	args := []any{s.id(site), s.id(slot), locale}
	if namespace != "" || key != "" {
		var registeredNamespace, registeredKey string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT t.type_id,t.namespace,t.api_key,t.label FROM content_types t
            LEFT JOIN content_type_archives a ON a.site_id=t.site_id AND a.garden_id=? AND a.type_id=t.type_id
            WHERE t.site_id=? AND t.namespace=? AND t.api_key=? AND t.provisioning_state='active' AND COALESCE(a.enabled,TRUE)`),
			s.id(slot), s.id(site), namespace, key).Scan(&q.TypeID, &registeredNamespace, &registeredKey, &meta.TypeLabel)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if namespace != registeredNamespace || key != registeredKey || q.TypeID == SectionTypeID(site) {
			return ErrNotFound
		}
		q.typedArchive = true
		clock += " AND type_id=?"
		args = append(args, s.id(q.TypeID))
	}
	var changed sql.NullTime
	if err := tx.QueryRowContext(ctx, s.bind(clock), args...).Scan(&changed); err != nil {
		return err
	}
	meta.ChangedAt = changed.Time
	if begin != nil {
		if err := begin(meta); err != nil {
			return err
		}
	}
	items, err := s.listPublished(ctx, q, uuid.Nil, tx, nil)
	if err != nil {
		return err
	}
	if err := s.emitFeedEntries(ctx, tx, site, host, locale, mode, items, nil, emit); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) emitFeedEntries(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale, mode string, items []PublishedItem, identities map[uuid.UUID]FeedEntry, emit func(string, FeedEntry) error) error {
	if mode == FeedContentLinks {
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			entry := identities[item.ContentID]
			item.Excerpt = ""
			entry.PublishedItem = item
			if err := emit(mode, entry); err != nil {
				return err
			}
		}
		return nil
	}
	bodyItems := items
	if mode == FeedContentExcerpt {
		bodyItems = make([]PublishedItem, 0, len(items))
		for _, item := range items {
			if item.Excerpt == "" {
				bodyItems = append(bodyItems, item)
			}
		}
	}
	var sizes map[uuid.UUID]int64
	var err error
	if len(bodyItems) > smallFeedBodyBatch {
		sizes, err = s.publicFeedBodySizes(ctx, tx, site, host, locale, bodyItems)
		if err != nil {
			return err
		}
	} else if len(bodyItems) < len(items) {
		// At most two bodies need fetching. Keep their IDs for batch selection
		// without querying for byte counts.
		sizes = make(map[uuid.UUID]int64, len(bodyItems))
		for _, item := range bodyItems {
			sizes[item.ContentID] = 0
		}
	}
	// Close each batch's result before the next query. Pinned section lookups
	// share the same transaction, including on drivers with one active result.
	for len(items) != 0 {
		batch, keys := feedBodyBatch(items, sizes)
		var bodies map[uuid.UUID]json.RawMessage
		if len(keys) != 0 {
			bodies, err = s.publicFeedBodies(ctx, tx, site, host, locale, keys)
			if err != nil {
				return err
			}
		}
		for _, item := range items[:batch] {
			if err := ctx.Err(); err != nil {
				return err
			}
			entry := identities[item.ContentID]
			entry.Summary = item.Excerpt
			item.Excerpt = ""
			entry.PublishedItem = item
			if raw, found := bodies[item.ContentID]; found {
				delete(bodies, item.ContentID)
				expanded, err := s.expandSections(ctx, tx, sectionRead{site: site, locale: item.Locale, approveOnly: true, includeRetired: true}, item.ContentID, raw)
				if err != nil {
					return err
				}
				if mode == FeedContentFull {
					entry.Text = content.SyndicationText(expanded, false)
					if entry.Summary == "" {
						entry.Summary = content.SyndicationExcerpt(entry.Text)
					}
				} else {
					entry.Summary = content.SyndicationText(expanded, true)
				}
			}
			if err := emit(mode, entry); err != nil {
				return err
			}
		}
		items = items[batch:]
	}
	return nil
}

func (s *Store) publicFeedSettings(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale string) (int, string, SiteProfile, error) {
	const query = `SELECT r.feed_items,r.feed_content,COALESCE(p.site_title,''),COALESCE(p.tagline,'')
		FROM reading_settings r LEFT JOIN reading_site_profiles p
		ON p.site_id=r.site_id AND p.host_id=r.host_id AND p.locale=?
		WHERE r.site_id=? AND r.host_id=?`
	var limit int
	var mode string
	var profile SiteProfile
	started := time.Now()
	err := tx.QueryRowContext(ctx, s.bind(query), locale, s.id(site), s.id(host)).Scan(&limit, &mode, &profile.SiteTitle, &profile.Tagline)
	diagnostics.SQL(ctx, "public_feed_settings", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultFeedItems, FeedContentLinks, SiteProfile{}, nil
	}
	if err != nil {
		return 0, "", SiteProfile{}, err
	}
	if !validFeedSettings(limit, mode) {
		return 0, "", SiteProfile{}, errors.New("stored feed preferences are invalid")
	}
	return limit, mode, profile, nil
}

func feedBodyBatch(items []PublishedItem, sizes map[uuid.UUID]int64) (int, []PublishedItem) {
	// The short path needs only its existing bound of two immutable bodies
	// and avoids a separate sizing query.
	if sizes == nil {
		n := min(len(items), smallFeedBodyBatch)
		return n, items[:n]
	}
	keys := make([]PublishedItem, 0, len(items))
	var bytes int64
	for index, item := range items {
		if size, ok := sizes[item.ContentID]; ok {
			if len(keys) != 0 && size > feedBodyBatchBytes-bytes {
				return index, keys
			}
			bytes += size
			keys = append(keys, item)
		}
	}
	return len(items), keys
}

func (s *Store) publicFeedBodySizes(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale string, items []PublishedItem) (map[uuid.UUID]int64, error) {
	query, args := s.feedBodyQuery("OCTET_LENGTH(a.body)", site, host, locale, items)
	defer diagnostics.SQL(ctx, "public_feed_body_sizes", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sizes := make(map[uuid.UUID]int64, len(items))
	for rows.Next() {
		var id uuid.UUID
		var rawBytes int64
		if err := rows.Scan(&id, &rawBytes); err != nil {
			return nil, err
		}
		sizes[id] = rawBytes
	}
	return sizes, rows.Err()
}

func (s *Store) feedBodyQuery(projection string, site, host uuid.UUID, locale string, items []PublishedItem) (string, []any) {
	// The selected posts Page has public link metadata but its stored Page
	// body is replaced by a live archive. Do not fetch that body.
	query := "SELECT p.content_id," + projection + ` FROM published_items p
		JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		WHERE p.site_id=? AND p.host_id=?`
	args := []any{s.id(site), s.id(host)}
	if locale != "" {
		query += " AND p.locale=?"
		args = append(args, locale)
	}
	query += ` AND p.visibility='public' AND NOT (` + exactCorePageSQL + ` AND EXISTS (
			SELECT 1 FROM reading_posts_pages pp WHERE pp.site_id=p.site_id AND pp.host_id=p.host_id
				AND pp.locale=p.locale AND pp.content_id=p.content_id
		)) AND p.content_id IN (` + strings.Repeat("?,", len(items)-1) + "?)"
	for _, item := range items {
		args = append(args, s.id(item.ContentID))
	}
	return query, args
}

func (s *Store) publicFeedBodies(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale string, batch []PublishedItem) (map[uuid.UUID]json.RawMessage, error) {
	query, args := s.feedBodyQuery("a.body", site, host, locale, batch)
	defer diagnostics.SQL(ctx, "public_feed_bodies", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bodies := make(map[uuid.UUID]json.RawMessage, len(batch))
	for rows.Next() {
		var id uuid.UUID
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		bodies[id] = raw
	}
	return bodies, rows.Err()
}
