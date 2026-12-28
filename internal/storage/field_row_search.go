package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	nethtml "golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const (
	maxPlacedSearchBytes = 32 << 10
	// A TEXT column of MySQL and MariaDB holds one byte less than 64 KiB.
	maxDraftFieldSearchBytes = 64<<10 - 1
)

// draftFieldSearchText extracts plain text (stripping HTML tags from rich text)
// across all text custom fields on a draft revision for Desk search only.
func draftFieldSearchText(values []FieldValue) string {
	if len(values) == 0 {
		return ""
	}
	var text strings.Builder
	for _, value := range values {
		if value.Kind != "text" || value.State != "scalar" || value.Text == nil {
			continue
		}
		raw := strings.TrimSpace(*value.Text)
		if raw == "" {
			continue
		}
		prose := raw
		if strings.ContainsRune(raw, '<') && strings.ContainsRune(raw, '>') {
			prose = stripHTMLForSearch(raw)
		}
		prose = strings.TrimSpace(prose)
		if prose == "" {
			continue
		}
		remaining := maxDraftFieldSearchBytes - text.Len()
		if remaining <= 0 {
			break
		}
		if text.Len() > 0 {
			text.WriteByte('\n')
			remaining--
		}
		if len(prose) > remaining {
			text.WriteString(searchFieldPrefix(prose, remaining))
			break
		}
		text.WriteString(prose)
	}
	return text.String()
}

func stripHTMLForSearch(raw string) string {
	z := nethtml.NewTokenizer(strings.NewReader(raw))
	var out strings.Builder
	skipDepth := 0
	for {
		tt := z.Next()
		switch tt {
		case nethtml.ErrorToken:
			return out.String()
		case nethtml.StartTagToken:
			name, _ := z.TagName()
			tag := strings.ToLower(string(name))
			if tag == "script" || tag == "style" {
				skipDepth++
			} else if out.Len() > 0 {
				out.WriteByte(' ')
			}
		case nethtml.EndTagToken:
			name, _ := z.TagName()
			tag := strings.ToLower(string(name))
			if (tag == "script" || tag == "style") && skipDepth > 0 {
				skipDepth--
			} else if out.Len() > 0 {
				out.WriteByte(' ')
			}
		case nethtml.SelfClosingTagToken:
			if out.Len() > 0 {
				out.WriteByte(' ')
			}
		case nethtml.TextToken:
			if skipDepth == 0 {
				out.Write(z.Text())
			}
		}
	}
}

func searchableFieldDefinition(field FieldDefinition, fields map[uuid.UUID]FieldDefinition) bool {
	if !field.VisibleInTheme() || field.Kind != "text" || (field.TextEditor != "" && field.TextEditor != "textarea") {
		return false
	}
	for depth := 0; field.ParentID != uuid.Nil && depth < MaxNestingDepth; depth++ {
		parent, found := fields[field.ParentID]
		if !found || parent.Kind != "container" {
			return false
		}
		if parent.ParentID == uuid.Nil {
			return parent.OneLayout && field.Layout == "layout"
		}
		field = parent
	}
	return false
}

func fieldSearchEnabled(fields []FieldDefinition) bool {
	for _, field := range fields {
		if field.Searchable {
			return true
		}
	}
	return false
}

func fieldSearchBindings(body []byte) map[content.FieldRowBinding]bool {
	if !bytes.Contains(body, []byte(`"field_row_blocks"`)) {
		return nil
	}
	bindings := make(map[content.FieldRowBinding]bool)
	for _, block := range content.PublicBlocks(body) {
		if block.FieldRow != nil {
			bindings[*block.FieldRow] = true
		}
	}
	return bindings
}

// Project only opted-in prose from the selected, revision-local root rows.
// Values are validated and traversed in editorial order before projection.
func fieldRowSearchText(bindings map[content.FieldRowBinding]bool, retained, active []FieldDefinition, values []FieldValue) string {
	if len(bindings) == 0 || !fieldSearchEnabled(retained) || !fieldSearchEnabled(active) {
		return ""
	}
	visible := visibleThemeFields(retained, active)
	for _, field := range active {
		if field.Conditions != "" || visible[field.ID].Conditions != "" {
			delete(visible, field.ID)
		}
	}
	layouts := visibleFlexibleLayouts(visible, active)
	current := make(map[uuid.UUID]bool)
	for _, field := range active {
		if field.Searchable {
			current[field.ID] = true
		}
	}
	roots := make(map[uuid.UUID]bool)
	parents := make(map[uuid.UUID]bool)
	var text strings.Builder
	for _, value := range values {
		field, allowed := visible[value.FieldID]
		if !allowed {
			continue
		}
		if value.ParentID == nil {
			if def := layouts[value.FieldID]; def.OneLayout && def.ParentID == uuid.Nil && value.RowID != nil &&
				bindings[content.FieldRowBinding{FieldID: value.FieldID, RowID: *value.RowID}] {
				roots[value.ID] = true
			}
			continue
		}
		if roots[*value.ParentID] && layouts[value.FieldID].ID != uuid.Nil && value.State == "container" {
			parents[value.ID] = true
			continue
		}
		if !parents[*value.ParentID] {
			continue
		}
		if value.State == "container" {
			parents[value.ID] = true
		}
		if value.Text == nil || !field.Searchable || !current[value.FieldID] {
			continue
		}
		prose := strings.TrimSpace(*value.Text)
		if prose == "" {
			continue
		}
		remaining := maxPlacedSearchBytes - text.Len()
		if text.Len() > 0 && remaining > 0 {
			text.WriteByte('\n')
			remaining--
		}
		if len(prose) > remaining {
			text.WriteString(searchFieldPrefix(prose, remaining))
			break
		}
		text.WriteString(prose)
	}
	return text.String()
}

