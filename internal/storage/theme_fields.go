package storage

import (
	"cmp"
	"context"
	"database/sql"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/content"
	"pressprout/internal/diagnostics"
)

const renderFieldsSQL = `SELECT fields FROM article_revisions WHERE content_id=? AND revision=? AND type_id=?`

const publicArticleTargetJoins = `
			JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
				AND r.normalized_path=p.canonical_path AND r.kind='canonical'
			JOIN content_items i ON i.content_id=p.content_id AND i.site_id=p.site_id AND i.trashed=FALSE
			JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id AND t.provisioning_state='active'`

const publicArticleTargetPredicate = `
			WHERE p.site_id=? AND p.host_id=? AND p.locale=? AND p.visibility='public' AND p.content_id IN (`

func (s *Store) loadThemeFields(ctx context.Context, tx *sql.Tx, gate PublicRenderGate) (content.ThemeFields, error) {
	return s.loadRevisionThemeFields(ctx, tx, gate.Item, gate.SchemaVersion, gate.FieldPolicyVersion, "public_revision_fields", "")
}

func (s *Store) loadRevisionThemeFields(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64, diagnostic, previewRole string) (content.ThemeFields, error) {
	retained, active, err := s.themeFieldSchemas(ctx, tx, item.TypeID, schemaVersion, policyVersion)
	if err != nil {
		return nil, err
	}
	visible, hidden := previewThemeFields(retained, active, previewRole)
	if len(visible) == 0 {
		return nil, nil
	}
	values, err := s.revisionThemeValues(ctx, tx, item, retained, diagnostic)
	if err != nil {
		return nil, err
	}
	values = omitHiddenFlexibleRows(values, visible, hidden)
	return s.projectRevisionThemeFields(ctx, tx, item, schemaVersion, policyVersion, visible, active, values)
}

func (s *Store) projectRevisionThemeFields(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64,
	visible map[uuid.UUID]FieldDefinition, active []FieldDefinition, values []FieldValue) (content.ThemeFields, error) {
	links, err := s.themeArticleLinks(ctx, tx, item, visible, values)
	if err != nil {
		return nil, err
	}
	var images map[uuid.UUID]content.BlockImage
	if slices.ContainsFunc(values, func(v FieldValue) bool {
		f := visible[v.FieldID]
		return v.Reference != nil && f.ReferenceList && f.ReferenceEditor == "image"
	}) {
		images, err = s.themeGalleryImages(ctx, tx, item, schemaVersion, policyVersion)
		if err != nil {
			return nil, err
		}
	}
	return projectThemeFields(visible, values, themeReferences{articles: links, images: images, layouts: visibleFlexibleLayouts(visible, active)}), nil
}

func previewThemeFields(retained, active []FieldDefinition, role string) (map[uuid.UUID]FieldDefinition, map[uuid.UUID]bool) {
	visible := visibleThemeFields(retained, active)
	if role == "" {
		return visible, nil
	}
	hidden := HiddenEditorialFields(active, role)
	for id := range hidden {
		delete(visible, id)
	}
	return visible, hidden
}

// A typed flexible row represents exactly one layout. If that layout is
// hidden, omit the row itself so the preview does not reveal its occurrence.
func omitHiddenFlexibleRows(values []FieldValue, visible map[uuid.UUID]FieldDefinition, hidden map[uuid.UUID]bool) []FieldValue {
	if len(hidden) == 0 {
		return values
	}
	var omitted map[uuid.UUID]bool
	for i := 1; i < len(values); i++ {
		layout, row := values[i], values[i-1]
		if layout.Layout != nil && *layout.Layout == "layout" && hidden[layout.FieldID] &&
			layout.ParentID != nil && *layout.ParentID == row.ID && visible[row.FieldID].OneLayout {
			if omitted == nil {
				omitted = make(map[uuid.UUID]bool)
			}
			omitted[row.ID] = true
		}
	}
	if len(omitted) == 0 {
		return values
	}
	// Validated values are ordered with parents preceding their descendants.
	return slices.DeleteFunc(values, func(value FieldValue) bool {
		if value.ParentID != nil && omitted[*value.ParentID] {
			omitted[value.ID] = true
		}
		return omitted[value.ID]
	})
}

func (s *Store) themeFieldSchemas(ctx context.Context, tx *sql.Tx, typeID uuid.UUID, schemaVersion, policyVersion int64) ([]FieldDefinition, []FieldDefinition, error) {
	retained, err := s.retainedSchema(ctx, tx, typeID, schemaVersion)
	if err != nil || policyVersion == schemaVersion {
		return retained, retained, err
	}
	active, err := s.retainedSchema(ctx, tx, typeID, policyVersion)
	return retained, active, err
}

