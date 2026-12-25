package storage

import (
	"encoding/json"
	"fmt"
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
}

// Required means present and non-null when visible. Public opts in to theme
// disclosure independently of editing conditions and filtering.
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
	MaxLength         int             `json:"max_length,omitempty"`
	Filterable        bool            `json:"filterable,omitempty"`
	Public            bool            `json:"public,omitempty"`
	Searchable        bool            `json:"searchable,omitempty"`
	TranslationPolicy string          `json:"translation_policy,omitempty"`
	Choices           FieldChoices    `json:"choices,omitempty"`
	Conditions        FieldConditions `json:"conditions,omitempty"`
	ChoiceList        bool            `json:"choice_list,omitempty"`
	// Instructions are help text shown under the field in the editor (ACF "Instructions").
	Instructions string `json:"instructions,omitempty"`
	// Group names the content type field group a top-level field appears in.
	Group string `json:"group,omitempty"`
	// Presentation is how the desk draws the field; see FieldPresentation.
	Presentation FieldPresentation `json:"presentation,omitzero"`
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

func hasRequiredTextField(fields []FieldDefinition) bool {
	for _, f := range fields {
		if f.Required && f.Kind == "text" && f.Choices == "" {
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
		if f.OneLayout && (f.Kind != "container" || !parents[f.ID]) {
			return fmt.Errorf("%w: layout selection requires a container with at least one layout", ErrInvalid)
		}
		if parent, ok := byID[f.ParentID]; ok && parent.OneLayout && (f.Kind != "container" || f.Required || f.MinRows > 0) {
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

func validateValues(fields []FieldDefinition, values []FieldValue) ([]FieldValue, error) {
	return validateValuesWithOptions(fields, values, false)
}

func validatePublicationValues(fields []FieldDefinition, values []FieldValue) error {
	_, err := validateValuesWithOptions(fields, values, true)
	return err
}

func validateValuesWithOptions(fields []FieldDefinition, values []FieldValue, requireNonEmptyText bool) ([]FieldValue, error) {
	if len(values) > MaxFieldValues {
		return nil, fmt.Errorf("%w: too many field values", ErrInvalid)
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
		f, ok := defs[v.FieldID]
		if !ok || v.ID == uuid.Nil || v.Kind != f.Kind || v.Ordinal < 0 {
			return nil, fmt.Errorf("%w: invalid value identity or kind", ErrInvalid)
		}
		if f.Presentation.Control == "message" {
			return nil, fmt.Errorf("%w: message fields store no value", ErrInvalid)
		}
		if _, ok := byID[v.ID]; ok {
			return nil, fmt.Errorf("%w: duplicate value", ErrInvalid)
		}
		parent := uuid.Nil
		if v.ParentID != nil {
			parent = *v.ParentID
			if parent == uuid.Nil {
				return nil, fmt.Errorf("%w: nil parent identity", ErrInvalid)
			}
		}
		key := fieldOccurrence{parent, v.FieldID}
		repeated := v.Kind == "container" || f.ReferenceList
		if prior, exists := occurrences[key]; exists && (!repeated || byID[prior].State == "null" || v.State == "null") {
			return nil, fmt.Errorf("%w: duplicate occurrence or null with rows", ErrInvalid)
		}
		occurrences[key] = v.ID
		totalBytes += len(v.JSON)
		if v.Text != nil {
			totalBytes += len(*v.Text)
			if !portableText(*v.Text) {
				return nil, fmt.Errorf("%w: invalid text encoding", ErrInvalid)
			}
		}
		if totalBytes > MaxSnapshotBytes {
			return nil, fmt.Errorf("%w: snapshot value bytes exceeded", ErrInvalid)
		}
		order := siblingPosition{parent, v.Ordinal}
		if orders[order] {
			return nil, fmt.Errorf("%w: duplicate sibling order", ErrInvalid)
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
				return nil, fmt.Errorf("%w: null payload", ErrInvalid)
			}
		case "container":
			if v.Kind != "container" || n != 0 || v.RowID == nil || *v.RowID == uuid.Nil || v.Layout == nil || *v.Layout != f.Layout || v.Currency != nil {
				return nil, fmt.Errorf("%w: invalid container", ErrInvalid)
			}
			if rowIDs[*v.RowID] {
				return nil, fmt.Errorf("%w: duplicate row identity", ErrInvalid)
			}
			rowIDs[*v.RowID] = true
			if f.OneLayout {
				flexibleRows = append(flexibleRows, v.ID)
			}
			if f.MinRows > 0 || f.MaxRows > 0 || f.OneLayout {
				rowCounts[key]++
				if f.MaxRows > 0 && rowCounts[key] > f.MaxRows {
					return nil, fmt.Errorf("%w: container exceeds its maximum row count", ErrInvalid)
				}
			}
		case "scalar":
			if n != 1 || v.RowID != nil || v.Layout != nil {
				return nil, fmt.Errorf("%w: invalid scalar payload", ErrInvalid)
			}
			valid := false
			switch v.Kind {
			case "text":
				allowed := schema.choices[f.ID]
				valid = v.Text != nil && (f.MaxLength == 0 || utf8.RuneCountInString(*v.Text) <= f.MaxLength) &&
					(allowed == nil || allowed[*v.Text])
				if valid && f.TextEditor == "color" {
					valid = ValidHexColor(*v.Text) || *v.Text == "" && !f.Required
				}
			case "integer":
				valid = v.Integer != nil
			case "decimal", "price":
				valid = v.Decimal != nil && decimalPattern.MatchString(*v.Decimal)
			case "boolean":
				valid = v.Boolean != nil
			case "date":
				if v.Date != nil {
					date, e := time.Parse("2006-01-02", *v.Date)
					valid = e == nil && date.Year() >= 1000
				}
			case "instant":
				valid = v.Instant != nil && v.Instant.UTC().Year() >= 1000 && v.Instant.UTC().Year() <= 9999
			case "reference":
				valid = v.Reference != nil && *v.Reference != uuid.Nil
			case "json":
				rawBytes := len(v.JSON)
				var jsonErr error
				v.JSON, jsonErr = validatedJSON(v.JSON)
				valid = jsonErr == nil
				if valid && f.ChoiceList {
					valid = validChoiceList(v.JSON, schema.choices[f.ID], f.MaxLength)
				}
				totalBytes += len(v.JSON) - rawBytes
			}
			if valid {
				valid = f.Presentation.acceptsScalar(v, f.Required)
			}
			if !valid {
				return nil, fmt.Errorf("%w: incompatible scalar", ErrInvalid)
			}
			if f.ReferenceList {
				selection := referenceSelection{key, *v.Reference}
				if selections[selection] {
					return nil, fmt.Errorf("%w: duplicate reference selection", ErrInvalid)
				}
				selections[selection] = true
				rowCounts[key]++
				if f.MaxRows > 0 && rowCounts[key] > f.MaxRows {
					return nil, fmt.Errorf("%w: reference list exceeds its maximum selection count", ErrInvalid)
				}
			}
			if totalBytes > MaxSnapshotBytes {
				return nil, fmt.Errorf("%w: canonical value bytes exceeded", ErrInvalid)
			}
			if v.Kind == "price" {
				if v.Currency == nil || !currencyPattern.MatchString(*v.Currency) {
					return nil, fmt.Errorf("%w: invalid currency", ErrInvalid)
				}
			} else if v.Currency != nil {
				return nil, fmt.Errorf("%w: unexpected currency", ErrInvalid)
			}
		default:
			return nil, fmt.Errorf("%w: invalid state", ErrInvalid)
		}
		byID[v.ID] = v
	}
	// Index children once; traversal and required-field checks never rescan the value list.
	children := make(map[uuid.UUID][]FieldValue, len(values))
	required := make(map[uuid.UUID][]FieldDefinition, len(fields))
	for _, f := range fields {
		if f.Required || f.MinRows > 0 {
			required[f.ParentID] = append(required[f.ParentID], f)
		}
	}
	for _, original := range values {
		v := byID[original.ID]
		parent := uuid.Nil
		if v.ParentID != nil {
			parent = *v.ParentID
			p, ok := byID[parent]
			if !ok || p.State != "container" || p.FieldID != defs[v.FieldID].ParentID {
				return nil, fmt.Errorf("%w: incompatible parent", ErrInvalid)
			}
		} else if defs[v.FieldID].ParentID != uuid.Nil {
			return nil, fmt.Errorf("%w: missing parent", ErrInvalid)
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
				return fmt.Errorf("%w: field has fewer than its minimum rows", ErrInvalid)
			}
			value := byID[occurrences[key]]
			if f.Required && (value.State == "" || value.State == "null" || (requireNonEmptyText && emptyRequiredText(f, value))) && schema.conditions.visible(f, parent, defs, byID, occurrences) {
				return fmt.Errorf("%w: missing required field", ErrInvalid)
			}
		}
		for _, quota := range schema.layoutMinima[field] {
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
					return fmt.Errorf("%w: flexible layout has fewer than its minimum rows", ErrInvalid)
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
			return fmt.Errorf("%w: depth limit", ErrInvalid)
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
		return nil, fmt.Errorf("%w: cyclic values", ErrInvalid)
	}
	return ordered, nil
}
