package storage

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

func (s *Store) verifyWordPressEventFeed(ctx context.Context) error {
	if err := s.verifyWordPressEventBindings(ctx); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT i.rss_guid,i.atom_id,
		(f.site_id IS NOT NULL AND c.content_id IS NOT NULL AND m.external_id IS NOT NULL
			AND m.external_id>0 AND i.atom_id<>f.atom_feed_id)
		FROM wordpress_event_feed_identities i
		LEFT JOIN wordpress_event_feed_imports f ON f.site_id=i.site_id AND f.host_id=i.host_id
		LEFT JOIN content_items c ON c.site_id=i.site_id AND c.content_id=i.content_id AND c.type_id=f.type_id
		LEFT JOIN wordpress_import_items m ON m.content_id=i.content_id AND m.site_id=i.site_id AND m.source_key=f.source_key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var guid, atom string
		var owned bool
		if err := rows.Scan(&guid, &atom, &owned); err != nil {
			return err
		}
		if !owned || !ValidWordPressRSSGUID(guid) || !ValidWordPressAtomID(atom) {
			return errors.New("invalid retained WordPress Event feed identity")
		}
	}
	return rows.Err()
}

func (s *Store) verifyWordPressEventBindings(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT e.site_id,e.host_id,e.type_id,e.source_key,e.atom_feed_id,e.field_map,
		(t.type_id IS NOT NULL AND m.type_id IS NULL AND p.site_id IS NULL)
		FROM wordpress_event_feed_imports e
		LEFT JOIN content_types t ON t.site_id=e.site_id AND t.type_id=e.type_id
		LEFT JOIN wordpress_feed_imports m ON m.site_id=e.site_id AND m.host_id=e.host_id AND m.type_id=e.type_id
		LEFT JOIN site_installation p ON p.site_id=e.site_id AND (p.post_type_id=e.type_id OR p.page_type_id=e.type_id)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site, host, kind uuid.UUID
		var source, atom string
		var raw []byte
		var owned bool
		if err := rows.Scan(&site, &host, &kind, &source, &atom, &raw, &owned); err != nil {
			return err
		}
		if !owned || site == uuid.Nil || host == uuid.Nil || kind == uuid.Nil || kind == SectionTypeID(site) ||
			!ValidWordPressSourceKey(source) || !ValidWordPressAtomID(atom) {
			return errors.New("invalid retained WordPress Event feed binding")
		}
		if _, err := DecodeWordPressEventFeedMapping(raw); err != nil {
			return err
		}
	}
	return rows.Err()
}
