package storage

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	nethtml "golang.org/x/net/html"
)

type TypeDefinition struct {
	SiteID    uuid.UUID         `json:"site_id"`
	TypeID    uuid.UUID         `json:"type_id"`
	Namespace string            `json:"namespace"`
	Key       string            `json:"key"`
	Label     string            `json:"label"`
	Fields    []FieldDefinition `json:"fields"`
	// Groups split a content type's fields into edit-screen boxes; see FieldGroup.
	Groups []FieldGroup `json:"groups,omitempty"`
	// DeletedFieldIDs names the fields that an update deletes on purpose. A field
	// that is only left out of Fields is refused. It is never part of an answer.
	DeletedFieldIDs []uuid.UUID `json:"deleted_field_ids,omitempty"`
}

const (
	// FieldVisibilityPrivate keeps values out of both themes and public APIs/feeds.
	FieldVisibilityPrivate = "private"
	// FieldVisibilityThemeOnly exposes values to server-rendered themes and previews
	// while omitting them from the public headless API and syndication feeds.
	FieldVisibilityThemeOnly = "theme_only"
	// FieldVisibilityPublicAPI exposes values to themes, public headless API, and feeds.
	FieldVisibilityPublicAPI = "public_api"
)

// Required means present and non-null when visible. Public and Visibility
// control disclosure to themes and the public API independently of editing
// conditions and filtering.
type FieldDefinition struct {
	EditorTab FieldTab `json:"editor_tab,omitzero"`
	// TextEditor selects an editing control. Every variant stores UTF-8 text.
	// The theme helper can format supported markup for a public html_source field.
	TextEditor string `json:"text_editor,omitempty"`
	// ReferenceEditor identifies the destination for editorial selection.
	// Untyped references keep their UUID control. Media pickers pin a version.
	ReferenceEditor string `json:"reference_editor,omitempty"`
	// ReferenceList allows ordered article or image-version selections within each parent.
	ReferenceList bool `json:"reference_list,omitempty"`
	// FallbackDefaultLocale allows a public article reference field to resolve
	// a same-locale translation or fall back to the host's published default-locale
	// edition when the referenced article is not published in the page's locale.
	FallbackDefaultLocale bool `json:"fallback_default_locale,omitempty"`
	// TargetTypes restricts an article reference picker and new server-side
	// choices to specific content type keys ("key" or "namespace/key").
	TargetTypes FieldTargetTypes `json:"target_types,omitempty"`
	// MinValue and MaxValue bound plain integer or decimal scalar values (base-10 strings).
	MinValue string `json:"min_value,omitempty"`
	MaxValue string `json:"max_value,omitempty"`
	// EditorDefault supplies the initial value when an editor adds this field.
	EditorDefault FieldDefault `json:"editor_default,omitzero"`
	// ConditionalDefaults are checked in order when adding a new occurrence.
	ConditionalDefaults ConditionalDefaults `json:"conditional_defaults,omitzero"`
	// OneLayout marks a flexible row whose sole immediate child selects its
	// layout. Older containers keep their unrestricted child structure.
	OneLayout bool `json:"one_layout,omitempty"`
	// Limits count populated rows or reference selections per parent occurrence.
	// A hidden field waives its minimum but retains its structural maximum.
	MinRows           int             `json:"min_rows,omitempty"`
	MaxRows           int             `json:"max_rows,omitempty"`
	LayoutMinRows     int             `json:"layout_min_rows,omitempty"`
	LayoutMaxRows     int             `json:"layout_max_rows,omitempty"`
	ID                uuid.UUID       `json:"id"`
	ParentID          uuid.UUID       `json:"parent_id,omitempty"`
	Key               string          `json:"key"`
	Label             string          `json:"label,omitempty"`
	Kind              string          `json:"kind"`
	Layout            string          `json:"layout,omitempty"`
	Required          bool            `json:"required,omitempty"`
	// RequiredToPublish asks for a value at publication and leaves drafts alone.
	// Such a field can be added to a type that has articles already: a revision is
	// checked against the version of the type that it was saved with.
	RequiredToPublish bool            `json:"required_to_publish,omitempty"`
	MaxLength         int             `json:"max_length,omitempty"`
	Filterable        bool            `json:"filterable,omitempty"`
	Public            bool            `json:"public,omitempty"`
	Visibility        string          `json:"visibility,omitempty"`
	Searchable        bool            `json:"searchable,omitempty"`
	TranslationPolicy string          `json:"translation_policy,omitempty"`
	Choices           FieldChoices    `json:"choices,omitempty"`
	Conditions        FieldConditions `json:"conditions,omitempty"`
	ChoiceList        bool            `json:"choice_list,omitempty"`
	// Instructions are help text shown under the field in the editor (ACF "Instructions").
	Instructions string `json:"instructions,omitempty"`
	// Retired hides the field from new forms and AI summaries and waives required
	// checks while preserving historical revision values.
	Retired bool `json:"retired,omitempty"`
	// Group names the content type field group a top-level field appears in.
	Group string `json:"group,omitempty"`
	// Presentation is how the desk draws the field; see FieldPresentation.
	Presentation FieldPresentation `json:"presentation,omitzero"`
}

