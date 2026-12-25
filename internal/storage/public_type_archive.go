package storage

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// PublicArchiveChoice describes a public filter menu without private field metadata.
type PublicArchiveChoice struct {
	Key     string        `json:"key"`
	Label   string        `json:"label"`
	Options []FieldChoice `json:"options"`
}

// PublicTypeCollection keeps cards and their current public choice declarations
// in the same read snapshot; private field definitions never leave storage.
type PublicTypeCollection struct {
	Label   string
	Items   []PublishedItem
	Choices []PublicArchiveChoice
	Policy  int64
}

// ListPublishedType resolves canonical publications in one snapshot.
// Explicit archives can render before their first publication.
func (s *Store) ListPublishedType(ctx context.Context, q ArchiveQuery, namespace, key string) (string, []PublishedItem, error) {
	page, err := s.listPublishedTypeCollection(ctx, q, namespace, key, false)
	return page.Label, page.Items, err
}

// ReadPublishedTypeCollection shares the native archive selection and visibility
// gates, and includes only public, filterable choice declarations.
func (s *Store) ReadPublishedTypeCollection(ctx context.Context, q ArchiveQuery, namespace, key string) (PublicTypeCollection, error) {
	return s.listPublishedTypeCollection(ctx, q, namespace, key, true)
}

