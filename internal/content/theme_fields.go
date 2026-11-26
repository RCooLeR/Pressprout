package content

import "github.com/google/uuid"

// ThemeFields contains the values approved for a public theme. An omitted key
// is absent. Use `with index .Content.Fields "key"` for an optional value.
// A present field with State "null" is explicitly empty.
type ThemeFields map[string]*ThemeField

// ThemeField retains the schema kind and state while exposing an ordinary Go
// scalar, ThemePrice, ordered []ThemeRow, []ArticleLink or []BlockImage.
// Gallery images contain only a delivery URL and rendition dimensions.
type ThemeField struct {
	Kind  string
	State string
	Value any
	// RichText permits the theme helper to interpret a public text field's
	// supported HTML when both its retained and current schema request it.
	RichText bool
}

// ThemePrice preserves the exact decimal spelling and ISO currency code.
type ThemePrice struct {
	Amount   string
	Currency string
}

// ArticleLink contains the current public title and canonical URL of a related article.
type ArticleLink struct {
	Title string
	URL   string
}

// ThemeRow is a schema-approved container occurrence in the saved row order.
type ThemeRow struct {
	Layout string
	Fields ThemeFields
	Order  []string
	// Flexible describes the chosen layout of a OneLayout container. Its
	// fields share the same approved projection used by the article template.
	Flexible *FlexibleRow
	binding  FieldRowBinding
}

type FlexibleRow struct {
	Key, Label string
	Fields     ThemeFields
	Order      []string
}

// BindRootFlexible records the stable identity of an approved root occurrence
// without exposing storage identifiers in the template data.
func (row *ThemeRow) BindRootFlexible(field, occurrence uuid.UUID) {
	row.binding = FieldRowBinding{FieldID: field, RowID: occurrence}
}

// RootFlexibleRows indexes the approved root occurrences in one revision.
func (fields ThemeFields) RootFlexibleRows() map[FieldRowBinding]*FlexibleRow {
	byBinding := make(map[FieldRowBinding]*FlexibleRow)
	for _, field := range fields {
		if field == nil {
			continue
		}
		rows, _ := field.Value.([]ThemeRow)
		for _, row := range rows {
			if row.Flexible != nil && row.binding.RowID != uuid.Nil {
				byBinding[row.binding] = row.Flexible
			}
		}
	}
	return byBinding
}

// SetGalleryDelivery adapts prepared gallery URLs on request-local field trees.
// An installation without a media directory omits the complete gallery. A
// preview rewrites each approved image to its own revision-scoped grant.
func (fields ThemeFields) SetGalleryDelivery(rewrite func(string) string) {
	for key, field := range fields {
		switch values := field.Value.(type) {
		case []BlockImage:
			if rewrite == nil {
				delete(fields, key)
				continue
			}
			for i := range values {
				values[i].URL = rewrite(values[i].URL)
			}
		case []ThemeRow:
			for _, row := range values {
				row.Fields.SetGalleryDelivery(rewrite)
			}
		}
	}
}