func (s *Store) revisionThemeValues(ctx context.Context, tx *sql.Tx, item PublishedItem, retained []FieldDefinition, diagnostic string) ([]FieldValue, error) {
	var raw []byte
	started := time.Now()
	err := tx.QueryRowContext(ctx, s.bind(renderFieldsSQL), s.id(item.ContentID), item.Revision, s.id(item.TypeID)).Scan(&raw)
	diagnostics.SQL(ctx, diagnostic, renderFieldsSQL, started)
	if err != nil {
		return nil, err
	}
	values, err := decodeFieldValues(raw)
	if err != nil {
		return nil, err
	}
	return validateValues(retained, values)
}

// A revision with eligible link fields varies with its locale's public content
// generation, even while all its selected targets are private. Recording this
// at write time keeps ordinary cache hits independent of the field document.
func hasPublicArticleLinks(fields []FieldDefinition, values []FieldValue) bool {
	if !slices.ContainsFunc(fields, func(f FieldDefinition) bool { return f.ReferenceList && f.ReferenceEditor == "article" && f.Public }) {
		return false
	}
	visible := visibleThemeFields(fields, fields)
	return slices.ContainsFunc(values, func(v FieldValue) bool {
		f := visible[v.FieldID]
		return v.Reference != nil && f.ReferenceList && f.ReferenceEditor == "article"
	})
}

