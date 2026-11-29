package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// WalkWordPressEventFeed reads one native public type and its pinned Event
// identities. Only RSS needs the reviewed extra metadata.
func (s *Store) WalkWordPressEventFeed(ctx context.Context, site, host uuid.UUID, source string, rss bool,
	begin func(string) error, emit func(string, FeedEntry) error) error {
	if site == uuid.Nil || host == uuid.Nil || !ValidWordPressSourceKey(source) || begin == nil || emit == nil {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var kind uuid.UUID
	var atomID string
	var raw []byte
	err = tx.QueryRowContext(ctx, s.bind(`SELECT type_id,atom_feed_id,field_map FROM wordpress_event_feed_imports
		WHERE site_id=? AND host_id=? AND source_key=?`), s.id(site), s.id(host), source).Scan(&kind, &atomID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	mapping, err := DecodeWordPressEventFeedMapping(raw)
	if err != nil {
		return err
	}
	limit, mode, _, err := s.publicFeedSettings(ctx, tx, site, host, "")
	if err != nil {
		return err
	}
	items, identities, err := s.eventFeedItems(ctx, tx, site, host, kind, limit, mode == FeedContentLinks)
	if err != nil {
		return err
	}
	if err := begin(atomID); err != nil {
		return err
	}
	if rss && len(items) > 0 {
		var fieldSchema eventFeedFieldSchema
		if len(mapping.Fields) > 0 {
			fieldSchema.activeVersion, fieldSchema.active, err = s.eventActiveSchema(ctx, tx, site, kind)
			if err != nil {
				return err
			}
		}
		for _, item := range items {
			meta, err := s.eventFeedDetails(ctx, tx, item, &fieldSchema, mapping)
			if err != nil {
				return err
			}
			identity := identities[item.ContentID]
			identity.Event = &meta
			identities[item.ContentID] = identity
		}
	}
	if err := s.emitFeedEntries(ctx, tx, site, host, "", mode, items, identities, emit); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) eventFeedItems(ctx context.Context, tx *sql.Tx, site, host, kind uuid.UUID, limit int, omitExcerpt bool) ([]PublishedItem, map[uuid.UUID]FeedEntry, error) {
	projection := archiveColumnsSQL
	if omitExcerpt {
		projection = archiveLinkColumnsSQL
	}
	query := projection + `,COALESCE(fi.rss_guid,''),COALESCE(fi.rss_permalink,FALSE),COALESCE(fi.atom_id,'')
		FROM published_items p LEFT JOIN wordpress_event_feed_identities fi
		ON fi.content_id=p.content_id AND fi.site_id=p.site_id AND fi.host_id=p.host_id
		WHERE p.site_id=? AND p.visibility='public'` + archiveActiveTypeSQL + archiveHostSQL + ` AND p.type_id=?
		AND EXISTS (SELECT 1 FROM content_items item WHERE item.content_id=p.content_id AND item.site_id=p.site_id
			AND item.publication_generation=p.publication_generation AND NOT item.trashed)
		AND (fi.content_id IS NOT NULL OR NOT EXISTS (
			SELECT 1 FROM wordpress_import_items w WHERE w.content_id=p.content_id AND w.site_id=p.site_id))` + searchableType + archiveOrderSQL
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(site), s.id(host), s.id(kind), limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items, identities := make([]PublishedItem, 0, limit), make(map[uuid.UUID]FeedEntry, limit)
	for rows.Next() {
		var item PublishedItem
		var identity FeedEntry
		if err := scanPublishedItem(rows, &item, &identity.RSSGUID, &identity.RSSPermalink, &identity.AtomID); err != nil {
			return nil, nil, err
		}
		items = append(items, item)
		identities[item.ContentID] = identity
	}
	return items, identities, rows.Err()
}

type eventFeedFieldSchema struct {
	activeVersion, retainedVersion int64
	active, retained               []FieldDefinition
}

func (s *Store) eventFeedDetails(ctx context.Context, tx *sql.Tx, item PublishedItem, schemas *eventFeedFieldSchema,
	mapping WordPressEventFeedMapping) (WordPressEventFeedDetails, error) {
	var result WordPressEventFeedDetails
	values, err := s.eventFeedFieldValues(ctx, tx, item, schemas, mapping.Fields)
	if err != nil {
		return result, err
	}
	value := func(key string) string {
		v := values[key]
		if v.Text != nil {
			return eventFeedText(*v.Text)
		}
		if v.Date != nil {
			return *v.Date
		}
		return ""
	}
	result.StartDate, result.StartTime, result.Timezone, result.EndTime = value("start_date"), value("start_time"), value("timezone"), value("end_time")
	result.Language = eventFeedLanguage(value("language"))
	result.Open = value("status") == "open" || (values["status"].Boolean != nil && *values["status"].Boolean)
	if venue := values["venue_enabled"].Boolean; venue != nil && *venue {
		result.Venue = &WordPressEventVenue{
			Name: value("venue"), Address: value("address"), City: value("city"), State: value("state"), ZIP: value("zip"), Country: value("country"),
		}
	}
	result.Product, result.TrainingCategory, err = s.eventFeedTermLabels(ctx, tx, item, mapping)
	return result, err
}

func (s *Store) eventFeedFieldValues(ctx context.Context, tx *sql.Tx, item PublishedItem, schemas *eventFeedFieldSchema,
	mapping map[string]uuid.UUID) (map[string]FieldValue, error) {
	if len(mapping) == 0 {
		return nil, nil
	}
	var schemaVersion int64
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT schema_version,fields FROM article_revisions WHERE content_id=? AND revision=? AND type_id=?`),
		s.id(item.ContentID), item.Revision, s.id(item.TypeID)).Scan(&schemaVersion, &raw)
	if err != nil {
		return nil, err
	}
	retained := schemas.active
	if schemaVersion != schemas.activeVersion {
		if schemaVersion != schemas.retainedVersion {
			schemas.retained, err = s.retainedSchema(ctx, tx, item.TypeID, schemaVersion)
			if err != nil {
				return nil, err
			}
			schemas.retainedVersion = schemaVersion
		}
		retained = schemas.retained
	}
	active := make(map[uuid.UUID]FieldDefinition, len(schemas.active))
	for _, field := range schemas.active {
		active[field.ID] = field
	}
	allowed := make(map[uuid.UUID][]string, len(mapping))
	for _, field := range retained {
		current := active[field.ID]
		if current.Kind != field.Kind {
			continue
		}
		for name, id := range mapping {
			if id == field.ID && eventFieldKind(name, field) && eventFieldKind(name, current) {
				allowed[id] = append(allowed[id], name)
			}
		}
	}
	if len(allowed) == 0 {
		return nil, nil
	}
	values, err := decodeFieldValues(raw)
	if err != nil {
		return nil, err
	}
	values, err = validateValues(retained, values)
	if err != nil {
		return nil, err
	}
	out := make(map[string]FieldValue, len(mapping))
	for _, v := range values {
		if v.ParentID == nil && v.State == "scalar" {
			for _, name := range allowed[v.FieldID] {
				out[name] = v
			}
		}
	}
	return out, nil
}

func (s *Store) eventFeedTermLabels(ctx context.Context, tx *sql.Tx, item PublishedItem, mapping WordPressEventFeedMapping) (string, string, error) {
	terms := append(append([]uuid.UUID{}, mapping.ProductTerms...), mapping.TrainingCategoryTerms...)
	if len(terms) == 0 {
		return "", "", nil
	}
	args := []any{s.id(item.SiteID), s.id(item.ContentID), item.Revision, item.Locale}
	for _, id := range terms {
		args = append(args, s.id(id))
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT l.term_id,l.label FROM term_assignments a
		JOIN taxonomy_localizations l ON l.site_id=a.site_id AND l.term_id=a.term_id
		WHERE a.site_id=? AND a.content_id=? AND a.revision=? AND l.locale=? AND a.term_id IN (`+
		strings.Repeat("?,", len(terms)-1)+"?)"), args...)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	labels := make(map[uuid.UUID]string)
	for rows.Next() {
		var id uuid.UUID
		var label string
		if err := rows.Scan(&id, &label); err != nil {
			return "", "", err
		}
		labels[id] = eventFeedText(label)
	}
	labelFor := func(ids []uuid.UUID) string {
		for _, id := range ids {
			if label := labels[id]; label != "" {
				return label
			}
		}
		return ""
	}
	return labelFor(mapping.ProductTerms), labelFor(mapping.TrainingCategoryTerms), rows.Err()
}