func (s *Store) listPublishedTypeCollection(ctx context.Context, q ArchiveQuery, namespace, key string, includeChoices bool) (PublicTypeCollection, error) {
	if q.RelatedTo != uuid.Nil && (q.Limit < 2 || q.After != nil || q.AttachedPage || q.ArchiveSlug != "") {
		return PublicTypeCollection{}, ErrInvalid
	}
	if q.SiteID == uuid.Nil || q.HostID == uuid.Nil || q.TypeID != uuid.Nil || q.Filter != nil ||
		len(namespace) == 0 || len(namespace) > 64 || len(key) == 0 || len(key) > 64 || !portableText(namespace+key) {
		return PublicTypeCollection{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PublicTypeCollection{}, err
	}
	defer tx.Rollback()
	var registeredNamespace, registeredKey, label string
	const query = `SELECT type_id,namespace,api_key,label FROM content_types
		WHERE site_id=? AND namespace=? AND api_key=? AND provisioning_state='active'`
	started := time.Now()
	err = tx.QueryRowContext(ctx, s.bind(query),
		s.id(q.SiteID), namespace, key).Scan(&q.TypeID, &registeredNamespace, &registeredKey, &label)
	diagnostics.SQL(ctx, "public_archive_type", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicTypeCollection{}, ErrNotFound
	}
	if err != nil {
		return PublicTypeCollection{}, err
	}
	// Some registry collations ignore trailing spaces. Route identities are exact.
	if registeredNamespace != namespace || registeredKey != key {
		return PublicTypeCollection{}, ErrNotFound
	}
	q.typedArchive = true
	explicit := q.ArchiveSlug != "" || q.AttachedPage
	if explicit {
		slot, err := s.archiveGardenSlot(ctx, tx, q.SiteID, q.HostID)
		if err != nil {
			return PublicTypeCollection{}, err
		}
		archive, err := scanTypeArchive(tx.QueryRowContext(ctx, s.bind(typeArchiveColumns+
			` WHERE t.site_id=? AND t.type_id=? AND t.provisioning_state='active'`), s.id(slot), s.id(q.SiteID), s.id(q.TypeID)))
		if err != nil {
			return PublicTypeCollection{}, err
		}
		if !archive.Enabled || q.ArchiveSlug != "" && q.ArchiveSlug != archive.Slug {
			return PublicTypeCollection{}, ErrNotFound
		}
	}
	probe := q
	probe.After, probe.Limit, probe.omitExcerpt = nil, 1, true
	var policy int64
	var active []FieldDefinition
	if len(q.ChoiceFilters) != 0 {
		if !explicit {
			// Resolve public visibility before inspecting the schema of a
			// conventional archive whose type may contain only private items.
			public, err := s.listPublished(ctx, probe, uuid.Nil, tx, nil)
			if err != nil {
				return PublicTypeCollection{}, err
			}
			if len(public) == 0 {
				return PublicTypeCollection{}, ErrNotFound
			}
		}
		policy, active, err = s.archiveFieldPolicy(ctx, tx, q)
		if err != nil {
			return PublicTypeCollection{}, err
		}
		q.Filter, err = archiveChoiceFilter(active, q.ChoiceFilters, q.PublicAPIOnly)
		if err != nil {
			return PublicTypeCollection{}, err
		}
		q.choiceFields = active
		q.choiceSchemas, err = s.archiveChoiceSchemas(ctx, tx, q, policy)
		if err != nil {
			return PublicTypeCollection{}, err
		}
	}
	rows, err := s.listPublished(ctx, q, uuid.Nil, tx, nil)
	if err != nil {
		return PublicTypeCollection{}, err
	}
	if len(rows) == 0 && !explicit && q.Filter == nil {
		if q.After == nil {
			return PublicTypeCollection{}, ErrNotFound
		}
		public, err := s.listPublished(ctx, probe, uuid.Nil, tx, nil)
		if err != nil {
			return PublicTypeCollection{}, err
		}
		if len(public) == 0 {
			return PublicTypeCollection{}, ErrNotFound
		}
	}
	// Establish type eligibility before excluding the source so a one-item
	// type still produces an available, empty related collection.
	if q.RelatedTo != uuid.Nil {
		rows = slices.DeleteFunc(rows, func(row PublishedItem) bool { return row.ContentID == q.RelatedTo })
		rows = rows[:min(len(rows), q.Limit-1)]
	}
	if len(rows) != 0 || includeChoices {
		if policy == 0 {
			policy, active, err = s.archiveFieldPolicy(ctx, tx, q)
			if err != nil {
				return PublicTypeCollection{}, err
			}
		}
		if err := s.loadArchiveCards(ctx, tx, q, rows, policy, active); err != nil {
			return PublicTypeCollection{}, err
		}
	}
	choices := []PublicArchiveChoice{}
	if includeChoices {
		for _, field := range active {
			allowed := field.VisibleInTheme()
			if q.PublicAPIOnly {
				allowed = field.VisibleInPublicAPI()
			}
			if field.ParentID != uuid.Nil || field.Kind != "text" || !allowed || !field.Filterable || field.Choices == "" {
				continue
			}
			options, err := field.Choices.Options()
			if err != nil {
				return PublicTypeCollection{}, err
			}
			choices = append(choices, PublicArchiveChoice{Key: field.Key, Label: field.Label, Options: options})
		}
	}
	if err := tx.Commit(); err != nil {
		return PublicTypeCollection{}, err
	}
	return PublicTypeCollection{Label: label, Items: rows, Choices: choices, Policy: policy}, nil
}

func (s *Store) archiveFieldPolicy(ctx context.Context, tx *sql.Tx, q ArchiveQuery) (int64, []FieldDefinition, error) {
	var version int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT active_schema_version FROM content_types WHERE type_id=? AND site_id=?`),
		s.id(q.TypeID), s.id(q.SiteID)).Scan(&version)
	if err != nil {
		return 0, nil, err
	}
	active, err := s.retainedSchema(ctx, tx, q.TypeID, version)
	return version, active, err
}

func archiveChoiceFilter(fields []FieldDefinition, selected map[string]string, publicAPIOnly bool) (*FilterExpr, error) {
	// A conjunction uses one of the typed compiler's 64 nodes.
	if len(selected) > 63 {
		return nil, ErrInvalid
	}
	eligible := make(map[string]FieldDefinition)
	for _, field := range fields {
		allowed := field.VisibleInTheme()
		if publicAPIOnly {
			allowed = field.VisibleInPublicAPI()
		}
		if field.ParentID == uuid.Nil && field.Kind == "text" && allowed && field.Filterable && field.Choices != "" {
			eligible[field.Key] = field
		}
	}
	expr := &FilterExpr{Op: "and", Children: make([]FilterExpr, 0, len(selected))}
	for _, key := range slices.Sorted(maps.Keys(selected)) {
		field, ok := eligible[key]
		if !ok {
			return nil, ErrInvalid
		}
		options, err := field.Choices.Options()
		if err != nil {
			return nil, err
		}
		value := selected[key]
		if !slices.ContainsFunc(options, func(option FieldChoice) bool { return option.Value == value }) {
			return nil, ErrInvalid
		}
		expr.Children = append(expr.Children, FilterExpr{Op: "eq", FieldID: field.ID, Value: value})
	}
	return expr, nil
}

// A publication captured while a field was private must not start matching
// public filters merely because the current schema now exposes that field.
func (s *Store) archiveChoiceSchemas(ctx context.Context, tx *sql.Tx, q ArchiveQuery, policy int64) ([]int64, error) {
	// Reuse the public API's bound and exact live host/locale selection. Retained
	// schemas with no current publication must not add work or SQL parameters.
	versions, err := s.publicFieldSchemaVersions(ctx, tx, PublicContentQuery{
		SiteID: q.SiteID, HostID: q.HostID, Locale: q.Locale,
	}, q.TypeID)
	if err != nil {
		return nil, err
	}
	eligible := make([]int64, 0, len(versions))
	for _, version := range versions {
		if version > policy {
			continue
		}
		fields := q.choiceFields
		if version != policy {
			fields, err = s.retainedSchema(ctx, tx, q.TypeID, version)
			if err != nil {
				return nil, err
			}
		}
		visible := visibleThemeFields(fields, q.choiceFields)
		var publicAPI map[uuid.UUID]bool
		if q.PublicAPIOnly {
			publicAPI = visiblePublicAPIFields(visible, q.choiceFields)
		}
		compatible := true
		for _, filter := range q.Filter.Children {
			field, ok := visible[filter.FieldID]
			selected, keyMatches := q.ChoiceFilters[field.Key]
			if !ok || !keyMatches || selected != filter.Value || (q.PublicAPIOnly && !publicAPI[filter.FieldID]) {
				compatible = false
				break
			}
		}
		if compatible {
			eligible = append(eligible, version)
		}
	}
	return eligible, nil
}

func (s *Store) loadArchiveCards(ctx context.Context, tx *sql.Tx, q ArchiveQuery, items []PublishedItem, policy int64, active []FieldDefinition) error {
	retained := map[int64][]FieldDefinition{policy: active}
	fieldColumn := "NULL"
	if len(visibleThemeFields(active, active)) != 0 {
		fieldColumn = "a.fields"
	}
	var addrPolicy address.Policy
	var addrLoaded bool
	// Keep the number of potentially large revision field documents buffered
	// at one time independent of the archive page size.
	for batch := range slices.Chunk(items, 8) {
		if err := s.loadArchiveCardBatch(ctx, tx, q, batch, policy, active, retained, fieldColumn, &addrPolicy, &addrLoaded); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) loadArchiveCardBatch(ctx context.Context, tx *sql.Tx, q ArchiveQuery, items []PublishedItem, policy int64,
	active []FieldDefinition, retained map[int64][]FieldDefinition, fieldColumn string, addrPolicy *address.Policy, addrLoaded *bool) error {
	query := `SELECT p.content_id,a.schema_version,` + fieldColumn + `,f.version_id,COALESCE(f.width,0),COALESCE(f.height,0),COALESCE(f.media_type,''),COALESCE(ft.alt,''),COALESCE(ft.caption,'')
		FROM published_items p
		JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
		LEFT ` + featuredRenditionJoin + `
		LEFT JOIN media_texts ft ON ft.site_id=f.site_id AND ft.version_id=f.version_id AND ft.locale=p.locale
		WHERE p.site_id=? AND p.content_id IN (` + strings.Repeat("?,", len(items)-1) + "?)"
	args := []any{s.id(q.SiteID)}
	type card struct {
		schema  int64
		raw     []byte
		visible map[uuid.UUID]FieldDefinition
		values  []FieldValue
	}
	cards := make(map[uuid.UUID]card, len(items))
	index := make(map[uuid.UUID]*PublishedItem, len(items))
	for i := range items {
		item := &items[i]
		item.PublishedCard = &PublishedCard{}
		index[item.ContentID] = item
		args = append(args, s.id(item.ContentID))
	}
	started := time.Now()
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	diagnostics.SQL(ctx, "public_archive_cards", query, started)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var cover uuid.NullUUID
		var width, height int
		var mediaType, alt, caption string
		var data card
		if err := rows.Scan(&id, &data.schema, &data.raw, &cover, &width, &height, &mediaType, &alt, &caption); err != nil {
			return err
		}
		if cover.Valid {
			item := index[id]
			item.FeaturedImageURL = content.FeaturedImagePath(id, cover.UUID, mediaType)
			item.FeaturedImageWidth, item.FeaturedImageHeight = width, height
			item.FeaturedImageAlt, item.FeaturedImageCaption = alt, caption
		}
		cards[id] = data
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if fieldColumn == "NULL" {
		return nil
	}
	targets := newArticleTargets()
	for i := range items {
		item := &items[i]
		data := cards[item.ContentID]
		fields, ok := retained[data.schema]
		if !ok {
			fields, err = s.retainedSchema(ctx, tx, q.TypeID, data.schema)
			if err != nil {
				return err
			}
			retained[data.schema] = fields
		}
		visible := visibleThemeFields(fields, active)
		for _, current := range active {
			if field, ok := visible[current.ID]; ok && field.Key != current.Key {
				delete(visible, current.ID)
			}
		}
		if len(visible) == 0 {
			continue
		}
		values, err := decodeFieldValues(data.raw)
		if err != nil {
			return err
		}
		values, err = validateValues(fields, values)
		if err != nil {
			return err
		}
		targets.collect(visible, values)
		data.raw, data.visible, data.values = nil, visible, values
		cards[item.ContentID] = data
	}
	// All cards share one archive snapshot, host and locale. Each card
	// still applies its own retained field policy and reference order.
	if len(targets.strict) > 0 {
		if !*addrLoaded {
			var err error
			*addrPolicy, err = s.addressPolicy(ctx, tx, q.SiteID, q.HostID)
			if err != nil {
				return err
			}
			*addrLoaded = true
		}
		if err := s.resolveArticleTargetsWithPolicy(ctx, tx, items[0], &targets, *addrPolicy); err != nil {
			return err
		}
	}
	for i := range items {
		item := &items[i]
		data := cards[item.ContentID]
		if len(data.visible) == 0 {
			continue
		}
		item.Fields, err = s.projectRevisionThemeFields(ctx, tx, *item, data.schema, policy, data.visible, active, data.values, targets)
		if err != nil {
			return err
		}
	}
	return nil
}