// Resolve unique IDs in bounded batches within the render snapshot. The value
// tree supplies the editorial order. SQL supplies only current public titles
// and canonical routes on the same site, public host and language.
func (s *Store) themeArticleLinks(ctx context.Context, tx *sql.Tx, item PublishedItem, visible map[uuid.UUID]FieldDefinition, values []FieldValue) (map[uuid.UUID]content.ArticleLink, error) {
	var ids []uuid.UUID
	links := make(map[uuid.UUID]content.ArticleLink)
	for _, v := range values {
		f := visible[v.FieldID]
		if v.Reference == nil || !f.ReferenceList || f.ReferenceEditor != "article" {
			continue
		}
		if _, exists := links[*v.Reference]; !exists {
			ids = append(ids, *v.Reference)
			links[*v.Reference] = content.ArticleLink{}
		}
	}
	for batch := range slices.Chunk(ids, 200) {
		query := `SELECT p.content_id,p.title,p.canonical_path FROM published_items p` + publicArticleTargetJoins +
			publicArticleTargetPredicate + strings.Repeat("?,", len(batch)-1) + "?)"
		args := []any{s.id(item.SiteID), s.id(item.HostID), item.Locale}
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		started := time.Now()
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		diagnostics.SQL(ctx, "public_article_field_targets", query, started)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id uuid.UUID
			var title, path string
			if err := rows.Scan(&id, &title, &path); err != nil {
				rows.Close()
				return nil, err
			}
			links[id] = content.ArticleLink{Title: title, URL: (&url.URL{Path: path}).EscapedPath()}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return links, nil
}

func visibleThemeFields(retained, active []FieldDefinition) map[uuid.UUID]FieldDefinition {
	// A later opt-in cannot disclose values captured under a private policy.
	// A later opt-out suppresses previously public values immediately.
	allowed := make(map[uuid.UUID]FieldDefinition, len(active))
	for _, field := range active {
		if field.Public && (field.Kind != "reference" || field.ReferenceList) {
			allowed[field.ID] = field
		}
	}
	candidates := make(map[uuid.UUID]FieldDefinition, len(retained))
	for _, field := range retained {
		current, ok := allowed[field.ID]
		if field.Public && ok && current.Kind == field.Kind && current.ParentID == field.ParentID &&
			(field.Kind != "reference" || field.ReferenceList && current.ReferenceEditor == field.ReferenceEditor) {
			if field.TextEditor != current.TextEditor {
				field.TextEditor = ""
			}
			candidates[field.ID] = field
		}
	}
	visible := make(map[uuid.UUID]FieldDefinition, len(candidates))
	for id, field := range candidates {
		pathPublic := true
		for parent := field.ParentID; parent != uuid.Nil; parent = candidates[parent].ParentID {
			if _, exists := candidates[parent]; !exists {
				pathPublic = false
				break
			}
		}
		if pathPublic {
			visible[id] = field
		}
	}
	return visible
}

type themeReferences struct {
	articles map[uuid.UUID]content.ArticleLink
	images   map[uuid.UUID]content.BlockImage
	layouts  map[uuid.UUID]FieldDefinition
}

// Typed flexible rows also require the same container semantics along the
// path in both schemas. The ordinary theme field projection has its own
// retained-schema behavior for containers whose shape later changes.
func visibleFlexibleLayouts(visible map[uuid.UUID]FieldDefinition, active []FieldDefinition) map[uuid.UUID]FieldDefinition {
	if !slices.ContainsFunc(active, func(field FieldDefinition) bool { return field.OneLayout && visible[field.ID].OneLayout }) {
		return nil
	}
	candidates := make(map[uuid.UUID]FieldDefinition)
	for _, current := range active {
		retained := visible[current.ID]
		if retained.Kind == "container" && retained.Layout == current.Layout && retained.OneLayout == current.OneLayout {
			candidates[retained.ID] = retained
		}
	}
	layouts := make(map[uuid.UUID]FieldDefinition, len(candidates))
	for id, field := range candidates {
		pathPublic := true
		for parent := field.ParentID; parent != uuid.Nil; parent = candidates[parent].ParentID {
			if _, exists := candidates[parent]; !exists {
				pathPublic = false
				break
			}
		}
		if pathPublic {
			layouts[id] = field
		}
	}
	return layouts
}

func projectThemeFields(visible map[uuid.UUID]FieldDefinition, values []FieldValue, refs themeReferences) content.ThemeFields {
	fields, _ := projectOrderedThemeFields(visible, values, refs)
	return fields
}

func projectOrderedThemeFields(visible map[uuid.UUID]FieldDefinition, values []FieldValue, refs themeReferences) (content.ThemeFields, []string) {
	children := make(map[uuid.UUID][]FieldValue)
	for _, value := range values {
		if _, ok := visible[value.FieldID]; !ok {
			continue
		}
		parent := uuid.Nil
		if value.ParentID != nil {
			parent = *value.ParentID
		}
		children[parent] = append(children[parent], value)
	}
	for _, siblings := range children {
		slices.SortFunc(siblings, func(a, b FieldValue) int { return cmp.Compare(a.Ordinal, b.Ordinal) })
	}
	return themeFieldsAt(visible, children, uuid.Nil, refs)
}

func themeFieldsAt(visible map[uuid.UUID]FieldDefinition, children map[uuid.UUID][]FieldValue, parent uuid.UUID, refs themeReferences) (content.ThemeFields, []string) {
	fields := make(content.ThemeFields)
	var order []string
	for _, value := range children[parent] {
		definition := visible[value.FieldID]
		first := fields[definition.Key] == nil
		if value.State == "container" {
			field, exists := fields[definition.Key]
			if !exists {
				field = &content.ThemeField{Kind: value.Kind, State: value.State, Value: []content.ThemeRow{}}
				fields[definition.Key] = field
			}
			rowFields, rowOrder := themeFieldsAt(visible, children, value.ID, refs)
			row := content.ThemeRow{Layout: *value.Layout, Fields: rowFields, Order: rowOrder}
			if selected := children[value.ID]; refs.layouts[value.FieldID].OneLayout && len(selected) == 1 {
				layout := refs.layouts[selected[0].FieldID]
				if layout.ID != uuid.Nil && selected[0].State == "container" {
					layoutRows := row.Fields[layout.Key].Value.([]content.ThemeRow)
					row.Flexible = &content.FlexibleRow{Key: layout.Key, Label: layout.Label, Fields: layoutRows[0].Fields, Order: layoutRows[0].Order}
					if definition.ParentID == uuid.Nil && parent == uuid.Nil {
						row.BindRootFlexible(value.FieldID, *value.RowID)
					}
				}
			}
			field.Value = append(field.Value.([]content.ThemeRow), row)
		} else if definition.ReferenceList && value.Reference != nil {
			switch definition.ReferenceEditor {
			case "article":
				if link, ok := refs.articles[*value.Reference]; ok && link.URL != "" {
					appendThemeSelection(fields, definition.Key, value, link)
				}
			case "image":
				if image, ok := refs.images[*value.Reference]; ok {
					appendThemeSelection(fields, definition.Key, value, image)
				}
			}
		} else {
			fields[definition.Key] = &content.ThemeField{Kind: value.Kind, State: value.State, Value: themeScalar(value),
				RichText: definition.TextEditor == "html_source"}
		}
		if first && fields[definition.Key] != nil {
			order = append(order, definition.Key)
		}
	}
	return fields, order
}

func appendThemeSelection[T content.ArticleLink | content.BlockImage](fields content.ThemeFields, key string, value FieldValue, item T) {
	if field := fields[key]; field != nil {
		field.Value = append(field.Value.([]T), item)
	} else {
		fields[key] = &content.ThemeField{Kind: value.Kind, State: value.State, Value: []T{item}}
	}
}

func themeScalar(value FieldValue) any {
	if value.State != "scalar" {
		return nil
	}
	switch value.Kind {
	case "text":
		return *value.Text
	case "integer":
		return *value.Integer
	case "decimal":
		return *value.Decimal
	case "price":
		return content.ThemePrice{Amount: *value.Decimal, Currency: *value.Currency}
	case "boolean":
		return *value.Boolean
	case "date":
		return *value.Date
	case "instant":
		return value.Instant.UTC()
	case "json":
		// Preserve exact numbers and leave contextual escaping to html/template.
		return string(value.JSON)
	default:
		return nil
	}
}
