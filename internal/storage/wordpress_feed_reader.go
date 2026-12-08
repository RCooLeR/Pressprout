package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// WalkWordPressFeed reads the original main feed's captured identities and
// current public editions across all locales under one host.
func (s *Store) WalkWordPressFeed(ctx context.Context, site, host uuid.UUID, source string, begin func(string) error, emit func(string, FeedEntry) error) error {
	if site == uuid.Nil || host == uuid.Nil || !ValidWordPressSourceKey(source) || begin == nil || emit == nil {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const query = `SELECT type_id,atom_feed_id FROM wordpress_feed_imports WHERE site_id=? AND host_id=? AND source_key=?`
	var kind uuid.UUID
	var atomID string
	started := time.Now()
	err = tx.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(host), source).Scan(&kind, &atomID)
	diagnostics.SQL(ctx, "wordpress_feed_settings", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	limit, mode, _, err := s.publicFeedSettings(ctx, tx, site, host, "")
	if err != nil {
		return err
	}
	items, identities, err := s.wordpressFeedItems(ctx, tx, site, host, kind, limit, mode == FeedContentLinks)
	if err != nil {
		return err
	}
	if err := begin(atomID); err != nil {
		return err
	}
	if err := s.emitFeedEntries(ctx, tx, site, host, "", mode, items, identities, emit); err != nil {
		return err
	}
	return tx.Commit()
}

const wordpressFeedIdentityLookupSQL = ` FROM wordpress_feed_identities i
	WHERE i.content_id=p.content_id AND i.host_id=p.host_id`

// Read from the ordered membership projection and look up identifiers only for
// the limited result. The identity's composite content FK implies its site.
const wordpressFeedIdentityColumnsSQL = `,
	COALESCE((SELECT i.rss_guid` + wordpressFeedIdentityLookupSQL + `),''),
	COALESCE((SELECT i.rss_permalink` + wordpressFeedIdentityLookupSQL + `),FALSE),
	COALESCE((SELECT i.atom_id` + wordpressFeedIdentityLookupSQL + `),'')`
const wordpressFeedSelectionSQL = " FROM (SELECT " + archiveMetadataColumnsSQL + ",p.updated_at"
const wordpressFeedItemsSourceSQL = ` FROM published_items p
	WHERE p.site_id=? AND p.visibility='public'` + archiveActiveTypeSQL + archiveHostSQL + ` AND p.type_id=?
	AND p.wordpress_feed_member=TRUE` + searchableType + archiveOrderSQL + `) p
	ORDER BY p.published_at DESC,p.content_id DESC`

const wordpressFeedItemsSQL = archiveColumnsSQL + wordpressFeedIdentityColumnsSQL + wordpressFeedSelectionSQL + ",p.excerpt" + wordpressFeedItemsSourceSQL
const wordpressFeedLinksSQL = archiveLinkColumnsSQL + wordpressFeedIdentityColumnsSQL + wordpressFeedSelectionSQL + wordpressFeedItemsSourceSQL

func (s *Store) wordpressFeedItems(ctx context.Context, tx *sql.Tx, site, host, kind uuid.UUID, limit int, omitExcerpt bool) ([]PublishedItem, map[uuid.UUID]FeedEntry, error) {
	query := wordpressFeedItemsSQL
	if omitExcerpt {
		query = wordpressFeedLinksSQL
	}
	defer diagnostics.SQL(ctx, "wordpress_feed_listing", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(site), s.id(host), s.id(kind), limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := make([]PublishedItem, 0, limit)
	identities := make(map[uuid.UUID]FeedEntry)
	for rows.Next() {
		var identity FeedEntry
		var item PublishedItem
		if err := scanPublishedItem(rows, &item, &identity.RSSGUID, &identity.RSSPermalink, &identity.AtomID); err != nil {
			return nil, nil, err
		}
		items = append(items, item)
		if identity.AtomID != "" {
			identities[item.ContentID] = identity
		}
	}
	return items, identities, rows.Err()
}