// EffectiveVisibility returns the normalized 3-state visibility ("private",
// "theme_only", or "public_api"). Legacy schemas without Visibility treat
// Public=true as "public_api" and Public=false as "private".
func (f FieldDefinition) EffectiveVisibility() string {
	switch f.Visibility {
	case FieldVisibilityPrivate, FieldVisibilityThemeOnly, FieldVisibilityPublicAPI:
		return f.Visibility
	default:
		if f.Public {
			return FieldVisibilityPublicAPI
		}
		return FieldVisibilityPrivate
	}
}

// VisibleInTheme reports whether the field is exposed to Go templates and previews.
func (f FieldDefinition) VisibleInTheme() bool {
	v := f.EffectiveVisibility()
	return v == FieldVisibilityThemeOnly || v == FieldVisibilityPublicAPI
}

// VisibleInPublicAPI reports whether the field is exposed to the public
// headless API (/_pressprout/api/v1/) and public feeds.
func (f FieldDefinition) VisibleInPublicAPI() bool {
	return f.EffectiveVisibility() == FieldVisibilityPublicAPI
}

// FieldValue is one occurrence in a revision's flat, parent-linked value tree.
type FieldValue struct {
	ID        uuid.UUID       `json:"value_id"`
	FieldID   uuid.UUID       `json:"field_id"`
	ParentID  *uuid.UUID      `json:"parent_value_id,omitempty"`
	RowID     *uuid.UUID      `json:"row_id,omitempty"`
	Ordinal   int64           `json:"ordinal,omitempty"`
	State     string          `json:"state"`
	Kind      string          `json:"kind"`
	Layout    *string         `json:"layout,omitempty"`
	Text      *string         `json:"text_value,omitempty"`
	Integer   *int64          `json:"integer_value,omitempty"`
	Decimal   *string         `json:"decimal_value,omitempty"`
	Boolean   *bool           `json:"boolean_value,omitempty"`
	Date      *string         `json:"date_value,omitempty"`
	Instant   *time.Time      `json:"instant_value,omitempty"`
	Reference *uuid.UUID      `json:"reference_value,omitempty"`
	JSON      json.RawMessage `json:"json_value,omitempty"`
	Currency  *string         `json:"currency,omitempty"`
}

// Prototype limits apply before allocation-heavy validation or SQL writes.
const (
	MaxSchemaFields  = 1024
	MaxFieldValues   = 10000
	MaxNestingDepth  = 32
	MaxJSONBytes     = 2 << 20
	MaxSnapshotBytes = 8 << 20
)

type fieldOccurrence struct{ Parent, Field uuid.UUID }
type referenceSelection struct {
	Occurrence fieldOccurrence
	Target     uuid.UUID
}
type siblingPosition struct {
	Parent  uuid.UUID
	Ordinal int64
}
type definitionKey struct {
	Parent uuid.UUID
	Key    string
}

func portableText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// richTextHasContent reports whether an HTML rich-text field carries visible
// text or an embedded image rather than empty markup and whitespace.
func richTextHasContent(source string) bool {
	if strings.TrimSpace(source) == "" {
		return false
	}
	z := nethtml.NewTokenizer(strings.NewReader(source))
	for {
		switch z.Next() {
		case nethtml.ErrorToken:
			return false
		case nethtml.TextToken:
			if strings.TrimSpace(string(z.Text())) != "" {
				return true
			}
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			name, _ := z.TagName()
			if string(name) == "img" || string(name) == "svg" {
				return true
			}
		}
	}
}