// searchFieldPrefix is called only when prose exceeds the remaining budget.
func searchFieldPrefix(prose string, remaining int) string {
	for remaining > 0 && !utf8.RuneStart(prose[remaining]) {
		remaining--
	}
	if searchWordPart(prose[remaining:]) {
		for remaining > 0 {
			_, size := utf8.DecodeLastRuneInString(prose[:remaining])
			if !searchWordPart(prose[remaining-size:]) {
				break
			}
			remaining -= size
		}
	}
	return prose[:remaining]
}

func searchWordPart(text string) bool {
	r, size := utf8.DecodeRuneInString(text)
	if r == '\'' || r == '’' || r == 'ʼ' {
		r, _ = utf8.DecodeRuneInString(text[size:])
		return !unsegmentedLetter(r) && (unicode.IsLetter(r) || unicode.IsNumber(r))
	}
	return !unsegmentedLetter(r) && (unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r))
}

func (s *Store) projectPublicationFieldSearch(ctx context.Context, tx *sql.Tx, item PublishedItem, policy int64,
	snapshot Snapshot, body []byte, retained, active []FieldDefinition, loadedValues bool) (placedFieldSearch, error) {
	bindings := fieldSearchBindings(body)
	if len(bindings) == 0 {
		return placedFieldSearch{}, nil
	}
	var err error
	if snapshot.SchemaVersion != policy && !loadedValues {
		retained, err = s.retainedSchema(ctx, tx, item.TypeID, snapshot.SchemaVersion)
		if err != nil {
			return placedFieldSearch{}, err
		}
	}
	if !fieldSearchEnabled(retained) {
		return placedFieldSearch{}, nil
	}
	var values []FieldValue
	if loadedValues {
		values, err = validateValues(retained, snapshot.Values)
	} else {
		values, err = s.revisionThemeValues(ctx, tx, item, retained, "public_field_row_search_values")
	}
	if err != nil {
		return placedFieldSearch{}, err
	}
	return placedFieldSearch{policy: policy, text: fieldRowSearchText(bindings, retained, active, values)}, nil
}

// Called in bounded batches under the type lock, after switching policy.
// Until each document's stamp catches up, its old field text is ineligible.
func (s *Store) refreshPlacedFieldSearch(ctx context.Context, tx *sql.Tx, typeID, contentID uuid.UUID, policy int64,
	active []FieldDefinition, retained map[int64][]FieldDefinition) error {
	item := PublishedItem{ContentID: contentID, TypeID: typeID}
	var body []byte
	var schema, previousPolicy int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT p.title,p.revision,p.publication_generation,a.body,a.schema_version,d.field_policy_version
		FROM published_items p
		JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision AND a.type_id=p.type_id
		JOIN content_search_documents d ON d.content_id=p.content_id AND d.scope='public'
			AND d.revision=p.revision AND d.publication_generation=p.publication_generation
		WHERE p.content_id=? AND p.type_id=? AND p.visibility='public'`), s.id(contentID), s.id(typeID)).
		Scan(&item.Title, &item.Revision, &item.Generation, &body, &schema, &previousPolicy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var placed placedFieldSearch
	bindings := fieldSearchBindings(body)
	if len(bindings) > 0 && fieldSearchEnabled(active) {
		fields, present := retained[schema]
		if !present {
			fields, err = s.retainedSchema(ctx, tx, typeID, schema)
			if err != nil {
				return err
			}
			retained[schema] = fields
		}
		if fieldSearchEnabled(fields) {
			values, err := s.revisionThemeValues(ctx, tx, item, fields, "rebuild_field_row_search_values")
			if err != nil {
				return err
			}
			placed = placedFieldSearch{policy: policy, text: fieldRowSearchText(bindings, fields, active, values)}
		}
	}
	if previousPolicy == 0 && placed.policy == 0 {
		return nil
	}
	return s.writePublicSearchDocument(ctx, tx, item, body, placed, false)
}
