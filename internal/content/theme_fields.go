package content

import (
	"time"

	"github.com/google/uuid"
)

// ThemeFields contains the values approved for a public theme. An omitted key
// is absent. Use `with index .Content.Fields "key"` for an optional value.
// A present field with State "null" is explicitly empty.
type ThemeFields map[string]*ThemeField

// ThemeField retains the schema kind and state while exposing an ordinary Go
// scalar, ThemePrice, BlockVideo, ordered []ThemeRow, []ArticleLink or []BlockImage.
// Gallery images contain only a delivery URL and rendition dimensions. Themes
// print a BlockVideo with renderField or read its fields.
type ThemeField struct {
	Kind  string
	State string
	Value any
	// RichText permits the theme helper to interpret a public text field's
	// supported HTML when both its retained and current schema request it.
	RichText bool
	// ThemeOnly marks fields exposed to Go templates and previews but omitted
	// from the public headless API and feeds.
	ThemeOnly bool
}

// BlockVideo is an MP4 the operator allowed public pages to play, with the
// poster and subtitles chosen for it. Its addresses belong to one publication.
type BlockVideo struct {
	URL           string
	Width, Height int
	Duration      time.Duration
	// PosterURL is empty when the video has no approved poster.
	PosterURL string
	Subtitles []VideoSubtitles
}

// VideoSubtitles is a WebVTT file in the language of Locale; Label is its name
// in the player's menu.
type VideoSubtitles struct {
	URL, Locale, Label, Kind string
}

// VideoPrefix starts the address of every public video, poster and subtitle file.
const VideoPrefix = "/_media/video/"

// VideoPath is the address of a video on one article's page.
func VideoPath(article, version uuid.UUID) string {
	return VideoPrefix + article.String() + "/" + version.String() + ".mp4"
}

// VideoPosterPath is the address of a video's poster rendition.
func VideoPosterPath(article, video, poster uuid.UUID, mediaType string) string {
	return VideoPrefix + article.String() + "/" + video.String() + "/" + poster.String() + RenditionSuffix(mediaType)
}

// VideoSubtitlesPath is the address of one of a video's subtitle files.
func VideoSubtitlesPath(article, video, subtitles uuid.UUID) string {
	return VideoPrefix + article.String() + "/" + video.String() + "/" + subtitles.String() + ".vtt"
}

// ThemePrice preserves the exact decimal spelling and ISO currency code.
type ThemePrice struct {
	Amount   string
	Currency string
}

// ArticleLink contains the current public title and canonical URL of a related article.
// Locale is populated only when the link fell back to a different language (such as the site's default).
type ArticleLink struct {
	Title  string
	URL    string
	Locale string
}

// ThemeRow is a schema-approved container occurrence in the saved row order.
type ThemeRow struct {
	Layout string
	Fields ThemeFields
	Order  []string
	// Flexible describes the chosen layout of a OneLayout container. Its
	// fields share the same approved projection used by the article template.
	Flexible *FlexibleRow
	// Design is the editor's design settings for this row, resolved against
	// the active theme. Templates read .Design.Class and .Design.Element.
	Design  DesignView
	binding FieldRowBinding
	rowID   uuid.UUID
}

type FlexibleRow struct {
	Key, Label string
	Fields     ThemeFields
	Order      []string
	// Design is the design of the row that holds this layout.
	Design DesignView
	// ThemeOnly marks a root flexible row whose container or chosen layout is
	// excluded from the public headless API.
	ThemeOnly bool
}

// BindRow records the row's stable identity, which the article body's
// spacing choices refer to, without exposing it to templates.
func (row *ThemeRow) BindRow(id uuid.UUID) { row.rowID = id }

// Kinds of row a design target names: a flexible row by its chosen layout's
// key, a repeater row by its repeater field's key.
const (
	DesignLayout   = "layout"
	DesignRepeater = "repeater"
)

// WithDesign returns the fields with the design of each flexible row and each
// repeater row resolved from settings, keyed by lowercase row ID: a flexible
// row for its chosen layout, a repeater row for its field, at any depth. It
// copies only what it changes, so a shared field tree is never written;
// without settings it returns fields itself.
func (fields ThemeFields) WithDesign(settings map[string]Design, resolve func(design Design, kind, key string) DesignView) ThemeFields {
	if len(settings) == 0 || len(fields) == 0 {
		return fields
	}
	spaced := make(ThemeFields, len(fields))
	for key, field := range fields {
		rows, ok := field.Value.([]ThemeRow)
		if field == nil || !ok {
			spaced[key] = field
			continue
		}
		next := make([]ThemeRow, len(rows))
		for i, row := range rows {
			row.Fields = row.Fields.WithDesign(settings, resolve)
			design, styled := settings[row.rowID.String()]
			styled = styled && row.rowID != uuid.Nil
			if row.Flexible == nil && row.Layout == "repeater" && styled {
				row.Design = resolve(design, DesignRepeater, key)
			}
			if row.Flexible != nil {
				flexible := *row.Flexible
				if styled {
					row.Design = resolve(design, DesignLayout, flexible.Key)
				}
				flexible.Fields = flexible.Fields.WithDesign(settings, resolve)
				flexible.Design = row.Design
				row.Flexible = &flexible
			}
			next[i] = row
		}
		copied := *field
		copied.Value = next
		spaced[key] = &copied
	}
	return spaced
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
// Both omit videos, which only published public pages play.
func (fields ThemeFields) SetGalleryDelivery(rewrite func(string) string) {
	for key, field := range fields {
		switch values := field.Value.(type) {
		case BlockVideo:
			// A preview or password grant has addresses for still images only,
			// and the public address would refuse an unpublished selection.
			delete(fields, key)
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