func emptyRequiredText(f FieldDefinition, v FieldValue) bool {
	if f.Kind != "text" || v.State != "scalar" || v.Text == nil || f.Choices != "" {
		return false
	}
	if f.TextEditor == "html_source" {
		return !richTextHasContent(*v.Text)
	}
	return strings.TrimSpace(*v.Text) == ""
}

// checksPublication tells whether publishing asks more of the values than
// saving did: a required text that is not blank, or a field needed to publish.
func checksPublication(fields []FieldDefinition) bool {
	for _, f := range fields {
		if !f.Retired && (f.RequiredToPublish || f.Required && f.Kind == "text" && f.Choices == "") {
			return true
		}
	}
	return false
}

var decimalPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,25})(\.[0-9]{1,12})?$`)
var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

func validateFields(fields []FieldDefinition) error {
	var schema fieldSchema
	return schema.prepare(fields)
}

// A draft can have many occurrences of the same field. Validate the schema
// once and reuse its indexes for every row in this draft.
type fieldSchema struct {
	byID         map[uuid.UUID]FieldDefinition
	choices      map[uuid.UUID]map[string]bool
	conditions   conditionIndex
	layoutMinima map[uuid.UUID][]layoutQuotaList
}

func (schema *fieldSchema) prepare(fields []FieldDefinition) error {
	if len(fields) > MaxSchemaFields {
		return fmt.Errorf("%w: too many schema fields", ErrInvalid)
	}
	byID := make(map[uuid.UUID]FieldDefinition, len(fields))
	schema.byID = byID
	keys := make(map[definitionKey]bool, len(fields))
	parents := make(map[uuid.UUID]bool)
	for _, f := range fields {
		if f.MinRows < 0 || f.MaxRows < 0 || f.MinRows > MaxFieldValues || f.MaxRows > MaxFieldValues ||
			(f.MaxRows > 0 && f.MinRows > f.MaxRows) || (f.Kind != "container" && !f.ReferenceList && (f.MinRows != 0 || f.MaxRows != 0)) {
			return fmt.Errorf("%w: invalid field row limits", ErrInvalid)
		}
		if f.ID == uuid.Nil || f.Key == "" || len(f.Key) > 128 || f.MaxLength < 0 || f.MaxLength > MaxJSONBytes || !portableText(f.Key) || !portableText(f.Layout) {
			return fmt.Errorf("%w: invalid field definition", ErrInvalid)
		}
		if !portableText(f.Label) || utf8.RuneCountInString(f.Label) > 160 || strings.IndexFunc(f.Label, unicode.IsControl) >= 0 {
			return fmt.Errorf("%w: invalid field label", ErrInvalid)
		}
		if !validFieldInstructions(f.Instructions) {
			return fmt.Errorf("%w: invalid field instructions", ErrInvalid)
		}
		switch f.Visibility {
		case "", FieldVisibilityThemeOnly, FieldVisibilityPublicAPI:
		case FieldVisibilityPrivate:
			if f.Public {
				return fmt.Errorf("%w: private field visibility conflicts with public flag", ErrInvalid)
			}
		default:
			return fmt.Errorf("%w: unknown field visibility", ErrInvalid)
		}
		if f.Group != "" && (f.ParentID != uuid.Nil || !fieldGroupKey.MatchString(f.Group)) {
			return fmt.Errorf("%w: only top-level fields name a field group", ErrInvalid)
		}
		if _, ok := byID[f.ID]; ok {
			return fmt.Errorf("%w: duplicate field", ErrInvalid)
		}
		key := definitionKey{f.ParentID, f.Key}
		if keys[key] {
			return fmt.Errorf("%w: duplicate field key", ErrInvalid)
		}
		keys[key] = true
		parents[f.ParentID] = true
		switch f.Kind {
		case "text", "integer", "decimal", "price", "boolean", "date", "instant", "reference", "json", "container":
		default:
			return fmt.Errorf("%w: unknown field kind", ErrInvalid)
		}
		if f.ChoiceList && f.Kind != "json" {
			return fmt.Errorf("%w: choice lists require a JSON field", ErrInvalid)
		}
		var allowed map[string]bool
		if f.Choices != "" {
			options, err := f.Choices.Options()
			if err != nil || f.Kind != "text" && !f.ChoiceList {
				return fmt.Errorf("%w: choices require a valid text field or JSON choice list", ErrInvalid)
			}
			for _, option := range options {
				if f.MaxLength > 0 && utf8.RuneCountInString(option.Value) > f.MaxLength {
					return fmt.Errorf("%w: choice value exceeds field length", ErrInvalid)
				}
			}
			if schema.choices != nil || f.EditorDefault != "" {
				allowed = choiceIndex(options)
			}
			if schema.choices != nil {
				schema.choices[f.ID] = allowed
			}
		}
		if err := f.validateEditorDefault(f.EditorDefault, allowed); err != nil {
			return err
		}
		if err := f.Presentation.validate(f); err != nil {
			return err
		}
		byID[f.ID] = f
		if f.Kind == "container" && (f.Layout == "" || len(f.Layout) > 64) {
			return fmt.Errorf("%w: invalid container layout", ErrInvalid)
		}
	}
	for _, f := range fields {
		seen := map[uuid.UUID]bool{f.ID: true}
		if f.ConditionalDefaults != "" {
			if err := f.validateConditionalDefaults(byID, schema.choices[f.ID]); err != nil {
				return err
			}
		}
		if err := f.Presentation.validateRelations(f, byID); err != nil {
			return err
		}
		if f.TextEditor != "" && (f.Kind != "text" || (f.TextEditor != "textarea" && f.TextEditor != "code" && f.TextEditor != "html_source" && f.TextEditor != "color")) {
			return fmt.Errorf("%w: unsupported text editor", ErrInvalid)
		}
		if f.TextEditor == "color" && (f.Choices != "" || f.MaxLength > 0 && f.MaxLength < 7) {
			return fmt.Errorf("%w: color fields require room for a six-digit hex color and cannot use choices", ErrInvalid)
		}
		if f.Searchable && !searchableFieldDefinition(f, byID) {
			return fmt.Errorf("%w: searchable fields must be public plain text under a root flexible layout", ErrInvalid)
		}
		if f.ReferenceEditor != "" && (f.Kind != "reference" ||
			(f.ReferenceEditor != "article" && f.ReferenceEditor != "file" && f.ReferenceEditor != "video" && f.ReferenceEditor != "image")) {
			return fmt.Errorf("%w: unsupported reference editor", ErrInvalid)
		}
		if f.ReferenceList && (f.Kind != "reference" || (f.ReferenceEditor != "article" && f.ReferenceEditor != "image")) {
			return fmt.Errorf("%w: reference lists require an article or image reference picker", ErrInvalid)
		}
		if f.FallbackDefaultLocale && (f.Kind != "reference" || f.ReferenceEditor != "article") {
			return fmt.Errorf("%w: default-language fallback requires an article reference field", ErrInvalid)
		}
		if f.TargetTypes != "" {
			if f.Kind != "reference" || f.ReferenceEditor != "article" {
				return fmt.Errorf("%w: target_types requires an article reference field", ErrInvalid)
			}
			if _, err := f.TargetTypes.Keys(); err != nil {
				return err
			}
		}
		if err := validateNumericBounds(f.Kind, f.MinValue, f.MaxValue); err != nil {
			return err
		}
		if f.OneLayout && (f.Kind != "container" || !parents[f.ID]) {
			return fmt.Errorf("%w: layout selection requires a container with at least one layout", ErrInvalid)
		}
		if f.Required && f.RequiredToPublish {
			return fmt.Errorf("%w: field %q is required either always or to publish", ErrInvalid, f.Key)
		}
		if parent, ok := byID[f.ParentID]; ok && parent.OneLayout && (f.Kind != "container" || f.Required || f.RequiredToPublish || f.MinRows > 0) {
			return fmt.Errorf("%w: layout choices must be optional containers", ErrInvalid)
		}
		p := f.ParentID
		for depth := 0; p != uuid.Nil; depth++ {
			parent, ok := byID[p]
			if !ok || parent.Kind != "container" || seen[p] || depth >= MaxNestingDepth {
				return fmt.Errorf("%w: invalid field parent", ErrInvalid)
			}
			seen[p] = true
			p = parent.ParentID
		}
	}
	var err error
	if err = validateFieldTabs(fields); err != nil {
		return err
	}
	schema.conditions, err = compileFieldConditions(fields, byID)
	if err != nil {
		return err
	}
	schema.layoutMinima, err = validateLayoutQuotas(fields, byID)
	if err != nil {
		return err
	}
	return validateTranslationPolicies(fields, byID)
}

// FieldValidationError describes one field value failure while still matching
// ErrInvalid. Callers can report the failing field and reason directly.
type FieldValidationError struct {
	ValueID  uuid.UUID
	FieldID  uuid.UUID
	FieldKey string
	ParentID uuid.UUID
	Reason   string
}

func (e *FieldValidationError) Error() string {
	switch {
	case e.FieldKey != "" && e.ValueID != uuid.Nil:
		return fmt.Sprintf("%s: field %q (value %s): %s", ErrInvalid, e.FieldKey, e.ValueID, e.Reason)
	case e.FieldKey != "":
		return fmt.Sprintf("%s: field %q: %s", ErrInvalid, e.FieldKey, e.Reason)
	case e.ValueID != uuid.Nil:
		return fmt.Sprintf("%s: value %s: %s", ErrInvalid, e.ValueID, e.Reason)
	default:
		return fmt.Sprintf("%s: %s", ErrInvalid, e.Reason)
	}
}

func (e *FieldValidationError) Unwrap() error { return ErrInvalid }

func fieldValidationError(valueID, fieldID uuid.UUID, fieldKey string, parentID uuid.UUID, reason string) error {
	return &FieldValidationError{ValueID: valueID, FieldID: fieldID, FieldKey: fieldKey, ParentID: parentID, Reason: reason}
}

func validateValues(fields []FieldDefinition, values []FieldValue) ([]FieldValue, error) {
	return validateValuesWithOptions(fields, values, false)
}

func validatePublicationValues(fields []FieldDefinition, values []FieldValue) error {
	_, err := validateValuesWithOptions(fields, values, true)
	return err
}

func validateValuesWithOptions(fields []FieldDefinition, values []FieldValue, publication bool) ([]FieldValue, error) {
	if len(values) > MaxFieldValues {
		return nil, fieldValidationError(uuid.Nil, uuid.Nil, "", uuid.Nil, fmt.Sprintf("exceeds maximum of %d field values", MaxFieldValues))
	}
	schema := fieldSchema{choices: make(map[uuid.UUID]map[string]bool)}
	if err := schema.prepare(fields); err != nil {
		return nil, err
	}
	defs := schema.byID
	byID := make(map[uuid.UUID]FieldValue, len(values))
	occurrences := make(map[fieldOccurrence]uuid.UUID, len(values))
	rowCounts := make(map[fieldOccurrence]int)
	selections := make(map[referenceSelection]bool)
	orders := make(map[siblingPosition]bool, len(values))
	rowIDs := make(map[uuid.UUID]bool, len(values))
	var flexibleRows []uuid.UUID
	totalBytes := 0
	for _, v := range values {
		parent := uuid.Nil
		if v.ParentID != nil {
			parent = *v.ParentID
		}
		f, ok := defs[v.FieldID]
		if !ok {
			return nil, fieldValidationError(v.ID, v.FieldID, "", parent, "unknown field_id")
		}
		if v.ID == uuid.Nil {
			return nil, fieldValidationError(uuid.Nil, f.ID, f.Key, parent, "missing value_id")
		}
		if v.Kind != f.Kind {
			return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, fmt.Sprintf("kind %q does not match schema kind %q", v.Kind, f.Kind))
		}
		if v.Ordinal < 0 {
			return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "ordinal must not be negative")
		}
		if f.Presentation.Control == "message" {
			return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "message fields store no value")
		}
		if _, ok := byID[v.ID]; ok {
			return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "duplicate value_id")
		}
		if v.ParentID != nil && parent == uuid.Nil {
			return nil, fieldValidationError(v.ID, f.ID, f.Key, uuid.Nil, "parent_value_id must not be the nil UUID")
		}
		key := fieldOccurrence{parent, v.FieldID}
		repeated := v.Kind == "container" || f.ReferenceList
		if prior, exists := occurrences[key]; exists && (!repeated || byID[prior].State == "null" || v.State == "null") {
			reason := "duplicate value for single-value field"
			if repeated {
				reason = "null value cannot coexist with other rows for this field"
			}
			return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, reason)
		}
		occurrences[key] = v.ID
		totalBytes += len(v.JSON)
		if v.Text != nil {
			totalBytes += len(*v.Text)
			if !portableText(*v.Text) {
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "text contains invalid UTF-8 or NUL bytes")
			}
		}
		if totalBytes > MaxSnapshotBytes {
			return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "snapshot value bytes exceeded")
		}
		order := siblingPosition{parent, v.Ordinal}
		if orders[order] {
			return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, fmt.Sprintf("duplicate sibling ordinal %d", v.Ordinal))
		}
		orders[order] = true
		n := 0
		for _, present := range []bool{v.Text != nil, v.Integer != nil, v.Decimal != nil, v.Boolean != nil, v.Date != nil, v.Instant != nil, v.Reference != nil, len(v.JSON) > 0} {
			if present {
				n++
			}
		}
		switch v.State {
		case "null":
			if n != 0 || v.RowID != nil || v.Layout != nil || v.Currency != nil {
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "null value must not carry a scalar payload, row_id, layout, or currency")
			}
		case "container":
			if v.Kind != "container" || n != 0 || v.RowID == nil || *v.RowID == uuid.Nil || v.Layout == nil || *v.Layout != f.Layout || v.Currency != nil {
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "container must have kind container, non-nil row_id, matching layout, and no scalar payload")
			}
			if rowIDs[*v.RowID] {
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "duplicate row_id")
			}
			rowIDs[*v.RowID] = true
			if f.OneLayout {
				flexibleRows = append(flexibleRows, v.ID)
			}
			if f.MinRows > 0 || f.MaxRows > 0 || f.OneLayout {
				rowCounts[key]++
				if f.MaxRows > 0 && rowCounts[key] > f.MaxRows {
					return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, fmt.Sprintf("exceeds maximum of %d rows", f.MaxRows))
				}
			}
		case "scalar":
			if n != 1 || v.RowID != nil || v.Layout != nil {
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "scalar value must supply exactly one typed value and no row_id or layout")
			}
			valid := false
			reason := ""
			switch v.Kind {
			case "text":
				if v.Text == nil {
					reason = "expected text_value"
				} else if f.MaxLength > 0 && utf8.RuneCountInString(*v.Text) > f.MaxLength {
					reason = fmt.Sprintf("text exceeds maximum length of %d characters", f.MaxLength)
				} else if allowed := schema.choices[f.ID]; allowed != nil && !allowed[*v.Text] {
					reason = "text value is not one of the allowed choices"
				} else if f.TextEditor == "color" && !(ValidHexColor(*v.Text) || *v.Text == "" && !f.Required) {
					reason = "text value must be a valid hex color"
				} else {
					valid = true
				}
			case "integer":
				if v.Integer == nil {
					reason = "expected integer_value"
				} else if rej := checkNumericBounds(new(big.Rat).SetInt64(*v.Integer), f.MinValue, f.MaxValue, "integer_value"); rej != "" {
					reason = rej
				} else {
					valid = true
				}
			case "decimal", "price":
				if v.Decimal == nil {
					reason = "expected decimal_value"
				} else if !decimalPattern.MatchString(*v.Decimal) {
					reason = "decimal_value must be a valid base-10 number"
				} else if v.Kind == "decimal" && (f.MinValue != "" || f.MaxValue != "") {
					val, _ := new(big.Rat).SetString(*v.Decimal)
					if rej := checkNumericBounds(val, f.MinValue, f.MaxValue, "decimal_value"); rej != "" {
						reason = rej
					} else {
						valid = true
					}
				} else {
					valid = true
				}
			case "boolean":
				if v.Boolean == nil {
					reason = "expected boolean_value"
				} else {
					valid = true
				}
			case "date":
				if v.Date == nil {
					reason = "expected date_value"
				} else if date, e := time.Parse("2006-01-02", *v.Date); e != nil || date.Year() < 1000 {
					reason = "date_value must be YYYY-MM-DD with year >= 1000"
				} else {
					valid = true
				}
			case "instant":
				if v.Instant == nil {
					reason = "expected instant_value"
				} else if y := v.Instant.UTC().Year(); y < 1000 || y > 9999 {
					reason = "instant_value must have year between 1000 and 9999"
				} else {
					valid = true
				}
			case "reference":
				if v.Reference == nil {
					reason = "expected reference_value"
				} else if *v.Reference == uuid.Nil {
					reason = "reference_value must not be the nil UUID"
				} else {
					valid = true
				}
			case "json":
				rawBytes := len(v.JSON)
				var jsonErr error
				v.JSON, jsonErr = validatedJSON(v.JSON)
				if jsonErr != nil {
					reason = "invalid json_value"
				} else if f.ChoiceList && !validChoiceList(v.JSON, schema.choices[f.ID], f.MaxLength) {
					reason = "json_value must be an array of allowed choices"
				} else {
					valid = true
				}
				totalBytes += len(v.JSON) - rawBytes
			}
			if valid {
				if rej := f.Presentation.scalarRejection(v, f.Required); rej != "" {
					valid = false
					reason = rej
				}
			}
			if !valid {
				if reason == "" {
					reason = "incompatible scalar"
				}
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, reason)
			}
			if f.ReferenceList {
				selection := referenceSelection{key, *v.Reference}
				if selections[selection] {
					return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "duplicate reference selection")
				}
				selections[selection] = true
				rowCounts[key]++
				if f.MaxRows > 0 && rowCounts[key] > f.MaxRows {
					return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, fmt.Sprintf("exceeds maximum of %d selections", f.MaxRows))
				}
			}
			if totalBytes > MaxSnapshotBytes {
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "canonical value bytes exceeded")
			}
			if v.Kind == "price" {
				if v.Currency == nil || !currencyPattern.MatchString(*v.Currency) {
					return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "price requires a 3-letter uppercase ISO currency code")
				}
			} else if v.Currency != nil {
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "currency is only valid on price fields")
			}
		default:
			return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, fmt.Sprintf("invalid state %q", v.State))
		}
		byID[v.ID] = v
	}
	// Index children once; traversal and required-field checks never rescan the value list.
	children := make(map[uuid.UUID][]FieldValue, len(values))
	required := make(map[uuid.UUID][]FieldDefinition, len(fields))
	for _, f := range fields {
		if !f.Retired && (f.Required || f.MinRows > 0 || publication && f.RequiredToPublish) {
			required[f.ParentID] = append(required[f.ParentID], f)
		}
	}
	for _, original := range values {
		v := byID[original.ID]
		f := defs[v.FieldID]
		parent := uuid.Nil
		if v.ParentID != nil {
			parent = *v.ParentID
			p, ok := byID[parent]
			if !ok || p.State != "container" || p.FieldID != f.ParentID {
				return nil, fieldValidationError(v.ID, f.ID, f.Key, parent, "incompatible parent_value_id")
			}
		} else if f.ParentID != uuid.Nil {
			return nil, fieldValidationError(v.ID, f.ID, f.Key, uuid.Nil, "missing parent_value_id")
		}
		children[parent] = append(children[parent], v)
	}
	layoutCounts, err := countFlexibleLayouts(flexibleRows, byID, defs, children)
	if err != nil {
		return nil, err
	}
	checkRequired := func(parent, field uuid.UUID, visible bool) error {
		if !visible {
			return nil
		}
		for _, f := range required[field] {
			key := fieldOccurrence{parent, f.ID}
			if rowCounts[key] < f.MinRows && schema.conditions.visible(f, parent, defs, byID, occurrences) {
				return fieldValidationError(uuid.Nil, f.ID, f.Key, parent, fmt.Sprintf("requires at least %d rows", f.MinRows))
			}
			value := byID[occurrences[key]]
			mandatory := f.Required || publication && f.RequiredToPublish
			if mandatory && (value.State == "" || value.State == "null" || (publication && emptyRequiredText(f, value))) && schema.conditions.visible(f, parent, defs, byID, occurrences) {
				reason := "missing required field"
				if f.RequiredToPublish {
					reason = "this field needs a value before the article can be published"
				} else if value.State != "" && value.State != "null" && publication && emptyRequiredText(f, value) {
					reason = "required text field must not be blank"
				}
				return fieldValidationError(value.ID, f.ID, f.Key, parent, reason)
			}
		}
		for _, quota := range schema.layoutMinima[field] {
			if quota.list.Retired {
				continue
			}
			if !quota.list.Required && quota.list.MinRows == 0 && rowCounts[fieldOccurrence{parent, quota.list.ID}] == 0 {
				continue
			}
			if !schema.conditions.visible(quota.list, parent, defs, byID, occurrences) {
				continue
			}
			for _, layout := range quota.layouts {
				if layoutCounts[fieldOccurrence{parent, layout.ID}] >= layout.LayoutMinRows {
					continue
				}
				// Resolve controller alternatives from the enclosing occurrence.
				// An alternative requiring a particular selected row cannot
				// require a variant across the entire list.
				layout.ParentID = quota.list.ParentID
				if schema.conditions.visible(layout, parent, defs, byID, occurrences) {
					return fieldValidationError(uuid.Nil, layout.ID, layout.Key, parent, fmt.Sprintf("flexible layout requires at least %d rows", layout.LayoutMinRows))
				}
			}
		}
		return nil
	}
	if err := checkRequired(uuid.Nil, uuid.Nil, true); err != nil {
		return nil, err
	}
	ordered := make([]FieldValue, 0, len(values))
	var visit func(uuid.UUID, int, bool) error
	visit = func(parent uuid.UUID, depth int, visible bool) error {
		if depth > MaxNestingDepth {
			return fieldValidationError(parent, uuid.Nil, "", uuid.Nil, "nesting depth limit exceeded")
		}
		for _, v := range children[parent] {
			ordered = append(ordered, v)
			childVisible := visible
			if v.State == "container" {
				childVisible = visible && schema.conditions.visible(defs[v.FieldID], parent, defs, byID, occurrences)
				if err := checkRequired(v.ID, v.FieldID, childVisible); err != nil {
					return err
				}
			}
			if len(children[v.ID]) > 0 {
				if err := visit(v.ID, depth+1, childVisible); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit(uuid.Nil, 0, true); err != nil {
		return nil, err
	}
	if len(ordered) != len(values) {
		return nil, fieldValidationError(uuid.Nil, uuid.Nil, "", uuid.Nil, "cyclic parent_value_id reference")
	}
	return ordered, nil
}

func validateNumericBounds(kind, minRaw, maxRaw string) error {
	if minRaw == "" && maxRaw == "" {
		return nil
	}
	if kind != "integer" && kind != "decimal" {
		return fmt.Errorf("%w: min_value and max_value require an integer or decimal field", ErrInvalid)
	}
	var low, high *big.Rat
	if minRaw != "" {
		if !decimalPattern.MatchString(minRaw) {
			return fmt.Errorf("%w: min_value must be a valid base-10 number", ErrInvalid)
		}
		low, _ = new(big.Rat).SetString(minRaw)
		if kind == "integer" && !low.IsInt() {
			return fmt.Errorf("%w: min_value must be an integer for integer fields", ErrInvalid)
		}
	}
	if maxRaw != "" {
		if !decimalPattern.MatchString(maxRaw) {
			return fmt.Errorf("%w: max_value must be a valid base-10 number", ErrInvalid)
		}
		high, _ = new(big.Rat).SetString(maxRaw)
		if kind == "integer" && !high.IsInt() {
			return fmt.Errorf("%w: max_value must be an integer for integer fields", ErrInvalid)
		}
	}
	if low != nil && high != nil && low.Cmp(high) > 0 {
		return fmt.Errorf("%w: min_value must not exceed max_value", ErrInvalid)
	}
	return nil
}

func checkNumericBounds(val *big.Rat, minRaw, maxRaw, label string) string {
	if val == nil {
		return ""
	}
	if minRaw != "" {
		if low, ok := new(big.Rat).SetString(minRaw); ok && val.Cmp(low) < 0 {
			return fmt.Sprintf("%s must be at least %s", label, minRaw)
		}
	}
	if maxRaw != "" {
		if high, ok := new(big.Rat).SetString(maxRaw); ok && val.Cmp(high) > 0 {
			return fmt.Sprintf("%s must be at most %s", label, maxRaw)
		}
	}
	return ""
}

func numericBoundsNarrow(oldMin, oldMax, nextMin, nextMax string) bool {
	if nextMin != "" {
		if oldMin == "" {
			return true
		}
		o, ok1 := new(big.Rat).SetString(oldMin)
		n, ok2 := new(big.Rat).SetString(nextMin)
		if !ok1 || !ok2 || n.Cmp(o) > 0 {
			return true
		}
	}
	if nextMax != "" {
		if oldMax == "" {
			return true
		}
		o, ok1 := new(big.Rat).SetString(oldMax)
		n, ok2 := new(big.Rat).SetString(nextMax)
		if !ok1 || !ok2 || n.Cmp(o) < 0 {
			return true
		}
	}
	return false
}
