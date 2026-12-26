package storage

import (
	"cmp"
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const renderFieldsSQL = `SELECT fields FROM article_revisions WHERE content_id=? AND revision=? AND type_id=?`

const publicArticleTargetJoins = `
			JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
				AND r.normalized_path=p.canonical_path AND r.kind='canonical'
			JOIN content_items i ON i.content_id=p.content_id AND i.site_id=p.site_id AND i.trashed=FALSE
			JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id AND t.provisioning_state='active'`

// openCrossGardenHostSQL allows public article links to resolve across gardens of the
// same site when the target garden (and its parent, if nested) is open. Closed or separate
// gardens disappear from links on other gardens immediately.
const openCrossGardenHostSQL = `(p.host_id=? OR EXISTS (
				SELECT 1 FROM gardens g
				LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
				WHERE g.site_id=p.site_id AND g.garden_id=p.host_id
					AND g.state='open' AND (gp.garden_id IS NULL OR gp.state='open')
			))`

const publicArticleTargetPredicate = `
			WHERE p.site_id=? AND ` + openCrossGardenHostSQL + ` AND p.locale=? AND p.visibility='public' AND p.content_id IN (`

func (s *Store) cachedHostAddressPolicy(ctx context.Context, tx *sql.Tx, site, targetHost uuid.UUID, policies map[uuid.UUID]address.Policy) (address.Policy, error) {
	if p, ok := policies[targetHost]; ok {
		return p, nil
	}
	p, err := s.addressPolicy(ctx, tx, site, targetHost)
	if err != nil {
		return address.Policy{}, err
	}
	policies[targetHost] = p
	return p, nil
}

func (s *Store) loadThemeFields(ctx context.Context, tx *sql.Tx, gate PublicRenderGate) (content.ThemeFields, error) {
	return s.loadRevisionThemeFields(ctx, tx, gate.Item, gate.SchemaVersion, gate.FieldPolicyVersion, "public_revision_fields")
}

func (s *Store) loadRevisionThemeFields(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64, diagnostic string) (content.ThemeFields, error) {
	retained, active, err := s.themeFieldSchemas(ctx, tx, item.TypeID, schemaVersion, policyVersion)
	if err != nil {
		return nil, err
	}
	visible := visibleThemeFields(retained, active)
	if len(visible) == 0 {
		return nil, nil
	}
	values, err := s.revisionThemeValues(ctx, tx, item, retained, diagnostic)
	if err != nil {
		return nil, err
	}
	links, err := s.themeArticleLinks(ctx, tx, item, visible, values)
	if err != nil {
		return nil, err
	}
	return s.projectRevisionThemeFields(ctx, tx, item, schemaVersion, policyVersion, visible, active, values, links)
}

func (s *Store) loadPreviewThemeFields(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64, access Access) (content.ThemeFields, []PreviewUnpublishedLink, error) {
	retained, active, err := s.themeFieldSchemas(ctx, tx, item.TypeID, schemaVersion, policyVersion)
	if err != nil {
		return nil, nil, err
	}
	visible := visibleThemeFields(retained, active)
	if len(visible) == 0 {
		return nil, nil, nil
	}
	values, err := s.revisionThemeValues(ctx, tx, item, retained, "preview_revision_fields")
	if err != nil {
		return nil, nil, err
	}
	links, err := s.themeArticleLinks(ctx, tx, item, visible, values)
	if err != nil {
		return nil, nil, err
	}
	fields, err := s.projectRevisionThemeFields(ctx, tx, item, schemaVersion, policyVersion, visible, active, values, links)
	if err != nil {
		return nil, nil, err
	}
	omitted, err := s.collectPreviewUnpublishedLinks(ctx, tx, item.SiteID, visible, values, links, access)
	if err != nil {
		return nil, nil, err
	}
	return fields, omitted, nil
}

func (s *Store) collectPreviewUnpublishedLinks(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, visible map[uuid.UUID]FieldDefinition, values []FieldValue, links articleTargets, access Access) ([]PreviewUnpublishedLink, error) {
	var missingIDs []uuid.UUID
	seen := make(map[uuid.UUID]bool)
	for _, v := range values {
		f := visible[v.FieldID]
		if v.Reference == nil || !f.ReferenceList || f.ReferenceEditor != "article" {
			continue
		}
		ref := *v.Reference
		if seen[ref] {
			continue
		}
		resolved := links.strict[ref].URL != ""
		if !resolved && f.FallbackDefaultLocale {
			resolved = links.fallback[ref].URL != ""
		}
		if !resolved {
			seen[ref] = true
			missingIDs = append(missingIDs, ref)
		}
	}
	if len(missingIDs) == 0 {
		return nil, nil
	}
	byID := make(map[uuid.UUID]PreviewUnpublishedLink, len(missingIDs))
	for batch := range slices.Chunk(missingIDs, 200) {
		query := `SELECT i.content_id,i.garden_id,i.locale,i.type_id,i.owner_id,a.title
			FROM content_items i
			JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
			WHERE i.site_id=? AND i.content_id IN (` + strings.Repeat("?,", len(batch)-1) + "?)"
		args := make([]any, 0, len(batch)+1)
		args = append(args, s.id(siteID))
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var cid, gardenID, typeID, ownerID uuid.UUID
			var locale, title string
			if err := rows.Scan(&cid, &gardenID, &locale, &typeID, &ownerID, &title); err != nil {
				rows.Close()
				return nil, err
			}
			entry := PreviewUnpublishedLink{ContentID: cid}
			if access.Item(CapReadDraft, Target{GardenID: gardenID, Locale: locale, TypeID: typeID, OwnerID: ownerID}) {
				entry.Locale = locale
				entry.Title = strings.TrimSpace(title)
			}
			byID[cid] = entry
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	out := make([]PreviewUnpublishedLink, 0, len(missingIDs))
	for _, id := range missingIDs {
		if entry, ok := byID[id]; ok {
			out = append(out, entry)
		} else {
			out = append(out, PreviewUnpublishedLink{ContentID: id})
		}
	}
	return out, nil
}

func (s *Store) projectRevisionThemeFields(ctx context.Context, tx *sql.Tx, item PublishedItem, schemaVersion, policyVersion int64,
	visible map[uuid.UUID]FieldDefinition, active []FieldDefinition, values []FieldValue, links articleTargets) (content.ThemeFields, error) {
	var err error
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
	videos, err := s.themeVideos(ctx, tx, item, visible, values)
	if err != nil {
		return nil, err
	}
	return projectThemeFields(visible, values, themeReferences{
		articles:         links.strict,
		fallbackArticles: links.fallback,
		images:           images,
		videos:           videos,
		layouts:          visibleFlexibleLayouts(visible, active),
		publicAPI:        visiblePublicAPIFields(visible, active),
	}), nil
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
	if !slices.ContainsFunc(fields, func(f FieldDefinition) bool {
		return f.ReferenceList && f.ReferenceEditor == "article" && f.VisibleInTheme()
	}) {
		return false
	}
	visible := visibleThemeFields(fields, fields)
	return slices.ContainsFunc(values, func(v FieldValue) bool {
		f := visible[v.FieldID]
		return v.Reference != nil && f.ReferenceList && f.ReferenceEditor == "article"
	})
}

func (s *Store) themeArticleLinks(ctx context.Context, tx *sql.Tx, item PublishedItem, visible map[uuid.UUID]FieldDefinition, values []FieldValue) (articleTargets, error) {
	targets := newArticleTargets()
	targets.collect(visible, values)
	if err := s.resolveArticleTargets(ctx, tx, item, &targets); err != nil {
		return articleTargets{}, err
	}
	return targets, nil
}

type articleTargets struct {
	strict      map[uuid.UUID]content.ArticleLink
	fallbackIDs map[uuid.UUID]bool
	fallback    map[uuid.UUID]content.ArticleLink
}

func newArticleTargets() articleTargets {
	return articleTargets{strict: make(map[uuid.UUID]content.ArticleLink)}
}

func (targets *articleTargets) collect(visible map[uuid.UUID]FieldDefinition, values []FieldValue) {
	for _, v := range values {
		f := visible[v.FieldID]
		if v.Reference != nil && f.ReferenceList && f.ReferenceEditor == "article" {
			targets.strict[*v.Reference] = content.ArticleLink{}
			if f.FallbackDefaultLocale {
				if targets.fallbackIDs == nil {
					targets.fallbackIDs = make(map[uuid.UUID]bool)
				}
				targets.fallbackIDs[*v.Reference] = true
			}
		}
	}
}

// Resolve unique IDs within one render snapshot and public site, host and
// language. The value tree supplies editorial order independently of SQL.
// Fields opting into FallbackDefaultLocale resolve missing targets to a
// same-locale sibling translation or the host's default-locale edition.
func (s *Store) resolveArticleTargets(ctx context.Context, tx *sql.Tx, item PublishedItem, links *articleTargets) error {
	if len(links.strict) == 0 {
		return nil
	}
	policy, err := s.addressPolicy(ctx, tx, item.SiteID, item.HostID)
	if err != nil {
		return err
	}
	return s.resolveArticleTargetsWithPolicy(ctx, tx, item, links, policy)
}

func (s *Store) resolveArticleTargetsWithPolicy(ctx context.Context, tx *sql.Tx, item PublishedItem, links *articleTargets, policy address.Policy) error {
	if len(links.strict) == 0 {
		return nil
	}
	policies := map[uuid.UUID]address.Policy{item.HostID: policy}
	ids := slices.Collect(maps.Keys(links.strict))
	for batch := range slices.Chunk(ids, 200) {
		query := `SELECT p.content_id,p.host_id,p.title,p.canonical_path FROM published_items p` + publicArticleTargetJoins +
			publicArticleTargetPredicate + strings.Repeat("?,", len(batch)-1) + "?)"
		args := []any{s.id(item.SiteID), s.id(item.HostID), item.Locale}
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		started := time.Now()
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		diagnostics.SQL(ctx, "public_article_field_targets", query, started)
		if err != nil {
			return err
		}
		type targetRow struct {
			id     uuid.UUID
			hostID uuid.UUID
			title  string
			path   string
		}
		var fetched []targetRow
		for rows.Next() {
			var r targetRow
			if err := rows.Scan(&r.id, &r.hostID, &r.title, &r.path); err != nil {
				rows.Close()
				return err
			}
			fetched = append(fetched, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, r := range fetched {
			targetPolicy, err := s.cachedHostAddressPolicy(ctx, tx, item.SiteID, r.hostID, policies)
			if err != nil {
				return err
			}
			if href, ok := targetPolicy.PublicHref(r.path); ok {
				links.strict[r.id] = content.ArticleLink{Title: r.title, URL: href}
			}
		}
	}
	if len(links.fallbackIDs) == 0 {
		return nil
	}
	missing := make([]uuid.UUID, 0, len(links.fallbackIDs))
	for id := range links.fallbackIDs {
		if links.strict[id].URL == "" {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	defaultLocale := policy.DefaultLocale
	links.fallback = make(map[uuid.UUID]content.ArticleLink, len(missing))
	for batch := range slices.Chunk(missing, 200) {
		query := `SELECT src.content_id,p.host_id,p.locale,p.title,p.canonical_path
			FROM content_items src
			JOIN content_items sibling ON sibling.site_id=src.site_id
				AND sibling.translation_group_id=src.translation_group_id
				AND sibling.trashed=FALSE
			JOIN published_items p ON p.site_id=sibling.site_id
				AND p.content_id=sibling.content_id
				AND ` + openCrossGardenHostSQL + ` AND p.visibility='public' AND p.locale IN (?,?)` +
			publicArticleTargetJoins +
			` WHERE src.site_id=? AND src.trashed=FALSE AND src.content_id IN (` + strings.Repeat("?,", len(batch)-1) + "?)"
		args := []any{s.id(item.HostID), item.Locale, defaultLocale, s.id(item.SiteID)}
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		started := time.Now()
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		diagnostics.SQL(ctx, "public_article_field_fallback_targets", query, started)
		if err != nil {
			return err
		}
		type fallbackRow struct {
			srcID        uuid.UUID
			hostID       uuid.UUID
			targetLocale string
			title        string
			path         string
		}
		var fetched []fallbackRow
		for rows.Next() {
			var r fallbackRow
			if err := rows.Scan(&r.srcID, &r.hostID, &r.targetLocale, &r.title, &r.path); err != nil {
				rows.Close()
				return err
			}
			fetched = append(fetched, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, r := range fetched {
			targetPolicy, err := s.cachedHostAddressPolicy(ctx, tx, item.SiteID, r.hostID, policies)
			if err != nil {
				return err
			}
			href, ok := targetPolicy.PublicHref(r.path)
			if !ok {
				continue
			}
			resolved := content.ArticleLink{Title: r.title, URL: href}
			if r.targetLocale != item.Locale {
				resolved.Locale = r.targetLocale
			}
			// Prefer a same-locale translation over the default-locale fallback.
			if r.targetLocale == item.Locale || links.fallback[r.srcID].URL == "" {
				links.fallback[r.srcID] = resolved
			}
		}
	}
	return nil
}

// VisibleThemeFields returns the fields public in both the retained revision
// schema and the active schema, matching public page and API rendering.
func VisibleThemeFields(retained, active []FieldDefinition) map[uuid.UUID]FieldDefinition {
	return visibleThemeFields(retained, active)
}

func visibleThemeFields(retained, active []FieldDefinition) map[uuid.UUID]FieldDefinition {
	// A later opt-in cannot disclose values captured under a private policy.
	// A later opt-out suppresses previously public values immediately.
	allowed := make(map[uuid.UUID]FieldDefinition, len(active))
	for _, field := range active {
		if field.VisibleInTheme() && (field.Kind != "reference" || field.ReferenceList || field.ReferenceEditor == "video") {
			allowed[field.ID] = field
		}
	}
	candidates := make(map[uuid.UUID]FieldDefinition, len(retained))
	for _, field := range retained {
		current, ok := allowed[field.ID]
		if field.VisibleInTheme() && ok && current.Kind == field.Kind && current.ParentID == field.ParentID &&
			(field.Kind != "reference" || field.ReferenceList == current.ReferenceList && current.ReferenceEditor == field.ReferenceEditor) {
			if field.TextEditor != current.TextEditor {
				field.TextEditor = ""
			}
			field.FallbackDefaultLocale = current.FallbackDefaultLocale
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

// visiblePublicAPIFields narrows already-theme-visible fields to those whose
// full ancestor path is approved for the public headless API in both the
// retained revision schema and the active schema.
func visiblePublicAPIFields(visible map[uuid.UUID]FieldDefinition, active []FieldDefinition) map[uuid.UUID]bool {
	activeAPI := make(map[uuid.UUID]bool, len(active))
	for _, field := range active {
		if field.VisibleInPublicAPI() {
			activeAPI[field.ID] = true
		}
	}
	candidates := make(map[uuid.UUID]FieldDefinition, len(visible))
	for id, field := range visible {
		if field.VisibleInPublicAPI() && activeAPI[id] {
			candidates[id] = field
		}
	}
	allowed := make(map[uuid.UUID]bool, len(candidates))
	for id, field := range candidates {
		pathAPI := true
		for parent := field.ParentID; parent != uuid.Nil; parent = candidates[parent].ParentID {
			if _, exists := candidates[parent]; !exists {
				pathAPI = false
				break
			}
		}
		if pathAPI {
			allowed[id] = true
		}
	}
	return allowed
}

type themeReferences struct {
	articles         map[uuid.UUID]content.ArticleLink
	fallbackArticles map[uuid.UUID]content.ArticleLink
	images           map[uuid.UUID]content.BlockImage
	videos           map[uuid.UUID]content.BlockVideo
	layouts          map[uuid.UUID]FieldDefinition
	publicAPI        map[uuid.UUID]bool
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
		themeOnly := refs.publicAPI != nil && !refs.publicAPI[definition.ID]
		first := fields[definition.Key] == nil
		if value.State == "container" {
			field, exists := fields[definition.Key]
			if !exists {
				field = &content.ThemeField{Kind: value.Kind, State: value.State, Value: []content.ThemeRow{}, ThemeOnly: themeOnly}
				fields[definition.Key] = field
			}
			rowFields, rowOrder := themeFieldsAt(visible, children, value.ID, refs)
			row := content.ThemeRow{Layout: *value.Layout, Fields: rowFields, Order: rowOrder}
			if value.RowID != nil {
				row.BindRow(*value.RowID)
			}
			if selected := children[value.ID]; refs.layouts[value.FieldID].OneLayout && len(selected) == 1 {
				layout := refs.layouts[selected[0].FieldID]
				if layout.ID != uuid.Nil && selected[0].State == "container" {
					layoutRows := row.Fields[layout.Key].Value.([]content.ThemeRow)
					flexThemeOnly := refs.publicAPI != nil && (!refs.publicAPI[value.FieldID] || !refs.publicAPI[selected[0].FieldID])
					row.Flexible = &content.FlexibleRow{Key: layout.Key, Label: layout.Label, Fields: layoutRows[0].Fields, Order: layoutRows[0].Order, ThemeOnly: flexThemeOnly}
					if definition.ParentID == uuid.Nil && parent == uuid.Nil {
						row.BindRootFlexible(value.FieldID, *value.RowID)
					}
				}
			}
			field.Value = append(field.Value.([]content.ThemeRow), row)
		} else if definition.ReferenceEditor == "video" && value.Reference != nil {
			if video, ok := refs.videos[*value.Reference]; ok {
				fields[definition.Key] = &content.ThemeField{Kind: value.Kind, State: value.State, Value: video, ThemeOnly: themeOnly}
			}
		} else if definition.ReferenceList && value.Reference != nil {
			switch definition.ReferenceEditor {
			case "article":
				link, ok := refs.articles[*value.Reference]
				if (!ok || link.URL == "") && definition.FallbackDefaultLocale {
					link, ok = refs.fallbackArticles[*value.Reference]
				}
				if ok && link.URL != "" {
					appendThemeSelection(fields, definition.Key, value, link, themeOnly)
				}
			case "image":
				if image, ok := refs.images[*value.Reference]; ok {
					appendThemeSelection(fields, definition.Key, value, image, themeOnly)
				}
			}
		} else {
			fields[definition.Key] = &content.ThemeField{Kind: value.Kind, State: value.State, Value: themeScalar(value),
				RichText: definition.TextEditor == "html_source", ThemeOnly: themeOnly}
		}
		if first && fields[definition.Key] != nil {
			order = append(order, definition.Key)
		}
	}
	return fields, order
}

func appendThemeSelection[T content.ArticleLink | content.BlockImage](fields content.ThemeFields, key string, value FieldValue, item T, themeOnly bool) {
	if field := fields[key]; field != nil {
		field.Value = append(field.Value.([]T), item)
	} else {
		fields[key] = &content.ThemeField{Kind: value.Kind, State: value.State, Value: []T{item}, ThemeOnly: themeOnly}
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
